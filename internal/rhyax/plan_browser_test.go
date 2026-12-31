package rhyax

import (
	"context"
	"testing"
)

func TestBrowserSnapshotDependency(t *testing.T) {
	hits := 0
	p := ProjectTurn{Own: ProjectFiles{"public/index.html": "ok", "notes.txt": "private"}, upstream: ProjectFiles{"public/app.js": "", "reference/index.html": ""},
		Fetch: func(_ context.Context, name string) (string, error) {
			if name != "public/app.js" {
				t.Fatal(name)
			}
			hits++
			return "contents", nil
		}}
	for i := 0; i < 2; i++ {
		files, err := p.BrowserSnapshot(t.Context(), "./public/index.html")
		if err != nil || files["public/app.js"] != "contents" || len(files) != 2 || hits != 1 {
			t.Fatal(files, err, hits)
		}
		files["public/index.html"] = "mutated"
	}
	if p.Own["public/index.html"] != "ok" {
		t.Fatal("preview modified source")
	}
}
