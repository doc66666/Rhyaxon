package main

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func TestConsoleImport(t *testing.T) {
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	e, err := rhyax.NewWithWorkspace("", offline{}, w)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	const addr = "127.0.0.1:47831"
	h := handler(e, addr)
	send := func(root, name, mime string) *httptest.ResponseRecorder {
		q := url.Values{"name": {name}, "root": {root}}
		r := httptest.NewRequest("POST", "http://"+addr+"/api/attachments?"+q.Encode(), strings.NewReader("record"))
		r.Header.Set("Content-Type", mime)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, r)
		return res
	}
	const octet = "application/octet-stream"
	for _, name := range []string{"../doc.txt", "a/b.txt", `a\b.txt`, ".env", "id_rsa", ""} {
		if r := send(w.Path(), name, octet); r.Code != 400 {
			t.Errorf("accepted %q: %d", name, r.Code)
		}
	}
	if send(t.TempDir(), "report.txt", octet).Code != 400 || send(w.Path(), "report.txt", "text/plain").Code != 415 {
		t.Fatal("missing workspace or content type check")
	}
	var previous string
	for range 2 {
		r := send(w.Path(), "样片.mp4", octet)
		var m struct{ Path string }
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &m) != nil || m.Path == previous || !strings.HasPrefix(m.Path, "收件箱/") {
			t.Fatal(r.Code, r.Body.String())
		}
		previous = m.Path
		data, err := os.ReadFile(filepath.Join(w.Path(), m.Path))
		if err != nil || string(data) != "record" {
			t.Fatal(err, string(data))
		}
	}
	req := httptest.NewRequest("GET", "http://"+addr+"/api/outputs/"+url.PathEscape(previous), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatal("path accepted as a file handle")
	}
}
