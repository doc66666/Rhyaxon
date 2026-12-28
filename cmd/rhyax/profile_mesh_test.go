//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func enrolledStation(t *testing.T, node string, model rhyax.Model) *station {
	e, err := rhyax.New("", model)
	mustPlan(t, err)
	t.Cleanup(e.Close)
	s := localStation(e, node)
	mustPlan(t, s.connect(t.TempDir(), "127.0.0.1:0"))
	t.Cleanup(func() { s.link.Close() })
	return s
}

func TestEnrollmentScope(t *testing.T) {
	ctx := t.Context()
	first, err := enrollIdentity(t.TempDir(), "create", nil)
	mustPlan(t, err)
	a := enrolledStation(t, first, offline{})
	inv, err := a.action(ctx, request{Op: "inviteOwn"})
	mustPlan(t, err)
	dir := t.TempDir()
	raw, _ := json.Marshal(inv)
	copy := *inv.(*mesh.Invitation)
	copy.Inviter.Subject = freshID("u-")
	forged, _ := json.Marshal(copy)
	if _, err = enrollIdentity(dir, "join", forged); err == nil {
		t.Fatal("accepted edited invitation")
	}
	external, err := a.action(ctx, request{Op: "invite"})
	mustPlan(t, err)
	outside, _ := json.Marshal(external)
	if _, err = enrollIdentity(dir, "join", outside); err == nil {
		t.Fatal("external invitation adopted an owner")
	}
	if id, err := savedStation(dir); err != nil || id != "" {
		t.Fatal(id, err)
	}
	second, err := enrollIdentity(dir, "join", raw)
	mustPlan(t, err)
	b := enrolledStation(t, second, offline{})
	foreign, err := enrollIdentity(dir, "create", nil)
	mustPlan(t, err)
	z := enrolledStation(t, foreign, offline{})
	if a.host.Owner != b.host.Owner || z.host.Owner == a.host.Owner || first == second || a.fingerprint == b.fingerprint {
		t.Fatal("ownership collision")
	}
	if _, err = z.action(ctx, request{Op: "accept", Payload: raw}); !errors.Is(err, c.ErrDenied) {
		t.Fatal("foreign own invite", err)
	}
	if _, err = b.action(ctx, request{Op: "accept", Payload: outside}); !errors.Is(err, c.ErrDenied) {
		t.Fatal("external paired as owner", err)
	}
	// Even a valid acceptance emitted outside the workbench cannot
	// convert an external invitation into a same-user pairing.
	bad, err := b.link.(*meshLink).AcceptInvitation(external.(*mesh.Invitation), mesh.AcceptOptions{InviterAudience: "own-device"})
	mustPlan(t, err)
	forged, _ = json.Marshal(bad)
	if _, err = a.action(ctx, request{Op: "complete", Payload: forged}); !errors.Is(err, c.ErrDenied) || a.link.Pin(second) != "" {
		t.Fatal("unscoped pairing", err)
	}
	pair := func(peer *station, bits []byte) {
		old := peer.reviewCard()
		reply, err := peer.action(ctx, request{Op: "accept", Payload: bits})
		mustPlan(t, err)
		body, _ := json.Marshal(reply)
		_, err = a.action(ctx, request{Op: "complete", Payload: body})
		mustPlan(t, err)
		if before := peer.reviewCard(); before.Scan == old.Scan || before.Draft.Version != 0 || len(peer.host.List("")) != 0 {
			t.Fatal("join skipped scan or published draft")
		}
	}
	pair(b, raw)
	pair(z, outside)
	if _, err = b.action(ctx, request{Op: "allowPlan", Peer: first}); !errors.Is(err, c.ErrConflict) {
		t.Fatal("unconfirmed card published")
	}
	if _, err = b.action(ctx, request{Op: "profile.review", Peer: first}); !errors.Is(err, c.ErrDenied) {
		t.Fatal("remote profile editor")
	}
	if _, err = a.action(ctx, request{Op: "allowIntro", Peer: foreign, Tags: []string{"test"}}); err == nil {
		t.Fatal("cross user introduction")
	}
	review := b.reviewCard()
	review.Draft.Role = "联调"
	mustPlan(t, b.saveCard(review.Draft, review.Scan))
	_, err = b.action(ctx, request{Op: "allowPlan", Peer: first})
	mustPlan(t, err)
	got := a.available(ctx, "enrollment", map[string]string{second: b.fingerprint})
	if len(got) != 1 || got[0].Subject != a.host.Owner || got[0].ProfileVersion != 1 || got[0].Role != "联调" {
		t.Fatal("invalid paired profile", got)
	}
}

func TestCardRevisionAndScope(t *testing.T) {
	a := planNode(t, "local", offline{})
	r := a.reviewCard()
	if r.Scan == "" || r.Resources.CPU < 1 {
		t.Fatal("no inventory")
	}
	d := r.Draft
	d.Name, d.Role, d.Description = "机房电脑", "编译", "适合构建"
	d.Tags = []string{"Build", "build"}
	d.Tools = []string{"uninstalled-tool"}
	if err := a.saveCard(d, r.Scan); !errors.Is(err, c.ErrInvalid) {
		t.Fatal("invented tool")
	}
	d.Tools = nil
	a.rescan()
	if err := a.saveCard(d, r.Scan); !errors.Is(err, c.ErrConflict) {
		t.Fatal("stale scan")
	}
	r = a.reviewCard()
	mustPlan(t, a.saveCard(d, r.Scan))
	if err := a.saveCard(d, r.Scan); !errors.Is(err, c.ErrConflict) {
		t.Fatal("stale writer")
	}
	if got := a.localResources(); got.Role != "编译" || got.ProfileVersion != 1 || !slices.Equal(got.Tags, []string{"build"}) || len(got.Tools) != 0 {
		t.Fatal(got)
	}
	bad := a.reviewCard().Draft
	bad.Role = "line\nbreak"
	if err := a.saveCard(bad, r.Scan); !errors.Is(err, c.ErrInvalid) {
		t.Fatal("accepted control chars")
	}
	if got := a.reviewCard(); got.Draft.Role != "编译" || got.Draft.Version != 1 {
		t.Fatal("invalid edit escaped")
	}
}

func TestProfileSuggestionScope(t *testing.T) {
	var calls atomic.Int32
	var b *station
	b = planNode(t, "subject", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Role != "profile" || in.Tool != nil || in.Capabilities != nil || in.Context != "" || len(in.Snapshots) > 0 || strings.Contains(in.Goal, "lab/subject") {
			return "", errors.New("unexpected access in draft")
		}
		if calls.Add(1) == 1 {
			return `{"role":"归档","tags":["归档"],"description":"整理文件","tools":["fake"]}`, nil
		}
		b.rescan()
		return `{"role":"归档","tags":["归档"],"description":"整理文件"}`, nil
	}))
	survey := b.reviewCard()
	ask := func(peer string, tools []string, want error) {
		t.Helper()
		raw, _ := json.Marshal(profileHints{Scan: survey.Scan, Tools: tools})
		_, err := b.action(t.Context(), request{Op: "profile.suggest", Peer: peer, Payload: raw})
		if !errors.Is(err, want) {
			t.Fatal("suggestion boundary", err, want)
		}
	}
	ask("lab/other", nil, c.ErrDenied)
	ask("", []string{"not-installed"}, c.ErrInvalid)
	if calls.Load() != 0 {
		t.Fatal("invalid request reached provider")
	}
	ask("", nil, c.ErrInvalid)
	ask("", nil, c.ErrConflict)
	ask("", nil, c.ErrConflict)
	if calls.Load() != 2 || b.card.version() != 0 || len(b.host.List("")) != 0 {
		t.Fatal("stale or unsolicited draft used")
	}
}

func TestAssignedCardSurvivesEdits(t *testing.T) {
	var plans, turns atomic.Int32
	ctx := t.Context()
	owner := freshID("u-")
	worker := owner + "/" + freshID("d-")
	a := enrolledStation(t, owner+"/"+freshID("d-"), modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Role == "navigator" {
			plans.Add(1)
			if !strings.Contains(in.Goal, "audio") || !strings.Contains(in.Goal, "recording desk") {
				return "", errors.New("missing approved card")
			}
			return `{"steps":[{"id":"first","node":"` + worker + `","check":"start"},{"id":"next","node":"` + worker + `","check":"finish","depends":["first"],"requires":{"tags":["audio"],"tools":["git"]}}]}`, nil
		}
		return `{"answer":"ok"}`, nil
	}))
	started := make(chan struct{})
	resume := make(chan struct{})
	b := enrolledStation(t, worker, modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if turns.Add(1) == 1 {
			close(started)
			select {
			case <-resume:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		return "done", nil
	}))
	inv, err := a.action(ctx, request{Op: "inviteOwn"})
	mustPlan(t, err)
	raw, _ := json.Marshal(inv)
	acc, err := b.action(ctx, request{Op: "accept", Payload: raw})
	mustPlan(t, err)
	reply, _ := json.Marshal(acc)
	_, err = a.action(ctx, request{Op: "complete", Payload: reply})
	mustPlan(t, err)
	r := b.reviewCard()
	if !slices.Contains(r.Found, "git") {
		t.Skip("uses git inventory")
	}
	d := profileDraft{Name: "recording desk", Role: "mixing", Tags: []string{"audio"}, Tools: []string{"git"}}
	mustPlan(t, b.saveCard(d, r.Scan))
	granted, err := b.action(ctx, request{Op: "allowPlan", Peer: a.host.Node})
	mustPlan(t, err)
	grant := granted.(bridge.Share)
	grant.Profile.Tags[0] = "mutated"
	id, err := a.startPlan(planInput{Goal: "group", Peers: []string{b.host.Node}})
	mustPlan(t, err)
	v := a.plans.get(id)
	defer v.cancel()
	select {
	case <-started:
	case <-v.done:
		t.Fatal(v.snapshot())
	case <-time.After(12 * time.Second):
		t.Fatal("no admission")
	}
	raw, err = os.ReadFile(v.path)
	mustPlan(t, err)
	var checkpoint planRecord
	mustPlan(t, json.Unmarshal(raw, &checkpoint))
	if checkpoint.Resume.Profiles[b.host.Node].Version != 1 {
		t.Fatal("no durable profile snapshot")
	}
	// A second approval of the same edition is for the next task only.
	_, err = b.action(ctx, request{Op: "allowPlan", Peer: a.host.Node})
	mustPlan(t, err)
	if found := a.available(ctx, id, map[string]string{b.host.Node: b.fingerprint}); len(found) != 1 || found[0].grant != grant.ID {
		t.Fatal("same edition approval displaced a running task")
	}
	d = profileDraft{Version: 1, Name: "new desk", Role: "indexing", Tags: []string{"image"}}
	mustPlan(t, b.saveCard(d, r.Scan))
	if got := b.host.List(a.host.Node)[0]; got.ID != grant.ID || got.Profile.Role != "mixing" || got.Profile.Tags[0] != "audio" {
		t.Fatal("grant mutated", got)
	}
	next, err := b.action(ctx, request{Op: "allowPlan", Peer: a.host.Node})
	mustPlan(t, err)
	fresh := next.(bridge.Share)
	if fresh.Profile.ProfileVersion != 2 || fresh.Profile.Role != "indexing" || !slices.Equal(fresh.Profile.Tags, []string{"image"}) || len(fresh.Profile.Tools) != 0 {
		t.Fatal("new version not used")
	}
	close(resume)
	select {
	case <-v.done:
	case <-time.After(20 * time.Second):
		t.Fatal("plan stalled after card edit")
	}
	out := v.snapshot()
	if plans.Load() != 1 || turns.Load() != 2 || out.Phase != "completed" || out.Assignments["next"].Version != 1 || out.Assignments["first"].Role != "mixing" || len(out.Takeovers) > 0 {
		t.Fatal(out, plans.Load(), turns.Load())
	}
	graph, err := a.planGraph(id)
	mustPlan(t, err)
	if strings.Contains(string(graph), "recording desk") || strings.Contains(string(graph), "assignments") {
		t.Fatal("profile escaped to viewer")
	}
	// The previous grant is still alive, but the actual tool is gone.
	b.card.mu.Lock()
	b.card.found = nil
	b.card.mu.Unlock()
	candidates := a.available(ctx, id, map[string]string{b.host.Node: b.fingerprint})
	if len(candidates) != 1 || candidates[0].grant != grant.ID || len(v.assignedProfile(candidates[0]).Tools) != 0 {
		t.Fatal("snapshot revived unavailable tool")
	}
	newCandidates := a.available(ctx, "new-task", map[string]string{b.host.Node: b.fingerprint})
	if len(newCandidates) != 1 || newCandidates[0].grant != fresh.ID || newCandidates[0].ProfileVersion != 2 {
		t.Fatal("wrong version on new task")
	}
	b.host.Revoke(fresh.ID)
	b.host.Revoke(grant.ID)
	if len(a.available(ctx, id, map[string]string{b.host.Node: b.fingerprint})) != 0 {
		t.Fatal("revocation bypassed")
	}
}
