package rhyax

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func TestLocalInputCopiesAndCorrections(t *testing.T) {
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	e := &Engine{space: w}
	path, err := w.Import("示例.bin", bytes.NewReader([]byte{0, 255, 1}))
	if err != nil {
		t.Fatal(err)
	}
	q := "这是什么\n附件已存入本机工作目录\n" + path
	if localQuestion(q) {
		t.Fatal("attachment label misrouted")
	}
	j := &job{input: Input{Home: "A12/M12", localFiles: true}, instructions: "1. " + q}
	input, _, err := e.stageInputs(j, nil, "print(1)", "python")
	if err != nil {
		t.Fatal(err)
	}
	if len(input) != 2 || len(input[path]) != 3 {
		t.Fatal("missing attachment on guidance")
	}
	input[path][1] = 2
	orig, _ := w.Asset(path)
	if orig[1] != 255 {
		t.Fatal("changed original")
	}
	name := filepath.Join(t.TempDir(), "external.bin")
	if err = os.WriteFile(name, orig, 0600); err != nil {
		t.Fatal(err)
	}
	in, _, err := e.stageInputs(j, []string{name}, "", "node")
	if err != nil || !bytes.Equal(in["inputs/external.bin"], orig) {
		t.Fatal(err)
	}
	j.input.localFiles = false
	if _, _, err = e.stageInputs(j, []string{name}, "", "node"); err == nil {
		t.Fatal("peer inherited local access")
	}
}
