package webtrial

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	cdplog "github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// A script runs inside the tested page, never in the desktop, local shell,
// browser controller or a user's signed-in profile.
type Request struct {
	Config
	Width int64    `json:"width"`
	Steps []string `json:"steps"`
}
type Result struct {
	Entry        string   `json:"entry"`
	Address      string   `json:"address"`
	Width        int64    `json:"width"`
	Requests     []string `json:"http"`
	Errors       []string `json:"errors,omitempty"`
	Observations []string `json:"steps"`
	Page         string   `json:"page"`
	Passed       bool     `json:"passed"`
}

func brief(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
func (r Result) String() string { b, _ := json.Marshal(r); return string(b) }

// chromedp's default Windows discovery omits Microsoft Edge.
func browserPath() string {
	if goruntime.GOOS != "windows" {
		return ""
	}
	for _, rel := range []string{`Google\Chrome\Application\chrome.exe`, `Microsoft\Edge\Application\msedge.exe`, `Chromium\Application\chrome.exe`} {
		for _, key := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
			if root := os.Getenv(key); filepath.IsAbs(root) {
				if file, e := exec.LookPath(filepath.Join(root, rel)); e == nil {
					return file
				}
			}
		}
	}
	return ""
}

func (s *Site) Run(parent context.Context, q Request) (Result, error) {
	if q.Width <= 0 {
		q.Width = 1280
	}
	res := Result{Entry: s.Entry, Address: strings.TrimPrefix(s.URL, s.Origin), Width: q.Width}
	// Bound a stuck browser operation, never the job or its queue lifetime.
	timer, stop := context.WithTimeout(parent, 90*time.Second)
	defer stop()
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts, chromedp.Flag("disable-background-networking", true), chromedp.Flag("disable-extensions", true), chromedp.Flag("disable-sync", true), chromedp.Flag("no-first-run", true), chromedp.Flag("disable-gpu", true), chromedp.Flag("host-resolver-rules", "MAP * ~NOTFOUND, EXCLUDE 127.0.0.1"))
	if file := browserPath(); file != "" {
		opts = append(opts, chromedp.ExecPath(file))
	}
	// On Windows Chromium verifies its default data directory even when a
	// private --user-data-dir is supplied. A new, empty account home lacks
	// the known AppData folders and can otherwise stall the CDP handshake.
	if goruntime.GOOS == "windows" {
		profile, e := os.MkdirTemp("", "rhyaxon-web-account-")
		if e != nil {
			return res, e
		}
		defer os.RemoveAll(profile)
		local, roaming := filepath.Join(profile, "AppData", "Local"), filepath.Join(profile, "AppData", "Roaming")
		for _, dir := range []string{local, roaming} {
			if e := os.MkdirAll(dir, 0700); e != nil {
				return res, e
			}
		}
		opts = append(opts, chromedp.Env("USERPROFILE="+profile, "LOCALAPPDATA="+local, "APPDATA="+roaming, "HOME="+profile))
	}
	alloc, closeAlloc := chromedp.NewExecAllocator(timer, opts...)
	defer closeAlloc()
	ctx, closeTab := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closeTab()
	var mu sync.Mutex
	var issues, requests []string
	problem := func(why string) {
		mu.Lock()
		defer mu.Unlock()
		issues = append(issues, brief(why, 400))
	}
	chromedp.ListenTarget(ctx, func(event any) {
		switch e := event.(type) {
		case *fetch.EventRequestPaused:
			go func() {
				c := cdp.WithExecutor(ctx, chromedp.FromContext(ctx).Target)
				url := e.Request.URL
				if strings.HasPrefix(url, s.Origin+"/") || strings.HasPrefix(url, "data:") {
					_ = fetch.ContinueRequest(e.RequestID).Do(c)
				} else {
					problem("非站内请求已阻止")
					_ = fetch.FailRequest(e.RequestID, network.ErrorReasonBlockedByClient).Do(c)
				}
			}()
		case *network.EventResponseReceived:
			addr := strings.TrimPrefix(e.Response.URL, s.Origin)
			if addr == "/favicon.ico" && e.Response.Status == 404 && e.Type == network.ResourceTypeOther {
				return
			}
			line := fmt.Sprintf("%d %s", e.Response.Status, brief(addr, 220))
			mu.Lock()
			requests = append(requests, line)
			mu.Unlock()
			if e.Response.Status >= 400 {
				problem(line)
			}
		case *cdplog.EventEntryAdded:
			if e.Entry.Source == "security" && e.Entry.Level == "error" {
				problem("资源被浏览器阻止：" + strings.ReplaceAll(e.Entry.Text, s.Origin, ""))
			}
		case *runtime.EventExceptionThrown:
			problem("页面脚本：" + e.ExceptionDetails.Error())
		}
	})
	if err := chromedp.Run(ctx, network.Enable(), cdplog.Enable(), fetch.Enable(), chromedp.EmulateViewport(q.Width, 900)); err != nil {
		return res, fmt.Errorf("启动独立浏览器失败：%w", err)
	}
	eval := func(script string) (string, error) {
		var v json.RawMessage
		err := chromedp.Run(ctx, chromedp.Evaluate(script, &v, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true).WithReturnByValue(true)
		}))
		return string(v), err
	}
	nav := func(a chromedp.Action) bool {
		resp, err := chromedp.RunResponse(ctx, a)
		if err != nil {
			problem("导航失败：" + err.Error())
			return false
		}
		if resp == nil || resp.Status != 200 || !strings.HasPrefix(resp.URL, s.Origin+"/") {
			problem("主文档未正常响应")
			return false
		}
		return true
	}
	if nav(chromedp.Navigate(s.URL)) {
		for _, step := range q.Steps {
			if selector, ok := strings.CutPrefix(strings.TrimSpace(step), "click "); ok {
				// DOM click() also fires on elements hidden behind another layer.
				// Hit test and dispatch an actual pointer event in viewport coordinates.
				quoted, _ := json.Marshal(selector)
				point, err := eval(`(()=>{const el=document.querySelector(` + string(quoted) + `);
					if(!el || el.matches(':disabled'))return null;
					el.scrollIntoView({block:'center',inline:'center',behavior:'instant'});
					const box=el.getBoundingClientRect(), x=box.left+box.width/2, y=box.top+box.height/2;
					return box.width && box.height && el.contains(document.elementFromPoint(x,y)) ? [x,y] : null})()`)
				var xy []float64
				if err != nil || json.Unmarshal([]byte(point), &xy) != nil || len(xy) != 2 {
					problem("控件缺失、被遮挡或不可点击：" + selector)
					break
				}
				if err := chromedp.Run(ctx, chromedp.MouseClickXY(xy[0], xy[1])); err != nil {
					problem(err.Error())
					break
				}
				res.Observations = append(res.Observations, brief(step, 240))
				continue
			}
			if strings.TrimSpace(step) == "reload" {
				if !nav(chromedp.Reload()) {
					break
				}
				res.Observations = append(res.Observations, "reload")
				continue
			}
			v, err := eval("(async()=>{\n" + step + "\n})()")
			if err != nil {
				problem("检查脚本：" + err.Error())
				break
			}
			res.Observations = append(res.Observations, brief(v, 900))
			if v == "false" {
				problem("检查返回 false")
				break
			}
		}
		text, err := eval(`({path:location.pathname+location.search+location.hash,title:document.title,text:document.body?.innerText.slice(0,600),width:innerWidth,scrollWidth:document.documentElement.scrollWidth})`)
		if err != nil {
			problem("无法读取渲染结果：" + err.Error())
		} else {
			res.Page = text
		}
	}
	closeTab()
	mu.Lock()
	res.Errors = append(res.Errors, issues...)
	res.Requests = append(res.Requests, requests...)
	mu.Unlock()
	res.Passed = len(res.Errors) == 0 && res.Page != "" && len(q.Steps) > 0 && len(res.Observations) == len(q.Steps)
	if parent.Err() != nil {
		return res, parent.Err()
	}
	return res, nil
}
