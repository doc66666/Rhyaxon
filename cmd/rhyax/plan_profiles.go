package main

import (
	"github.com/doc66666/Rhyaxon/internal/bridge"
	"slices"
	"strings"
)

// Immutable planning inputs live in the coordinator checkpoint. No files,
// live device state, grant credentials or slots are recorded here.
type planningProfile struct {
	Node, Subject, Fingerprint string
	Version                    uint64
	Name, Role, Description    string
	OS, Arch                   string
	CPU                        int
	Tools, Tags                []string
}
type assignmentLabel struct {
	Version uint64 `json:"version"`
	Name    string `json:"name"`
	Role    string `json:"role"`
}

// Called only after checking the original grant and authenticated peer.
// Never revive missing tools, leases, probes, materials or busy capacity.
func (v *voyage) assignedProfile(p candidate) candidate {
	v.mu.Lock()
	defer v.mu.Unlock()
	r := &p.Resources
	if p.grant == "" || p.grant != v.recovery.Grants[r.Node] || v.recovery.Pins[r.Node] != r.Fingerprint {
		return p
	}
	if v.recovery.Profiles == nil {
		v.recovery.Profiles = map[string]planningProfile{}
	}
	old, ok := v.recovery.Profiles[r.Node]
	if !ok {
		v.recovery.Profiles[r.Node] = planningProfile{Node: r.Node, Subject: r.Subject, Fingerprint: r.Fingerprint, Version: r.ProfileVersion, Name: r.DisplayName, Role: r.Role, Description: r.Description, OS: r.OS, Arch: r.Arch, CPU: r.CPU, Tools: slices.Clone(r.Tools), Tags: slices.Clone(r.Tags)}
	} else if old.Subject == r.Subject && old.Fingerprint == r.Fingerprint && old.Node == r.Node {
		r.ProfileVersion, r.DisplayName, r.Role, r.Description = old.Version, old.Name, old.Role, old.Description
		r.OS, r.Arch, r.CPU = old.OS, old.Arch, old.CPU
		current := r.Tags
		r.Tags = slices.DeleteFunc(slices.Clone(old.Tags), func(tag string) bool {
			return (strings.HasPrefix(tag, "mcp.") || strings.HasPrefix(tag, "skill.")) && !slices.Contains(current, tag)
		})
		r.Tools = intersection(old.Tools, r.Tools)
		r.CapabilityIDs = bridge.CapabilityIDs(*r)
	}
	return p
}
func (v *voyage) labelsLocked() map[string]assignmentLabel {
	var labels map[string]assignmentLabel
	for _, st := range v.view.Steps {
		if d, ok := v.recovery.Profiles[st.Node]; ok && d.Version > 0 {
			if labels == nil {
				labels = map[string]assignmentLabel{}
			}
			labels[st.ID] = assignmentLabel{d.Version, d.Name, d.Role}
		}
	}
	return labels
}
