package main

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/sandbox"
)

func TestProjectDiagnostic(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("private: %w: %w", sandbox.ErrUnavailable, sandbox.AppContainerError(0x80070005)), "Windows 拒绝创建隔离环境（AppContainer SID: 0x80070005）"},
		{fmt.Errorf("private: %w: %w", sandbox.ErrUnavailable, sandbox.AppContainerError(0x80004005)), "AppContainer SID: 0x80004005"},
		{fmt.Errorf("private: %w", sandbox.ErrUnavailable), "工程沙箱不可用"},
		{errors.New("private: AppContainer SID: 0x80070005"), "操作未完成"},
		{c.ErrUnsupported, "当前端不支持此操作"},
		{errProjectTools, "工程工具未就绪"},
	} {
		rec := httptest.NewRecorder()
		respond(rec, nil, tc.err)
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), tc.want) || strings.Contains(rec.Body.String(), "private") {
			t.Fatalf("unexpected disclosure or diagnostic: %d %s", rec.Code, rec.Body.String())
		}
	}
}

func TestProjectCheckLocalOnly(t *testing.T) {
	e, err := rhyax.New("", offline{})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	s := localStation(e, "lab/test")
	s.tools = nil
	for _, a := range []request{{Op: "project.check", Peer: "lab/other"}, {Op: "project.check", Payload: []byte("{}")}} {
		if _, err := s.action(t.Context(), a); !errors.Is(err, c.ErrDenied) {
			t.Fatalf("unexpected scope: %v", err)
		}
	}
	if _, err := s.action(t.Context(), request{Op: "project.check"}); !errors.Is(err, errProjectTools) {
		t.Fatalf("missing tools: %v", err)
	}
	if _, err := s.allowProject(t.Context(), "lab/test", nil); !errors.Is(err, errProjectTools) {
		t.Fatalf("grant must share the same preflight: %v", err)
	}
	s.tools = []string{"python"}
	ok, err := s.action(t.Context(), request{Op: "project.check"})
	if len(s.host.List("")) != 0 {
		t.Fatal("self check issued an authorization")
	}
	if errors.Is(err, sandbox.ErrUnavailable) {
		t.Skip("sandbox unavailable on this host")
	}
	if err != nil || ok != true {
		t.Fatalf("local check: %v, %v", ok, err)
	}
}
