package pool

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitNullConfigAndHooks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("invalid config [\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.git(nil, "config", "--get", "core.hooksPath")
	if err != nil || strings.TrimSpace(string(out)) != strings.ToLower(os.DevNull) {
		t.Fatalf("hooks path %q: %v", out, err)
	}
	if _, err = Open(s.dir); err != nil {
		t.Fatal(err)
	}
}
