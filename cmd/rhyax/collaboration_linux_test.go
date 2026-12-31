//go:build mesh && client

package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type linuxTestHTTP func(*http.Request) (*http.Response, error)

func (h linuxTestHTTP) RoundTrip(r *http.Request) (*http.Response, error) { return h(r) }

func TestLinuxProjectBackupChoice(t *testing.T) {
	var received []planInput
	cli := &terminal{out: io.Discard, localClient: &localClient{http: &http.Client{Transport: linuxTestHTTP(func(r *http.Request) (*http.Response, error) {
		result := `{"node":"test/a"}`
		switch r.URL.Path {
		case "/api/console/status":
		case "/api/station":
			var sent struct {
				Op      string
				Payload planInput
			}
			if err := json.NewDecoder(r.Body).Decode(&sent); err != nil || sent.Op != "plan" {
				t.Fatal(sent.Op, err)
			}
			received = append(received, sent.Payload)
			result = `"project-id"`
		default:
			t.Fatal(r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
	})}}}
	for _, test := range []struct{ arg, want string }{{"生成报告", ""}, {"--backup=local 生成报告", "test/a"}, {"--backup=test/b 生成报告", "test/b"}} {
		if err := cli.execute([]string{"project", test.arg}); err != nil {
			t.Fatal(err)
		}
		q := received[len(received)-1]
		if !q.Project || !q.Discover || q.Goal != "生成报告" || q.Backup != test.want {
			t.Fatal(q)
		}
	}
	for _, arg := range []string{"--backup= 生成报告", "--backup=test/b"} {
		if err := cli.execute([]string{"project", arg}); err == nil || len(received) != 3 {
			t.Fatal(arg)
		}
	}
}

func TestLinuxJointRoundAndActions(t *testing.T) {
	var out strings.Builder
	j := &coopJob{Phase: "working", Spec: coopSpec{ID: "j", Mode: "joint", Origin: "local", Project: true, Round: 1, Parties: []coopParty{{Peer: "peer-abcdef"}}}, Notes: []string{"调整"}, NoteBy: map[int]string{0: "peer-abcdef"}}
	s := linuxCoop{Self: "local", Peers: []coopContact{{Peer: "peer-abcdef"}}, Jobs: map[string]*coopJob{"j": j}}
	var sent struct {
		Op, ID  string
		Payload coopCommand
	}
	calls := 0
	cli := &terminal{out: &out, localClient: &localClient{http: &http.Client{Transport: linuxTestHTTP(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/api/station" {
			t.Fatal(r.URL.Path)
		}
		sent.Payload = coopCommand{}
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Fatal(err)
		}
		result := []byte(`"new-id"`)
		if sent.Op == "coop.list" {
			result, _ = json.Marshal(s)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(result)))}, nil
	})}}}
	try := func(arg string, ok bool) {
		before := calls
		err := cli.collaboration(s, "job", "j "+arg, false)
		if (err == nil) != ok || !ok && calls != before {
			t.Fatalf("%s: %v", arg, err)
		}
	}
	if err := cli.launchJoint(s, "--project abcdef:验收 新的工程"); err != nil || sent.Op != "coop.start" || !sent.Payload.Project || sent.Payload.Parties[0].Role != "验收" || sent.Payload.Parties[0].Peer != "peer-abcdef" {
		t.Fatal(err, sent)
	}
	try("", true)
	if !strings.Contains(out.String(), "peer-abcdef   调整") {
		t.Fatal(out.String())
	}
	try("pause", true)
	try("resume", true)
	try("exit", false)
	try("next 追加", false)
	try("add 修订", true)
	key := sent.Payload.ChangeID
	try("add --key="+key+" 修订", true)
	if sent.Op != "coop.add" || sent.ID != "j" || key == "" || sent.Payload.ChangeID != key || sent.Payload.Text != "修订" {
		t.Fatal(sent)
	}
	try("add --key=x 修订", false)
	s.Self = "peer-abcdef"
	try("exit", true)
	try("stop", false)
	j.Phase = "done"
	try("next 补充", false)
	s.Self = "local"
	try("next 补充", true)
	if sent.Payload.Previous != "j" || !sent.Payload.Inherit || !sent.Payload.Project {
		t.Fatal(sent)
	}
	try("fresh 重做", true)
	if sent.Payload.Inherit || len(sent.Payload.Parties) != 1 {
		t.Fatal(sent)
	}
	try("site start", false)
	j.Build = &coopBuild{Web: &siteSnapshot{}, WebURL: "http://127.0.0.1:8133/"}
	try("site start", true)
	if !strings.Contains(out.String(), j.Build.WebURL) {
		t.Fatal(out.String())
	}
	j.Build.WebURL = "https://example.com"
	try("site", false)
	j.Build.WebURL = ""
	try("site stop", true)
}

func TestLinuxJointVersionDownload(t *testing.T) {
	contents := "version1"
	f := coopFile{Name: "old/文件 +.md", Size: len(contents), Hash: fmt.Sprintf("%x", sha256.Sum256([]byte(contents)))}
	j := &coopJob{Spec: coopSpec{ID: "j"}, Files: []coopFile{{Name: "current"}}, Versions: []coopFile{f}}
	state := linuxCoop{Jobs: map[string]*coopJob{"j": j}}
	cli := &terminal{out: io.Discard, localClient: &localClient{http: &http.Client{Transport: linuxTestHTTP(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/delivery" || r.URL.Query().Get("name") != f.Name || r.URL.Query().Get("id") != "j" {
			t.Fatal(r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(contents))}, nil
	})}}}
	dest := filepath.Join(t.TempDir(), "原 版.md")
	save := func(path string) error { return cli.collaboration(state, "job", "j save 2 "+path, false) }
	if err := save(dest); err != nil {
		t.Fatal(err)
	}
	if save(dest) == nil {
		t.Fatal("overwrote file")
	}
	contents = "version2"
	if save(dest+".bad") == nil {
		t.Fatal("digest mismatch")
	}
	if _, err := os.Stat(dest + ".bad"); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(dest); err != nil || string(b) != "version1" {
		t.Fatal(string(b), err)
	}
}
