package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/webtrial"
)

func TestProjectWebsiteEvidence(t *testing.T) {
	live, err := webtrial.Deploy(map[string]string{"index.html": "ok"}, webtrial.Config{Entry: "index.html", Mount: "/news/"})
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	w := siteReview{live: live, seen: true}
	pass := `{"status":"pass","deploy":true,"evidence":"confirmed"}`
	if _, err := w.verdict(pass, nil, nil); err == nil {
		t.Fatal("accepted without browser")
	}
	mobile := webtrial.Result{Width: 390, Address: "/news/", Errors: []string{"missing component"}}
	desktop := webtrial.Result{Width: 1280, Address: "/news/", Passed: true}
	w.trials = []webtrial.Result{mobile, desktop}
	a, err := w.verdict(pass, nil, nil)
	if err != nil || a.Status != "repair" || a.site != nil || !strings.Contains(a.Feedback, "390") {
		t.Fatal(a, err)
	}
	mobile.Errors = nil
	mobile.Passed = true
	w.trials = append(w.trials, mobile)
	a, err = w.verdict(pass, nil, nil)
	if err != nil || a.Status != "pass" || a.site != live || w.live != nil {
		t.Fatal(a, err)
	}
	w.close()
	if err := live.Ready(t.Context()); err != nil {
		t.Fatal("lost site on review cleanup", err)
	}
}
func TestProjectBrowserCancellation(t *testing.T) {
	if os.Getenv("RHYAXON_BROWSER_TEST") == "" {
		t.Skip("requires Chromium")
	}
	w := siteReview{files: rhyax.ProjectFiles{"index.html": "<h1>Hello</h1>"}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ch := make(chan struct{})
	go func() {
		defer close(ch)
		_, _ = w.test(ctx, []byte(`{"entry":"index.html","width":390,"mount":"/","steps":["return new Promise(()=>{})"]}`))
	}()
	cancel()
	w.close()
	<-ch
	if w.live != nil {
		t.Fatal("cancelled review leaked server")
	}
}

func TestProjectBrowserStartIsNotSiteFailure(t *testing.T) {
	w := siteReview{seen: true, engineErr: errors.New("failed to start")}
	for _, status := range []string{"pass", "repair"} {
		a, err := w.verdict(`{"status":"`+status+`","evidence":"trial","feedback":"rewrite"}`, nil, nil)
		if !errors.Is(err, w.engineErr) || a.Status != "" || a.site != nil {
			t.Fatal(a, err)
		}
	}
}

func TestProjectBrowserOldEntryDoesNotVetoNewSite(t *testing.T) {
	l, err := webtrial.Deploy(map[string]string{"site/index.html": "ok"}, webtrial.Config{Entry: "site/index.html"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	w := siteReview{live: l, seen: true, trials: []webtrial.Result{
		{Entry: "old/index.html", Width: 640, Address: "/", Errors: []string{"broken"}},
		{Entry: "site/index.html", Width: 1024, Address: "/", Passed: true},
	}}
	a, err := w.verdict(`{"status":"pass","deploy":true,"evidence":"retested"}`, nil, nil)
	if err != nil || a.Status != "pass" || a.site != l || len(a.observations) != 2 {
		t.Fatal(a, err)
	}
	var next siteReview
	// Evidence for a different tree cannot qualify as a fresh trial.
	if _, err = next.verdict(`{"status":"pass","deploy":true,"evidence":"historical"}`, nil, nil); err == nil {
		t.Fatal("accepted prior evidence")
	}
}

func TestProjectBranchPreview(t *testing.T) {
	p := &rhyax.ProjectTurn{Own: rhyax.ProjectFiles{"site/index.html": "<button>read</button>"}}
	enableBranchBrowser(p, []string{"notes.md"})
	if p.BrowserTest != nil {
		t.Fatal("unexpected tool")
	}
	enableBranchBrowser(p, p.Own.Names())
	if p.BrowserTest == nil {
		t.Fatal("preview missing")
	}
	if _, err := p.BrowserTest(t.Context(), []byte(`{"entry":"other.html"}`)); err == nil {
		t.Fatal("preview saw another file")
	}
	if os.Getenv("RHYAXON_BROWSER_TEST") == "" {
		return
	}
	q := []byte(`{"entry":"site/index.html","steps":["click button","return document.body.innerText==='read'"]}`)
	out, err := p.BrowserTest(t.Context(), q)
	if err != nil || !strings.Contains(out, `"passed":true`) {
		t.Fatal(out, err)
	}
	p.Own["site/index.html"] = "<article>read</article>"
	out, err = p.BrowserTest(t.Context(), q)
	if err != nil || !strings.Contains(out, `"passed":false`) {
		t.Fatal(out, err)
	}
}
