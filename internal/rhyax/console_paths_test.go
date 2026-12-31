package rhyax

import "testing"

func TestLiteralAxonFolders(t *testing.T) {
	for _, s := range []string{`C:\work\axon-123\文件.md`, "./axon-459/a.csv", "/tmp/axon-567/file.js", "交付在 axon-3889 文件夹", "目录含空格 D:/Work Space/axon-933/README.md"} {
		if got := consoleText(s); got != s {
			t.Fatalf("%q changed to %q", s, got)
		}
	}
	if consoleText("主 Axon 分配") == "主 Axon 分配" {
		t.Fatal("lost role localization")
	}
}
