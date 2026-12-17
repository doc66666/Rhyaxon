package workspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGoEvidence(t *testing.T) {
	root := t.TempDir()
	w, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 140*time.Second)
	defer cancel()
	check := func(build, test string) *Verification {
		t.Helper()
		s, err := w.SnapshotGo(".")
		if err != nil {
			t.Fatal(err)
		}
		v, err := s.Run(ctx)
		if err != nil || v.Build != build || v.Test != test || v.Passed() != (test == "pass") {
			t.Fatalf("%+v %v", v, err)
		}
		return v
	}
	write("sum.go", "package calc\nfunc Sum() int {return unknown}")
	check("fail", "pending")
	write("sum.go", "package calc\nfunc Sum() int {return 1}")
	check("pass", "missing")
	write("sum_test.go", `package calc
import("testing";"os")
func TestSum(t *testing.T){
 if os.Getenv("PATH")!=""{t.Fatal("inherited PATH")}
 if _,err:=os.ReadFile("sum.go"); err==nil{t.Fatal("host file visible")}
 if Sum()!=2{t.Fatal("want two")}
}`)
	v := check("pass", "fail")
	write("sum.go", "package calc\nfunc Sum() int {return 2}")
	v2 := check("pass", "pass")
	if v2.Digest == v.Digest || len(v2.Tests) != 1 || v2.Tests[0] != "TestSum" {
		t.Fatal(v2)
	}
	write("sum_test.go", `package calc
import "testing"
func TestSkip(t *testing.T){t.Skip("no proof")}`)
	check("pass", "fail")
	if _, err := w.SnapshotGo("../"); err == nil {
		t.Fatal("escaped project")
	}
}
