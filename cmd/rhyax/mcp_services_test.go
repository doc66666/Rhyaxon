//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	mc "github.com/doc66666/Rhyaxon/internal/extensions/mcp"
)

// Every external process gets a fresh data directory, never the user's repository.
func realMCP(t *testing.T, service string) []mc.Config {
	t.Helper()
	root := os.Getenv("RHYAX_MCP_TOOLS")
	if root == "" {
		t.Skip("set RHYAX_MCP_TOOLS to local test server installations")
	}
	root, err := filepath.Abs(root)
	mustPlan(t, err)
	files, repo, times := t.TempDir(), t.TempDir(), t.TempDir()
	node, err := exec.LookPath("node")
	mustPlan(t, err)
	py := filepath.Join(root, "py", "Scripts", "python.exe")
	if _, err := os.Stat(py); err != nil {
		py = filepath.Join(root, "py", "bin", "python")
	}
	fs := filepath.Join(root, "node_modules", "@modelcontextprotocol", "server-filesystem", "dist", "index.js")
	for _, file := range []string{py, fs} {
		if _, err := os.Stat(file); err != nil {
			t.Fatal(err)
		}
	}
	mustPlan(t, os.WriteFile(filepath.Join(files, "纽约发运单.txt"), []byte("调度单 BX-731，发运路线为美国纽约仓至中国上海仓。货品：展会通行证。服务："+service+"。计费日期 2026-12-18。周转箱 13 箱，每箱 8 套。交接在 2026-12-18 纽约当地时间 17:45，上海仓接收。"), 0600))
	mustPlan(t, os.WriteFile(filepath.Join(files, "冬季值班表.txt"), []byte("冬季值班表 WX-52。柏林值班窗口从当地时间 2026-12-18 08:15 到 12:30。负责组：青屿组。"), 0600))
	// Commit dates are business evidence returned by git_log. Keep them
	// reproducible and strictly before the billing date, even on future runs.
	run := func(date string, args ...string) {
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgSign=false", "-c", "core.hooksPath=" + times}, args...)...)
		cmd.Dir = repo
		cmd.Env = append(cmd.Environ(), "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v %s", err, b)
		}
	}
	run("2026-11-01T12:00:00Z", "init", "-q")
	// git_show should have a real versioned artifact to inspect. Do not
	// depend on a model accepting the abbreviated commit subject as policy.
	publish := func(date, version, subject, rules string) {
		mustPlan(t, os.WriteFile(filepath.Join(repo, "rates.md"), []byte("# 纽约仓至上海仓发运费率 "+version+"\n"+rules+"\n"), 0600))
		run(date, "add", "--", "rates.md")
		run(date, "commit", "-qm", subject)
		run(date, "-c", "tag.gpgSign=false", "tag", version)
	}
	publish("2026-11-01T12:00:00Z", "R3", "11 月发运费率 R3 每套 8 元，适用于 2026 年 11 月计费单", "计费日期 2026-11-01 至 2026-11-30。每套人民币 8 元。")
	publish("2026-11-28T12:00:00Z", "R7", "纽约仓至上海仓发运费率 R7 取代 R3，适用计费日期 2026-12-01 至 2026-12-31：每套人民币 11 元，整单加急另收人民币 57 元，普通单不加价", "计费日期 2026-12-01 至 2026-12-31。每单应付（人民币元）= 实发套数 × 11 + 服务费。普通服务费 0 元，整单加急服务费 57 元。此为全部计费项目，另有书面优惠时依约扣减。")
	return []mc.Config{
		{ID: "archive", Command: &mc.Command{Path: node, Dir: files, Args: []string{fs, files}}, Tools: []mc.Permission{
			{Alias: "read", Capability: "document.lookup", Name: "read_text_file", Description: "读取调度档案中的文本文件，使用相对文件名", Delegated: true},
			{Alias: "list", Capability: "document.lookup", Name: "list_directory", Description: "列出调度档案中的文件，根目录为 .", Delegated: true}}},
		{ID: "history", Command: &mc.Command{Path: py, Dir: repo, Args: []string{"-m", "mcp_server_git", "--repository", repo}}, Tools: []mc.Permission{
			{Alias: "log", Capability: "transport.rates", Name: "git_log", Description: "查询费率仓库的版本记录和提交说明，最新在前", Delegated: true, Fixed: map[string]any{"repo_path": repo}}}},
		{ID: "clock", Command: &mc.Command{Path: py, Dir: times, Args: []string{"-m", "mcp_server_time", "--local-timezone=Asia/Shanghai"}}, Tools: []mc.Permission{
			{Alias: "now", Capability: "time.convert", Name: "get_current_time", Description: "获取指定 IANA 时区的当前日期和时间", Delegated: true},
			{Alias: "convert", Capability: "time.convert", Name: "convert_time", Description: "根据日期和 IANA 时区换算当地时间", Delegated: true}}},
	}
}

func TestMCPRealServers(t *testing.T) {
	configs := realMCP(t, "普通")
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	h, err := mc.Open(ctx, configs)
	mustPlan(t, err)
	defer h.Close()
	t.Logf("discovery %+v", h.Status())
	allowed, err := h.Bind(nil, true)
	mustPlan(t, err)
	if len(allowed) != 5 {
		t.Errorf("expected five tools, got %d", len(allowed))
	}
	for _, v := range allowed {
		q, want := "", ""
		switch v.Tag {
		case "mcp.archive.read":
			q, want = `{"path":"纽约发运单.txt"}`, "BX-731"
		case "mcp.archive.list":
			q, want = `{"path":"."}`, "冬季值班表.txt"
		case "mcp.history.log":
			q, want = `{"max_count":1}`, "R7"
		case "mcp.clock.now":
			q, want = `{"timezone":"Europe/Berlin"}`, "Europe/Berlin"
		case "mcp.clock.convert":
			q, want = `{"source_timezone":"America/New_York","target_timezone":"Asia/Shanghai","date":"2026-12-18","time":"17:45"}`, "06:45"
		}
		for range 2 {
			before := time.Now().UTC()
			result, err := externalTools([]mc.Handle{v})[0].Run(ctx, json.RawMessage(q))
			if v.Tag == "mcp.clock.now" {
				var receipt struct {
					Source        string
					ReceivedAtUTC time.Time
					Result        struct{ Datetime string }
				}
				mustPlan(t, json.Unmarshal([]byte(result), &receipt))
				stamp, parseErr := time.Parse(time.RFC3339, receipt.Result.Datetime)
				if parseErr != nil || receipt.Source != v.Tag || receipt.ReceivedAtUTC.Before(before) ||
					receipt.ReceivedAtUTC.After(time.Now()) || stamp.Before(before.Add(-time.Second)) || stamp.After(receipt.ReceivedAtUTC) {
					t.Fatalf("clock receipt disagrees with device time: %s", result)
				}
			}
			if v.Tag == "mcp.history.log" && (!strings.Contains(result, "2026-11-28") || !strings.Contains(result, "2026-12-01 至 2026-12-31")) {
				t.Errorf("unexpected publication date or validity period: %s", result)
			}
			if err != nil || !strings.Contains(result, want) {
				t.Errorf("%s: %s %v", v.Tag, result, err)
				break
			}
		}
	}
}

func TestMCPDirectoryWithdrawal(t *testing.T) {
	cfg := realMCP(t, "普通")
	a, b := planNode(t, "entry", offline{}), planNode(t, "provider", offline{})
	path := filepath.Join(t.TempDir(), "extensions.json")
	manifest, err := json.Marshal(map[string]any{"mcp": cfg})
	mustPlan(t, err)
	mustPlan(t, os.WriteFile(path, manifest, 0600))
	stop, err := b.mountExtensions(t.Context(), path)
	mustPlan(t, err)
	t.Cleanup(stop)
	const tag = "mcp.clock.now"
	g := grantPlan(t, a, b, tag)
	pins := map[string]string{b.host.Node: a.link.Pin(b.host.Node)}
	visible := map[string]candidate{}
	lookup := a.planLookup(&voyage{}, false, visible, nil)
	ask, _ := json.Marshal(map[string]string{"node": b.host.Node})
	if _, err := lookup.Run(t.Context(), ask); err == nil {
		t.Fatal("unlisted peer was inspectable")
	}
	if _, err := lookup.Run(t.Context(), json.RawMessage(`{"needs":["time.convert"]}`)); err == nil {
		t.Fatal("explicit plan widened its roster")
	}
	check := func(active bool) {
		t.Helper()
		peers := a.available(t.Context(), "", pins)
		if len(peers) != 1 {
			t.Fatalf("lost node while switching one service: %d", len(peers))
		}
		r := peers[0]
		if len(visible) == 0 {
			visible[r.Node] = r
		}
		detail, err := lookup.Run(t.Context(), ask)
		if err != nil || strings.Contains(detail, tag) != active || strings.Contains(detail, "mcp.clock.convert") {
			t.Fatalf("detail escaped live grant: %q %v", detail, err)
		}
		if slices.Contains(r.Tags, tag) != active || slices.Contains(r.CapabilityIDs, "time.convert") != active ||
			(active && (len(r.MCP) != 1 || r.MCP[0].Tag != tag)) || (!active && len(r.MCP) != 0) {
			t.Fatalf("unexpected directory: %v %v %v", r.Tags, r.MCP, r.CapabilityIDs)
		}
	}
	check(true)
	if _, err := b.action(t.Context(), request{Op: "mcp.pause", ID: "clock", Peer: a.host.Node}); err == nil {
		t.Fatal("peer management accepted")
	}
	check(true)
	_, err = b.action(t.Context(), request{Op: "mcp.pause", ID: "clock"})
	mustPlan(t, err)
	check(false)
	_, err = b.action(t.Context(), request{Op: "mcp.resume", ID: "clock"})
	mustPlan(t, err)
	check(true)
	b.host.Revoke(g.ID)
	if _, err := lookup.Run(t.Context(), ask); err == nil {
		t.Fatal("revoked tool description remained inspectable")
	}
	if len(a.available(t.Context(), "", pins)) != 0 {
		t.Fatal("revoked grant remained visible")
	}
}
