package rhyax

import "testing"

func TestConsoleRemoteGuide(t *testing.T) {
	original := "【peer/alice/desktop · task】先处理明天到期的订单"
	m := &Message{Text: original, Role: "user"}
	if consoleMessage(m).Text != original {
		t.Fatal("raw user message changed")
	}
	m.UpdateFor = "R1"
	m.Reviewed = true
	if consoleMessage(m).Text != "来自协作设备 · 先处理明天到期的订单" || m.Text != original {
		t.Fatal("remote attribution escaped its view")
	}
}
