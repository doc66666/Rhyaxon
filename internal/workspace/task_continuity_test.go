package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBinaryBaselineRejectsStaleAxon(t *testing.T) {
	dir := t.TempDir()
	w, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	const name = "A01/M01/file.bin"
	full := filepath.Join(dir, name)
	if err = os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	start := []byte{255, 0, 12}
	if err = os.WriteFile(full, start, 0600); err != nil {
		t.Fatal(err)
	}
	var snapshot []byte
	if err = walkSources(t.Context(), w, "A01/M01", true, func(p string, b []byte) error { snapshot = b; return nil }); err != nil || !bytes.Equal(start, snapshot) {
		t.Fatal(err, snapshot)
	}
	makeEdit := func(last byte) Action {
		change := ShellEdit{Path: name, existed: true, before: sha256.Sum256(snapshot), Raw: []byte{255, 0, last}}
		a, err := w.Prepare("write_file", Args{Path: name, Raw: change.Raw})
		if err != nil || !change.Matches(a) {
			t.Fatal(err)
		}
		return a
	}
	first, second := makeEdit(15), makeEdit(18)
	if _, err = w.Execute(t.Context(), first, true); err != nil {
		t.Fatal(err)
	}
	if _, err = w.Execute(t.Context(), second, true); err == nil {
		t.Fatal("stale edit replaced newer data")
	}
	got, err := os.ReadFile(full)
	if err != nil || !bytes.Equal(got, first.Args.Raw) {
		t.Fatal(got, err)
	}
}

func TestSearchCannotLoseTailOrReportUnreadAsAbsent(t *testing.T) {
	dir := t.TempDir()
	w, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err = os.WriteFile(filepath.Join(dir, "long.txt"), []byte(strings.Repeat("甲", 190000)+"TailMarker"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "binary.bin"), []byte{255, 0}, 0600); err != nil {
		t.Fatal(err)
	}
	find := func(q string) string {
		a, err := w.Prepare("search_text", Args{Path: ".", Query: q})
		if err != nil {
			t.Fatal(err)
		}
		out, err := w.Execute(context.Background(), a, false)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := find("TailMarker"); !strings.Contains(got, "TailMarker") || !strings.Contains(got, "未覆盖") {
		t.Fatal(got)
	}
	if got := find("another"); strings.Contains(got, "无匹配项") || !strings.Contains(got, "未覆盖") {
		t.Fatal(got)
	}
}

func TestProjectMultilingualAssets(t *testing.T) {
	f := ProjectFiles{"演示 网站/入口.html": "<p>示例</p>", "演示 网站/资源/主题.css": "p{color:red}", "数据/清单.csv": strings.Repeat("A", 2<<20)}
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestProjectBinaryRoundTrip(t *testing.T) {
	raw := string([]byte{0x50, 0x4b, 3, 4, 0, 0x81, 0xfe})
	f := ProjectFiles{"原件/汇总.xlsx": raw, "README.md": "保留旧格式"}
	b, err := json.Marshal(f)
	if err != nil || !bytes.Contains(b, []byte(`"README.md":"保留旧格式"`)) {
		t.Fatal(string(b), err)
	}
	var decoded ProjectFiles
	if err = json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	w, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	target, err := w.SaveProject(decoded)
	if err != nil {
		t.Fatal(err)
	}
	for file, data := range f {
		actual, err := os.ReadFile(filepath.Join(dir, target, file))
		if err != nil || string(actual) != data {
			t.Fatal(file, actual, err)
		}
	}
	if json.Unmarshal([]byte(`{"missing.bin":{}}`), &decoded) == nil {
		t.Fatal("invalid asset accepted")
	}
}
