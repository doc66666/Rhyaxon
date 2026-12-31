package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestRecoverFinalText(t *testing.T) {
	for _, raw := range []string{`{"answer":"first\nsecond"`, `{"answer":"\u5b8c\u6210"`} {
		if b, ok := recoverFinalText(raw, "answer"); !ok || !strings.Contains(b, "恢复正文") {
			t.Fatal(b)
		}
	}
	for _, raw := range []string{`{"answer":"still here","redo":"again"`, `{"answer":"cut`, "plain text"} {
		if b, ok := recoverFinalText(raw, "answer"); ok || !strings.Contains(b, "格式异常") {
			t.Fatalf("%t %q", ok, b)
		}
	}
}

func TestReadOnlyReceiptReplay(t *testing.T) {
	if os.Getenv("RHYAX_TEST_RECEIPT_STDIN") != "1" {
		t.Skip("optional signed-in replay")
	}
	var turns []struct{ Body string }
	if err := json.NewDecoder(os.Stdin).Decode(&turns); err != nil || len(turns) == 0 {
		t.Fatal("no receipt")
	}
	raw := turns[len(turns)-1].Body
	var expected struct{ Answer string }
	if json.Valid([]byte(raw)) || json.Unmarshal([]byte(raw+"}"), &expected) != nil || expected.Answer == "" {
		t.Fatal("unexpected capture")
	}
	body, ok := recoverFinalText(raw, "answer")
	if !ok || !strings.HasSuffix(body, expected.Answer) {
		t.Fatal("recovery mismatch")
	}
	t.Logf("incomplete JSON runes=%d recovered answer runes=%d exact match, no model calls", len([]rune(raw)), len([]rune(expected.Answer)))
}

func TestMissingSourceQuiesces(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "axon-1")
	d := bridge.Delivery{Folder: dir, Files: []string{"file.md"}, Digest: "fingerprint"}
	v := &voyage{view: planProgress{ID: "S-one", Goal: "test", Phase: "completed", Answer: "kept", Deliveries: map[string]bridge.Delivery{"generate": d}}}
	s := &station{host: &bridge.Host{Node: "owner/one"}}
	v.view.Creator = "owner/two"
	v.view.Coordinator = s.host.Node
	before := portablePlan(v.view)
	if !pendingFiles(before, before.Creator) {
		t.Fatal("missing setup")
	}
	s.checkPlanFiles(v, root)
	after := portablePlan(v.view)
	shown := presentedPlan(after, after.Creator)
	if pendingFiles(after, after.Creator) || shown.Phase != "completed" || !strings.Contains(shown.Answer, "kept") || !strings.Contains(shown.Answer, "已移除") {
		t.Fatal(shown)
	}
	if before.missingSource("generate") {
		t.Fatal("snapshot mutated")
	}
	d.Folder = ""
	d.Digest = "new version"
	after.Deliveries["generate"] = d
	if !pendingFiles(after, after.Creator) {
		t.Fatal("suppressed new files")
	}
	s.checkPlanFiles(v, filepath.Join(root, "unmounted"))
}

func TestPhoneNeverExecutes(t *testing.T) {
	for _, platform := range []string{"Android", "ios", "iPadOS"} {
		now := time.Now()
		profile := c.Resources{Node: "owner/phone", Subject: "owner", Fingerprint: "test", Online: true, Expires: now.Add(time.Minute), OS: platform, Slots: 100, Queueable: true, PeerReads: true}
		desktop := profile
		desktop.OS = "windows"
		desktop.Node = "owner/laptop"
		if matches, err := bridge.Match([]c.Resources{desktop, profile}, c.Needs{}, now); err != nil || len(matches) != 1 || matches[0].Node != desktop.Node {
			t.Fatalf("candidate selection: %+v %v", matches, err)
		}
		h := &bridge.Host{Node: profile.Node, Owner: "owner", Profile: func() c.Resources { return profile }, ProjectPin: func(string) string { return "paired" }, OpenText: func() bridge.TextWorker { return bridge.TextWorker{} }}
		if !mobilePlatform(platform) {
			t.Fatal(platform)
		}
		if _, err := h.AllowSwarm(context.Background(), "owner/other", nil, "", nil); err != c.ErrDisabled {
			t.Fatal("published mobile offer")
		}
	}
	if mobilePlatform("windows") {
		t.Fatal("desktop")
	}
}

func TestSwarmUnknownScopeNoDispatch(t *testing.T) {
	if (swarmRequest{Kind: "delegate", Node: "owner/other", Question: "test"}).valid("owner/self", map[string]string{"owner/self": "yes"}) {
		t.Fatal("unverified target accepted")
	}
	if _, err := decodeSwarmDecision(`{"action":"handoff","node":"owner/other","text":"pending"`); err == nil {
		t.Fatal("invalid routing")
	}
}

func TestSwarmLocalitySurvivesHandoff(t *testing.T) {
	owner := "u-" + strings.Repeat("1", 32) + "/d-"
	a, b := owner+strings.Repeat("2", 32), owner+strings.Repeat("3", 32)
	v := &voyage{}
	v.view.Creator = a
	v.recovery.Profiles = map[string]planningProfile{a: {Name: "Laptop"}, b: {Name: "Cloud"}}
	v.recovery.Dialogue = "related"
	if d := v.deviceDialogueLocked(b); !strings.Contains(d, "发起设备） · Laptop") || !strings.Contains(d, "相对用户为远端） · Cloud") || !strings.HasSuffix(d, "related") {
		t.Fatal(d)
	}
	v.view.Parent = "cross"
	if d := v.deviceDialogueLocked(b); d != "" {
		t.Fatal("leaked history")
	}
}

func TestFinalVerdictFallback(t *testing.T) {
	for _, raw := range []string{`{"text":"正文"}`, "正文", `{"answer":"正文","redo":"danger"`} {
		d, err := finalVerdict(raw)
		if d.Answer != "" || d.Redo != "" || err == nil || !strings.Contains(err.Error(), "正文") {
			t.Fatal(d, err)
		}
	}
	d, err := finalVerdict(`{"answer":"正文"`)
	if err != nil || !strings.Contains(d.Answer, "正文") {
		t.Fatal(d, err)
	}
}
