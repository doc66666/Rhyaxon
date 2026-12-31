package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/webtrial"
)

// Describe the actual post-merge facility to planners and developers. The
// developer sandbox is not the service host.
const staticHostCapability = "含 HTML 的分支可用 browser_test 临时预览。合并自测通过后发起机再用独立浏览器验收静态站，按需保留本机 HTTP 服务。动态地址由交付面板在验收通过后提供，支持启停和子路径，仅本机可达，不运行服务端脚本。"

// Temporary previews never become publication evidence. This also lets a
// migration inspect the original site before the release tree exists.
func enableBranchBrowser(p *rhyax.ProjectTurn, names ...[]string) {
	for _, set := range names {
		for _, name := range set {
			if !webtrial.IsPage(name) {
				continue
			}
			p.BrowserTest = func(ctx context.Context, args json.RawMessage) (string, error) {
				var q webtrial.Request
				if json.Unmarshal(args, &q) != nil || !webtrial.IsPage(q.Entry) {
					return "", errors.New("请指定 HTML 入口")
				}
				files, err := p.BrowserSnapshot(ctx, q.Entry)
				if err != nil {
					return "", err
				}
				w := siteReview{files: files}
				defer w.close()
				return w.test(ctx, args)
			}
			return
		}
	}
}

type projectSites map[string]*webtrial.Site
type siteSnapshot struct {
	webtrial.Config
	Digest string
}

func (b *coopBook) keepSite(id string, site *webtrial.Site) {
	if b.sites == nil {
		b.sites = make(projectSites)
	}
	if old := b.sites[id]; old != nil && old != site {
		old.Close()
	}
	if site == nil {
		delete(b.sites, id)
	} else {
		b.sites[id] = site
	}
}

// Never persist a process-local URL. A restart can bind a new port only for
// the accepted, digest-verified snapshot, not a user-modified workspace.
func (s *station) toggleProjectSite(ctx context.Context, id, action string) (any, error) {
	b := &s.coop
	b.Lock()
	defer b.Unlock()
	j := b.state.Jobs[id]
	if j == nil || j.Spec.Origin != s.host.Node || j.Phase != "done" || j.Build == nil || j.Build.Web == nil {
		return nil, errors.New("没有可用的网站交付")
	}
	switch action {
	case "stop":
		b.keepSite(id, nil)
	case "start":
		if b.sites[id] != nil {
			return true, nil
		}
		files, err := s.assembleCode(j)
		if err != nil {
			return nil, err
		}
		if coopSum(files) != j.Build.Web.Digest {
			return nil, errors.New("文件与验收版本不一致")
		}
		site, err := webtrial.Deploy(files, j.Build.Web.Config)
		if err != nil {
			return nil, err
		}
		if err = site.Ready(ctx); err != nil {
			site.Close()
			return nil, err
		}
		b.keepSite(id, site)
	default:
		return nil, errors.New("无效的网站操作")
	}
	return true, b.change(j)
}

// Past immutable observations are useful when the request explicitly involves
// a migration. They are not a reviewer verdict or proof for the next tree.
type browserHistory struct {
	Digest       string               `json:"digest"`
	Revision     int                  `json:"revision"`
	Observations []browserObservation `json:"observations"`
}
type browserObservation struct {
	Entry  string   `json:"entry"`
	Path   string   `json:"path"`
	Width  int64    `json:"width"`
	HTTP   []string `json:"http"`
	Errors []string `json:"errors,omitempty"`
	Steps  []string `json:"steps"`
	Page   string   `json:"page"`
}

func (w *siteReview) history() []browserObservation {
	var log []browserObservation
	for _, r := range w.trials {
		log = append(log, browserObservation{r.Entry, r.Address, r.Width, r.Requests, r.Errors, r.Observations, r.Page})
	}
	return log
}

type siteReview struct {
	mu        sync.Mutex
	closed    bool
	files     rhyax.ProjectFiles
	live      *webtrial.Site
	seen      bool
	engineErr error
	trials    []webtrial.Result
}

func (w *siteReview) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	w.discard()
}
func (w *siteReview) discard() {
	if w.live != nil {
		w.live.Close()
		w.live = nil
	}
}
func (w *siteReview) test(ctx context.Context, args json.RawMessage) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed || ctx.Err() != nil {
		return "", context.Canceled
	}
	var q webtrial.Request
	if json.Unmarshal(args, &q) != nil {
		return "", errors.New("缺少入口、挂载点、宽度或步骤")
	}
	w.seen = true
	w.discard()
	site, err := webtrial.Deploy(w.files, q.Config)
	if err != nil {
		return "", err
	}
	w.live = site
	r, err := site.Run(ctx, q)
	w.engineErr = err
	if err != nil {
		w.discard()
		return "", err
	}
	w.trials = append(w.trials, r)
	return r.String(), nil
}

func (w *siteReview) verdict(text string, last *rhyax.ProjectTrial, own rhyax.ProjectFiles) (acceptanceRun, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var v projectVerdict
	if err := parseVerdict(text, &v); err != nil {
		return acceptanceRun{}, err
	}
	// A failed browser startup says nothing about the submitted files. Do
	// not issue another development turn until we have an actual observation.
	if w.engineErr != nil {
		return acceptanceRun{}, fmt.Errorf("浏览器环境未就绪，未认定网站有误：%w", w.engineErr)
	}
	if !w.seen && !v.Deploy && v.Status != "pass" {
		return evaluateAcceptance(text, last, own)
	}
	if !w.seen && !v.Deploy && v.Artifact == "document" {
		return evaluateAcceptance(text, last, own)
	}
	a := acceptanceRun{projectVerdict: v, observations: w.history()}
	if v.Status == "uncertain" {
		return a, fmt.Errorf("独立验收未能确认交付：%s", clipReport(v.Evidence))
	}
	if v.Status == "repair" && strings.TrimSpace(v.Feedback) == "" {
		return a, errors.New("独立验收未给出可定位的差异")
	}
	if v.Status != "pass" && v.Status != "repair" {
		return a, errors.New("独立验收结论无效")
	}
	for _, r := range w.trials {
		a.Trace += fmt.Sprintf("浏览器 · %s · %d px · %s\n", r.Address, r.Width, strings.Join(r.Requests, " · "))
		if len(r.Errors) > 0 {
			a.Trace += strings.Join(r.Errors, " · ") + "\n"
		}
	}
	a.Trace = strings.TrimSpace(a.Trace)
	if v.Status == "pass" {
		if len(w.trials) == 0 || w.live == nil {
			return a, errors.New("网站尚未取得浏览器验收记录")
		}
		// A corrected check can supersede a trial at the same viewport.
		// A later desktop success cannot erase a mobile failure.
		final := w.trials[len(w.trials)-1]
		checked := map[int64]bool{}
		for i := len(w.trials) - 1; i >= 0; i-- {
			t := w.trials[i]
			if t.Entry != final.Entry || t.Address != final.Address || checked[t.Width] {
				continue
			}
			checked[t.Width] = true
			if !t.Passed {
				a.Status = "repair"
				a.Feedback = fmt.Sprintf("交付页 %s 在 %d px 实测未通过：%s", t.Address, t.Width, strings.Join(t.Errors, " · "))
				return a, nil
			}
		}
		if v.Deploy {
			a.site = w.live
			w.live = nil
		}
	}
	return a, nil
}
