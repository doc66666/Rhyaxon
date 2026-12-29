//go:build mesh && client

package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestLinuxMemberConsole(t *testing.T) {
	var requests []setupRequest
	state := `{"node":"self","profile":"profile-one","done":true,"device":"云端","network":"实验室","offer":"NET1-private","members":[{"Node":"lab/111111ab","Name":"开发机","Pin":"pin-one"},{"Node":"lab/222222ab","Name":"开发机","Pin":"pin-two"}]}`
	var output strings.Builder
	client := &localClient{http: &http.Client{Transport: desktopTransport(func(r *http.Request) (*http.Response, error) {
		var q setupRequest
		if r.URL.Path != "/api/setup" || json.NewDecoder(r.Body).Decode(&q) != nil {
			t.Fatal("wrong setup endpoint")
		}
		if q.Op != "status" {
			requests = append(requests, q)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(state))}, nil
	})}}
	term := terminal{localClient: client, out: &output, input: os.Stdin}
	run := func(input string, args ...string) error {
		output.Reset()
		term.lines = bufio.NewReader(strings.NewReader(input))
		return term.execute(args)
	}
	if err := run("", "members", "--json"); err != nil || !json.Valid([]byte(output.String())) || strings.Contains(output.String(), "private") || strings.Contains(output.String(), "pin-") || strings.Contains(output.String(), "profile-one") || !strings.Contains(output.String(), "开发机") {
		t.Fatal("member view exposed private enrollment fields or lost peers")
	}
	if err := run("y\n", "remove", "开发机"); err == nil || len(requests) != 0 {
		t.Fatal("ambiguous member removed")
	}
	if err := run("\n", "leave"); err != nil || len(requests) != 0 {
		t.Fatal("cancel mutated enrollment")
	}
	if err := run("y\n", "remove", "2222ab"); err != nil || len(requests) != 1 || requests[0].Peer != "lab/222222ab" || requests[0].Pin != "pin-two" || requests[0].Device != "self" {
		t.Fatal("removal lost binding")
	}
	if err := run("", "switch", "NET1-input"); err == nil || len(requests) != 1 {
		t.Fatal("secret accepted on command line")
	}
}

func TestLinuxSwitchPendingReceipt(t *testing.T) {
	const old = `{"node":"self","network":"原网","done":true}`
	const pending = `{"profile":"new","mode":"join","network":"新网","pending":true}`
	for _, status := range []int{200, 400} {
		changes := 0
		var output strings.Builder
		client := &localClient{http: &http.Client{Transport: desktopTransport(func(r *http.Request) (*http.Response, error) {
			var q setupRequest
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
				t.Fatal(err)
			}
			body, code := old, 200
			if q.Op == "switch" {
				changes++
				if q.Device != "self" || q.Code != "NET1-test" {
					t.Fatal("missing binding")
				}
				body, code = pending, status
				if status == 400 {
					body = "未收到回执"
				}
			} else if q.Op == "status" && changes != 0 {
				body = pending
			}
			return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}}
		input, err := os.Open(os.DevNull)
		if err != nil {
			t.Fatal(err)
		}
		term := terminal{localClient: client, out: &output, input: input, lines: bufio.NewReader(strings.NewReader("NET1-test\ny\n"))}
		err = term.execute([]string{"switch"})
		input.Close()
		if err == nil || changes != 1 || !strings.Contains(output.String(), "retry") || strings.Contains(output.String(), "NET1-test") {
			t.Fatal("unconfirmed switch was replayed or reported as done", status)
		}
	}
}
