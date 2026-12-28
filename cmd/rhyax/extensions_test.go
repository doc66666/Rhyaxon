package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestNamedSkillCoverage(t *testing.T) {
	const name = "skill.translate.v2"
	if containsSkillTag("用 skill.translate.v20", name) || !containsSkillTag("用 skill.translate.v2。", name) {
		t.Fatal("version boundary")
	}
	hosts, req := planSkills([]c.Resources{{Node: "worker", Tags: []string{name, "翻译"}}}, "请按翻译技能复核")
	if bindNamedSkill([]c.PlanStep{{Node: "desk", Requires: &c.Needs{Material: "daily.q6"}}}, hosts, req) {
		t.Fatal("ignored named skill")
	}
	steps := []c.PlanStep{{Node: "worker", Requires: &c.Needs{Tags: []string{"翻译"}}}}
	if !bindNamedSkill(steps, hosts, req) || len(steps[0].Requires.Tags) != 2 || steps[0].Requires.Tags[1] != name {
		t.Fatal("lost version")
	}
	if (skillSet{}).acceptsTags([]string{name}) {
		t.Fatal("unmounted version")
	}
}

func TestMCPPlannerSummaryAndDiscovery(t *testing.T) {
	r := c.Resources{Node: "worker", Tags: []string{"finance.reconcile", "skill.report.v2"}}
	for _, alias := range []string{"excel", "sqlite", "联系人查询"} {
		id := bridge.CapabilityID(alias)
		if id == "" || supportsNeed(c.Resources{Tags: []string{id}}, id) {
			t.Fatal("role alone not a data source", alias)
		}
		for _, op := range []string{"read", "lookup"} {
			tag := "mcp.example." + alias + "_" + op
			r.Tags = append(r.Tags, tag)
			r.MCP = append(r.MCP, c.ToolHint{Tag: tag, Description: alias + " " + op, Capability: id})
		}
		if !supportsNeed(r, id) {
			t.Fatal("authorized service not available", alias)
		}
	}
	before, _ := json.Marshal(r)
	view, _ := json.Marshal(planningDevices([]c.Resources{r}))
	after, _ := json.Marshal(r)
	if string(before) != string(after) || strings.Contains(string(view), "mcp.example") || strings.Contains(string(view), "excel read") || strings.Contains(string(view), "skill.report.v2") || !strings.Contains(string(view), "data.spreadsheet") || !strings.Contains(string(view), "finance.reconcile") || len(view) >= len(before) {
		t.Fatalf("bad projection %s", view)
	}
	r.MCP = r.MCP[:1]
	r.Skills = []c.SkillHint{{Tag: "skill.report.v2", Description: "private details"}}
	card := planningResources(r)
	if len(card.MCP)+len(card.Skills) != 0 || len(card.Tags) != 1 || len(card.CapabilityIDs) == 0 {
		t.Fatal("small catalog leaked or lost its capability", card)
	}
	hosts, requested := planSkills([]c.Resources{{Node: "worker", Tags: []string{"skill.report.v2", "skill.report.v3"}}}, "请用 skill.report.v2")
	hints := namedSkills(hosts, requested)
	if len(hints["worker"]) != 1 || hints["worker"][0] != "skill.report.v2" {
		t.Fatal("unrelated skill leaked", hints)
	}
}

func TestScopedProbeDirectory(t *testing.T) {
	s := &station{host: &bridge.Host{Owner: "lab", Node: "lab/hall"}}
	d := demoRegister(t, s)
	t.Cleanup(func() { _ = s.peripherals.remove(d.Ref) })
	other, err := s.registerPoint(t.Context(), "S5")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.peripherals.remove(other.Ref) })
	allowed := true
	port, _ := s.delegatedResources(nil, bridge.TextWork{
		GrantedDevices: []c.Peripheral{d},
		DeviceAllowed:  func(ref string, used bool) bool { return ref == d.Ref && allowed },
	})
	if port == nil || port.Skills || !port.Devices {
		t.Fatal("wrong device scope")
	}
	dir := func() string {
		t.Helper()
		out, err := port.Call(t.Context(), "list_capabilities", json.RawMessage("{}"))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := dir(); !strings.Contains(got, d.Ref) || strings.Contains(got, other.Ref) {
		t.Fatal(got)
	}
	query := func(ref string) json.RawMessage { return json.RawMessage(`{"ref":"` + ref + `"}`) }
	if _, err := port.Call(t.Context(), "invoke_capability", query(other.Ref)); err == nil {
		t.Fatal("unshared probe returned")
	}
	if out, err := port.Call(t.Context(), "invoke_capability", query(d.Ref)); err != nil || !strings.Contains(out, "29.9") {
		t.Fatal(out, err)
	}
	allowed = false
	if strings.Contains(dir(), d.Ref) {
		t.Fatal("withdrawn device still advertised")
	}
	for _, name := range []string{"inspect_device", "invoke_capability"} {
		if _, err := port.Call(t.Context(), name, query(d.Ref)); err == nil {
			t.Fatal("read after withdrawal", name)
		}
	}
}

func TestApprovedExtensions(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "freight"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(file, text string) string {
		p := filepath.Join(dir, file)
		if err := os.WriteFile(p, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("freight/SKILL.md", "approved workflow")
	s := &station{}
	for _, bad := range []string{`{"skills":[{"id":"../other","revision":"v1"}]}`, `{"skills":[{"id":"lab07-review","revision":"v1"}]}`, `{"probes":[{"point":"S3","command":{"path":"relative"}}]}`, `{"paths":["other"]}`} {
		if _, err := s.mountExtensions(ctx, write("catalog.json", bad)); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	path := write("catalog.json", `{"skills":[{"id":"freight","revision":"v1"}]}`)
	unmount, err := s.mountExtensions(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer unmount()
	write("freight/SKILL.md", "unapproved change")
	getPort := func(tags []string) rhyax.CapabilityPort {
		port, _ := s.delegatedResources(s.skills, bridge.TextWork{GrantedTags: tags})
		if port == nil {
			return nil
		}
		return port.Call
	}
	if getPort([]string{"skill.freight.v1"}) != nil {
		t.Fatal("local skill delegated")
	}
	out, err := s.agentCapability(ctx, "load_skill", json.RawMessage(`{"id":"freight"}`))
	if err != nil || out != "approved workflow" {
		t.Fatal(out, err)
	}
	if _, err = s.agentCapability(ctx, "load_skill", json.RawMessage(`{"id":"../freight"}`)); err == nil {
		t.Fatal("path lookup")
	}
	if _, err := s.reloadSkills(); err != c.ErrConflict {
		t.Fatal("edited in place without a new revision", err)
	}
	if sk := s.skillSnapshot()["freight"]; sk.body != "approved workflow" || sk.revision != "v1" {
		t.Fatal("failed reload changed the previous snapshot")
	}
	write("freight/SKILL.md", "approved workflow")
	write("catalog.json", `{"skills":[{"id":"freight","revision":"v2","delegated":true}]}`)
	if _, err := s.action(ctx, request{Op: "skills.reload", Payload: json.RawMessage(`{"path":"other"}`)}); err == nil {
		t.Fatal("accepted an alternate manifest path")
	}
	if _, err := s.action(ctx, request{Op: "skills.reload"}); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"skills.list", "context.history"} {
		if _, err := s.action(ctx, request{Op: op, Peer: "other/device"}); err != c.ErrDenied {
			t.Fatal("accepted a remote scope", op, err)
		}
	}
	list, err := s.action(ctx, request{Op: "skills.list"})
	data, _ := json.Marshal(list)
	if err != nil || !strings.Contains(string(data), `"revision":"v2"`) || !strings.Contains(string(data), `"delegated":true`) || strings.Contains(string(data), "approved workflow") {
		t.Fatal("skill list must return metadata only", string(data), err)
	}
	if getPort([]string{"skill.freight.v1"}) != nil {
		t.Fatal("old revision accepted")
	}
	grant := getPort([]string{"skill.freight.v2"})
	for _, example := range []struct {
		actual, requested string
		match             bool
	}{
		{"skill.freight.v1", "skill.freight.v2", false},
		{"skill.freight.v2", "other", false},
		{"skill.freight.v2", "skill.freight.v2", true},
	} {
		_, bind := s.delegatedResources(s.skillSnapshot(), bridge.TextWork{GrantedTags: []string{example.actual}, Requires: c.Needs{Tags: []string{example.requested}}, Instruction: "check"})
		body := bind([]byte(`{"inputs":"skill.freight.v2"}`))
		if strings.Contains(body, "approved workflow") != example.match {
			t.Fatal(body)
		}
	}
	if grant == nil {
		t.Fatal("missing scoped skill")
	}
	if out, err = grant(ctx, "list_capabilities", json.RawMessage("{}")); err != nil || strings.Contains(out, dir) || !strings.Contains(out, "freight") || strings.Contains(out, "workflow") {
		t.Fatal(out, err)
	}
	if _, err = grant(ctx, "invoke_capability", json.RawMessage("{}")); err == nil {
		t.Fatal("hardware authority leaked")
	}
}

func TestSkillIndexPrivacyAndScope(t *testing.T) {
	s := &station{skills: skillSet{
		"manual":  {body: "---\nname: manual\ndescription: 物料登记\n---\nLOCAL_BODY", revision: "v1", delegated: true, shareDescription: true},
		"other":   {body: "# 成本复核\nSECRET_RULE", revision: "v4", delegated: true},
		"private": {body: "# private\nPRIVATE_RULE", revision: "v1", shareDescription: true},
	}}
	tags := []string{"skill.manual.v1", "skill.other.v4"}
	binding, err := s.bindText(tags)
	hints := binding.Skills
	if err != nil || len(hints) != 1 || hints[0].Tag != "skill.manual.v1" || hints[0].Description != "物料登记" {
		t.Fatal("wrong public scope", hints, err)
	}
	for _, tag := range []string{"skill.private.v1", "skill.manual.v2"} {
		if _, err := s.bindText([]string{tag}); err == nil {
			t.Fatal("granted", tag)
		}
	}
	work := bridge.TextWork{GrantedTags: tags, Requires: c.Needs{Tags: tags}, Instruction: "skill.manual.v1", GrantedDevices: []c.Peripheral{{Ref: "x", ViewOnly: true}}, DeviceAllowed: func(string, bool) bool { t.Fatal("unexpected device call"); return false }}
	for _, project := range []bool{false, true} {
		work.Project = project
		if project {
			work.GrantedDevices[0].ViewOnly = false
		}
		port, bind := s.delegatedResources(s.skills, work)
		if port == nil || !port.Skills || port.Devices {
			t.Fatal("invalid scope")
		}
		before := bind([]byte("{}"))
		if !strings.Contains(before, "物料登记") || !strings.Contains(before, "成本复核") || strings.Contains(before, "private") || strings.Contains(before, "LOCAL_BODY") || strings.Contains(before, "SECRET_RULE") {
			t.Fatal(before)
		}
		body, err := port.Call(t.Context(), "load_skill", json.RawMessage(`{"id":"manual"}`))
		if err != nil || !strings.Contains(body, "LOCAL_BODY") {
			t.Fatal("missing body", err)
		}
		for op, q := range map[string]string{"load_skill": `{"id":"private"}`, "invoke_capability": `{"ref":"x"}`, "list_peers": "{}"} {
			if _, err := port.Call(t.Context(), op, json.RawMessage(q)); err == nil {
				t.Fatal("unexpected access", op)
			}
		}
	}
}
