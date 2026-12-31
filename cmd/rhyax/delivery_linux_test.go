//go:build mesh && client

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLinuxTopologyAttribution(t *testing.T) {
	var n localNetwork
	err := json.Unmarshal([]byte(`{"topology":[{"id":"A","links":[{"to":"B","route":"direct"}]},{"id":"B","name":"远山","hops":1,"age":1300,"links":[{"to":"C","route":"relay"}]}],"peers":[{"mapId":"B","connected":false,"route":"direct","online":true,"lastHelper":"C","viaAt":1}]}`), &n)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	cli := &terminal{out: &out}
	cli.printMap(n)
	s := out.String()
	for _, part := range []string{"3 个节点", "间接可见", "远山 [B] → 设备 [C]   灯塔中继（报告）", "1.3 秒前", "历史记录", "可直连 · 备用"} {
		if !strings.Contains(s, part) {
			t.Fatal(s)
		}
	}
	if strings.Contains(s, "本机直连") {
		t.Fatal(s)
	}
	n.Topology = n.Topology[:1]
	n.Peers[0].Connected = true
	n.Peers[0].LastHelper = ""
	out.Reset()
	cli.printMap(n)
	if s = out.String(); !strings.Contains(s, "本机 → 设备 [B]   本机直连") || strings.Contains(s, "[C]") {
		t.Fatal(s)
	}
}

func TestLinuxDeliveryStatus(t *testing.T) {
	var p planProgress
	if err := json.Unmarshal([]byte(`{"id":"P","creator":"a","phase":"completed","detailDigest":"pending","deliveries":{"make":{"digest":"sig"}},"applied":{"make":1},"required":{"make":1},"steps":[{"id":"make","delivery":"files"}],"state":{"make":"completed"},"answer":"abbreviated"}`), &p); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	cli := &terminal{out: &out}
	cli.printPlan(desktopPlan{planProgress: p}, "a", true)
	if !strings.Contains(out.String(), "正在同步完整记录") || strings.Contains(out.String(), p.Answer) {
		t.Fatal(out.String())
	}
	p.Detail = ""
	if planPhase(p, "a") != "正在同步交付文件" || planPhase(p, "b") != "completed" {
		t.Fatal("creator and remote state conflated")
	}
	d := p.Deliveries["make"]
	d.Folder = "/tmp/result"
	p.Deliveries["make"] = d
	p.Answer = strings.Repeat("完整", 6000) + "\nlast line"
	out.Reset()
	cli.printPlan(desktopPlan{planProgress: p}, "a", true)
	if planPhase(p, "a") != "completed" || !strings.Contains(out.String(), d.Folder) || !strings.HasSuffix(out.String(), "last line\n") {
		t.Fatal("incomplete handoff view")
	}
}

func TestLinuxStepNoBlindReplay(t *testing.T) {
	var p planProgress
	if err := json.Unmarshal([]byte(`{"id":"P","revision":2,"phase":"blocked","editable":true,"resumable":true,"steps":[{"id":"review","delivery":"verify"}],"state":{"review":"failed"}}`), &p); err != nil {
		t.Fatal(err)
	}
	var cli terminal
	if !strings.Contains(planPhase(p, "a"), "可补充") {
		t.Fatal("missing recovery action")
	}
	for _, state := range []string{"uncertain", "recovering", "blocked", "queued", "completed"} {
		p.State["review"] = state
		for _, op := range []string{"guide", "redo", "extend"} {
			if cli.editStep(p, "review", op, "retry") == nil {
				t.Fatal(state, op)
			}
		}
	}
}

func TestLinuxShutdownWaitsForProfile(t *testing.T) {
	c := newLocalClient(t.TempDir())
	f, err := os.Create(filepath.Join(c.home, "service.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := c.waitStopped(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("shutdown returned while old profile was locked", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := c.waitStopped(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxMapReplay(t *testing.T) {
	path := os.Getenv("RHY_LINUX_REPLAY")
	if path == "" {
		t.Skip("set RHY_LINUX_REPLAY to a four-observer capture")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var views []localNetwork
	if err = json.Unmarshal(raw, &views); err != nil || len(views) != 4 {
		t.Fatal("bad capture", err)
	}
	for i, v := range views {
		var out strings.Builder
		cli := &terminal{out: &out}
		cli.printMap(v)
		n := 0
		for _, p := range v.Peers {
			if p.Connected && p.Route == "direct" {
				n++
			}
		}
		s := out.String()
		if !strings.Contains(s, "4 个节点") || strings.Count(s, "本机 → ") != n ||
			strings.Count(s, "邻居报告 · 间接可见") != 3-len(v.Peers) {
			t.Fatal(i, s)
		}
		t.Logf("observer %d%s", i, s)
	}
}

func TestLinuxSourceAndLocalAvailability(t *testing.T) {
	var out strings.Builder
	cli := &terminal{out: &out}
	var p desktopPlan
	if err := json.Unmarshal([]byte(`{"id":"S-one","phase":"completed","creator":"here","steps":[{"id":"s"}],"state":{"s":"completed"},"deliveries":{"s":{"folder":"/tmp/stale","digest":"v2","files":["out.md"]}},"unavailable":{"s":"v2"},"localMissing":{"s":true},"answer":"结果仍可查看"}`), &p); err != nil {
		t.Fatal(err)
	}
	cli.printPlan(p, "here", true)
	got := out.String()
	if strings.Contains(got, "/tmp/stale") || strings.Contains(got, "正在同步") || !strings.Contains(got, "本机副本已移除") || !strings.Contains(got, "交付源文件已移除") || !strings.Contains(got, "结果仍可查看") {
		t.Fatal(got)
	}
	p.LocalMissing = nil
	out.Reset()
	cli.printPlan(p, "here", true)
	if !strings.Contains(out.String(), "/tmp/stale") || !strings.Contains(out.String(), "交付源文件已移除") {
		t.Fatal(out.String())
	}
	p.Unavailable["s"] = "v1"
	out.Reset()
	cli.printPlan(p, "here", true)
	if strings.Contains(out.String(), "已移除") {
		t.Fatal(out.String())
	}
}
