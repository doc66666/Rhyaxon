package main

import (
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestProjectResumeOwnAdmission(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*voyage, *candidate)
		want   bool
	}{
		{"same paired owner", func(*voyage, *candidate) {}, true},
		{"explicit grant", func(_ *voyage, p *candidate) { p.automatic = false }, false},
		{"changed key", func(_ *voyage, p *candidate) { p.Fingerprint = "other" }, false},
		{"changed user", func(_ *voyage, p *candidate) { p.Subject = "other" }, false},
		{"changed profile", func(_ *voyage, p *candidate) { p.ProfileVersion++ }, false},
		{"expired", func(_ *voyage, p *candidate) { p.Expires = time.Now().Add(-time.Second) }, false},
		{"cross subnet", func(v *voyage, _ *candidate) { v.view.Parent = "parent" }, false},
		{"outstanding request", func(v *voyage, _ *candidate) { v.recovery.Pending = map[string]c.Request{"busy": {}} }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := &voyage{view: planProgress{Project: true}, recovery: continuation{
				Pins: map[string]string{"D": "key"}, Grants: map[string]string{"D": "expired"},
				Profiles: map[string]planningProfile{"D": {Node: "D", Subject: "owner", Fingerprint: "key", Version: 2}},
			}}
			p := candidate{automatic: true, project: true, grant: "fresh", Resources: c.Resources{Node: "D", Subject: "owner", Fingerprint: "key", ProfileVersion: 2, Expires: time.Now().Add(time.Minute)}}
			tc.change(v, &p)
			if got := v.refreshOwnAdmission("owner", p); got != tc.want || (v.recovery.Grants["D"] == "fresh") != tc.want {
				t.Fatal("admission mismatch")
			}
		})
	}
}

func TestProjectCompletedHandoffCandidate(t *testing.T) {
	v := &voyage{view: planProgress{Project: true, State: map[string]string{"guide": "running"}, Takeovers: []takeover{{From: "linux", To: "B", Step: "guide"}}}, recovery: continuation{Pins: map[string]string{"linux": "key"}}}
	if _, ok := v.candidatePins(nil)["linux"]; ok {
		t.Fatal("handoff still running")
	}
	v.view.State["guide"] = "completed"
	if v.candidatePins(nil)["linux"] != "key" {
		t.Fatal("unrelated work should re-check the original device")
	}
	if _, ok := v.candidatePins(map[string]c.Request{"other": {To: "linux"}})["linux"]; ok {
		t.Fatal("pending loss must remain fenced")
	}
}
