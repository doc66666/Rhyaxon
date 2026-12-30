package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Installed clients may be launched in an unrelated or read-only directory.
// An explicit workspace or state file keeps the existing development semantics.
func clientPaths(flags *flag.FlagSet, state, workspace *string) error {
	set := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if !set["state"] {
		root, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		root = filepath.Join(root, "Rhyaxon")
		if err = os.MkdirAll(root, 0700); err != nil {
			return err
		}
		*state = filepath.Join(root, "state.json")
	}
	if !set["workspace"] {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		*workspace = filepath.Join(home, "Rhyaxon", "Workspace")
		return os.MkdirAll(*workspace, 0700)
	}
	return nil
}

type consoleStatus struct {
	Setup     bool   `json:"setup"`
	Node      string `json:"node"`
	Name      string `json:"name,omitempty"`
	Platform  string `json:"platform"`
	CPU       int    `json:"cpu"`
	Free      int    `json:"free"`
	Unlimited bool   `json:"unlimited,omitempty"`
	Queueable bool   `json:"queueable,omitempty"`
	Mesh      bool   `json:"mesh"`
	Paired    int    `json:"paired"`
	Connected int    `json:"connected"`
}

type consoleItem struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Phase   string `json:"phase"`
	Updated int64  `json:"updated"`
}

// Only project metadata already visible on this host. Reading the console
// must never probe peers, fetch a result, mark a notice read or start a job.
func (s *station) consoleView(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("view") {
	case "status":
		resources := s.localResources()
		status := consoleStatus{Unlimited: resources.Unlimited, Node: s.host.Node, Platform: runtime.GOOS + "/" + runtime.GOARCH, CPU: runtime.NumCPU(), Free: resources.Slots, Mesh: s.link != nil}
		status.Name = resources.DisplayName
		status.Queueable = resources.Queueable
		if s.link != nil {
			peers := s.link.localPeers().Peers
			status.Paired = len(peers)
			for _, p := range peers {
				if p.Connected {
					status.Connected++
				}
			}
		}
		respond(w, status, nil)
	case "tasks", "logs":
		respond(w, s.consoleItems(r.PathValue("view") == "logs"), nil)
	default:
		http.NotFound(w, r)
	}
}

func (s *station) consoleItems(logs bool) []consoleItem {
	rows := []consoleItem{}
	children := map[string]bool{}
	s.coop.Lock()
	for _, job := range s.coop.state.Jobs {
		if job.Child != "" {
			children[job.Child] = true
		}
		phase := job.Phase
		if job.Paused {
			phase = "paused"
		}
		rows = append(rows, consoleItem{job.Spec.ID, "跨子网", phase, job.Updated})
	}
	s.coop.Unlock()
	for _, p := range s.allPlans() {
		if children[p.ID] {
			continue
		}
		kind := "计划"
		if p.Swarm {
			kind = "蜂群"
		}
		phase := p.Phase
		if p.Paused {
			phase = "paused"
		}
		rows = append(rows, consoleItem{p.ID, kind, phase, p.Updated})
	}
	for _, f := range s.engine.Flows() {
		rows = append(rows, consoleItem{f.TaskID, "本机", f.Phase, f.Updated})
	}
	if logs {
		for _, n := range s.engine.TimerRuns() {
			phase := "completed"
			if n.Failed {
				phase = "failed"
			}
			rows = append(rows, consoleItem{n.ID, "定时", phase, n.At})
		}
	}
	slices.SortFunc(rows, func(a, b consoleItem) int {
		return cmp.Or(cmp.Compare(b.Updated, a.Updated), strings.Compare(a.Kind, b.Kind), strings.Compare(a.ID, b.ID))
	})
	if logs && len(rows) > 30 {
		return rows[:30]
	}
	return rows
}

func readConsole(args []string, out io.Writer) error {
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	port := flags.Int("port", 47831, "local workbench port")
	raw := flags.Bool("json", false, "print JSON")
	if err := flags.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *port < 1 || *port > 65535 {
		return errors.New("请指定有效的本机端口")
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/api/console/%s", *port, args[0])
	client := http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("无法连接本机工作台，请确认已启动并检查端口 %d", *port)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		return fmt.Errorf("工作台未就绪，请检查设备注册与版本（HTTP %d）", res.StatusCode)
	}
	dec := json.NewDecoder(io.LimitReader(res.Body, 4<<20))
	if args[0] == "status" {
		var s consoleStatus
		if err = dec.Decode(&s); err != nil {
			return err
		}
		if *raw {
			return json.NewEncoder(out).Encode(s)
		}
		if s.Setup {
			_, err = fmt.Fprintf(out, "待连接设备  http://127.0.0.1:%d/\n", *port)
			return err
		}
		mode := "仅本机"
		if s.Mesh {
			mode = fmt.Sprintf("已配对 %d  ·  保持连接 %d", s.Paired, s.Connected)
		}
		_, err = fmt.Fprintf(out, "潮生  %s\n设备  %s\n资源  %s  ·  %d 逻辑核  ·  空闲执行位 %d\n网络  %s\n", terminalText(s.Name), terminalText(s.Node), terminalText(s.Platform), s.CPU, s.Free, mode)
		return err
	}
	var rows []consoleItem
	if err = dec.Decode(&rows); err != nil {
		return err
	}
	if *raw {
		return json.NewEncoder(out).Encode(rows)
	}
	if len(rows) == 0 {
		_, err = fmt.Fprintln(out, "暂无记录")
		return err
	}
	for _, row := range rows {
		when := time.UnixMilli(row.Updated).Local().Format("2006-01-02 15:04:05")
		if _, err = fmt.Fprintf(out, "%s  %s  %s  %s\n", when, terminalText(row.Kind), terminalText(row.Phase), terminalText(row.ID)); err != nil {
			return err
		}
	}
	return nil
}

func terminalText(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s)
}
