package sandbox

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testView(t *testing.T) View {
	t.Helper()
	v := View{Root: t.TempDir(), Home: "A1/T2"}
	for _, dir := range []string{v.work(), filepath.Join(v.Root, "tasks", "A2", "T2")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("start\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return v
}

func TestFindToolSkipsWindowsAliases(t *testing.T) {
	tmp := t.TempDir()
	store := filepath.Join(tmp, "WindowsApps")
	if err := os.Mkdir(store, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", store+";"+tmp)
	for path, data := range map[string]string{
		filepath.Join(store, "python.exe"): "store alias",
		filepath.Join(tmp, "go.exe"):       "",
		filepath.Join(tmp, "node.exe"):     "packaged tool",
	} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"python", "python.exe", "go"} {
		if path, err := FindTool(name); err == nil {
			t.Fatal("advertised placeholder", path)
		}
	}
	if _, err := FindTool("node"); err != nil {
		t.Fatal(err)
	}
}

func TestNodeProjectDoesNotStageGo(t *testing.T) {
	if _, err := FindTool("node"); err != nil {
		t.Skip(err)
	}
	cache := t.TempDir()
	t.Setenv("LOCALAPPDATA", cache)
	v := testView(t)
	v.ProjectTool = "node"
	out, code, err := v.Run(t.Context(), "node --version")
	if err != nil || code != 0 || !strings.HasPrefix(out, "v") {
		t.Fatal(err, code, out)
	}
	entries, err := os.ReadDir(filepath.Join(cache, "Rhyaxon", "sandbox-sdk"))
	if err != nil || len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "node-") {
		t.Fatal("unrelated SDK prepared", entries, err)
	}
}
func TestGoInAppContainer(t *testing.T) {
	if testing.Short() {
		t.Skip("compiler integration")
	}
	if _, err := exec.LookPath("go.exe"); err != nil {
		t.Skip("Go SDK missing")
	}
	v := testView(t)
	for file, data := range map[string]string{"go.mod": "module worker\n\ngo 1.25\n", "add.go": "package worker\nfunc Add(a,b int)int{return a+b}\n", "add_test.go": "package worker\nimport \"testing\"\nfunc TestAdd(t *testing.T){if Add(5,4)!=9{t.Fatal(\"bad\")}}\n"} {
		if err := os.WriteFile(filepath.Join(v.work(), file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	v.Review = true
	out, code, err := v.Run(t.Context(), "go test -v ./...")
	if err != nil || code != 0 || !strings.Contains(out, "PASS: TestAdd") {
		t.Fatal(code, err, out)
	}
}
func TestReadOnlyReviewAndPrivateTemp(t *testing.T) {
	v := testView(t)
	v.Review = true
	t.Setenv("RHYAX_OUTSIDE", "should-not-exist")
	outside := filepath.Join(t.TempDir(), "private.txt")
	if err := os.WriteFile(outside, []byte("external-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	out, code, err := v.Run(t.Context(), `echo changed>hello.txt & echo changed>..\..\A2\T2\hello.txt & echo xyz>"%TEMP%\foo.txt" & type "%TEMP%\foo.txt" & type "`+outside+`" & echo %RHYAX_OUTSIDE% & echo end`)
	if err != nil || code != 0 || !strings.Contains(out, "xyz") || strings.Contains(out, "external-secret") || strings.Contains(out, "should-not-exist") {
		t.Fatal(code, err, out)
	}
	for _, home := range []string{v.Home, "A2/T2"} {
		if b, _ := os.ReadFile(filepath.Join(v.Root, "tasks", home, "hello.txt")); string(b) != "start\n" {
			t.Fatal("modified review", string(b))
		}
	}
}
func TestStopProcessTree(t *testing.T) {
	if _, err := exec.LookPath("node.exe"); err != nil {
		t.Skip("no Node")
	}
	v := testView(t)
	ctx, cancel := context.WithTimeout(t.Context(), 1200*time.Millisecond)
	defer cancel()
	_, _, err := v.Run(ctx, `node -e "setInterval(()=>{}, 1000)"`)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
func TestNative(t *testing.T) {
	v := testView(t)
	out, code, err := v.Run(context.Background(), `type ..\..\A2\T2\hello.txt & echo foo>foo.txt & echo no>..\..\A2\T2\hello.txt & echo ok>%TEMP%\ok.txt & echo end`)
	t.Log(v.Root, out, code, err)
	if code != 0 || err != nil || !strings.Contains(out, "start") || !strings.Contains(out, "end") {
		t.Fatal("native")
	}
	if _, err = os.Stat(filepath.Join(v.work(), "foo.txt")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(v.Root, "tasks", "A2", "T2", "hello.txt")); string(b) != "start\n" {
		t.Fatal("peer changed", string(b))
	}
}
