package rhyax

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"time"
)

var (
	errModelOffline   = errors.New("模型连接中断，请检查网络后继续")
	errIncompleteWork = errors.New("任务尚未完成")
)

func transientNetwork(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return dns.IsTemporary || dns.IsTimeout
	}
	var op *net.OpError
	if errors.As(err, &op) {
		return true
	}
	var timeout net.Error
	return errors.As(err, &timeout) && timeout.Timeout()
}

func waitForConnection(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Only explicit first-line delivery signals. A discussion of unfinished
// examples, quoted text, diagnostics and source code can contain the same words.
func declaresIncomplete(text string) bool {
	first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	first = strings.TrimLeft(first, "#* ")
	if strings.Contains(first, "本次仅完成该文件") || strings.HasPrefix(first, "仅完成了第一步") {
		return true
	}
	return strings.HasPrefix(first, "「未完成」") || strings.HasPrefix(first, "【未完成】") ||
		first == "未完成" || strings.HasPrefix(first, "未完成：") || strings.HasPrefix(first, "任务尚未完成") ||
		strings.Contains(first, "本轮工具预算已耗尽") || strings.HasPrefix(first, "受本任务工具调用次数上限限制")
}

func resumable(err error) bool {
	return errors.Is(err, errModelOffline) || errors.Is(err, errStalled) || errors.Is(err, errIncompleteWork)
}
