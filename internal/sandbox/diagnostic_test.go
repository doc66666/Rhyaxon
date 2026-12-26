package sandbox

import (
	"errors"
	"fmt"
	"syscall"
	"testing"
)

func TestBootstrapDiagnostic(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{unavailable(&startFailure{"创建隔离进程", fmt.Errorf("private: %w", syscall.Errno(5))}), "创建隔离进程，系统错误 5（0x00000005）"},
		{unavailable(&startFailure{"隔离令牌", errors.New("private")}), "隔离令牌"},
		{unavailable(probeExit(0xc0000142)), "自检进程退出 0xC0000142"},
		{unavailable(&startFailure{"准备隔离身份", AppContainerError(0x80070005)}), "AppContainer SID: 0x80070005"},
		{errors.New("private"), ""},
	} {
		if got := Diagnostic(c.err); got != c.want {
			t.Fatalf("got %q, want %q", got, c.want)
		}
	}
}
