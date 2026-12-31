package main

import (
	"github.com/doc66666/Rhyaxon/internal/bridge"
	"slices"
	"strings"
)

// Immutable planning inputs live in the coordinator checkpoint. No files,
// live device state, grant credentials or slots are recorded here.
type planningProfile struct {
	Automatic                  bool `json:"automatic,omitempty"`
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
		v.recovery.Profiles[r.Node] = planningProfile{Automatic: p.automatic, Node: r.Node, Subject: r.Subject, Fingerprint: r.Fingerprint, Version: r.ProfileVersion, Name: r.DisplayName, Role: r.Role, Description: r.Description, OS: r.OS, Arch: r.Arch, CPU: r.CPU, Tools: slices.Clone(r.Tools), Tags: slices.Clone(r.Tags)}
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

// Refresh only an originally automatic same-owner offer. A new credential
// can never replace a pending operation, a manual permission or a peer pin.
func (v *voyage) currentOffer(p candidate) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	old := v.recovery.Profiles[p.Node]
	if p.project != v.view.Project || p.grant == "" || v.recovery.Grants[p.Node] == "" {
		return false
	}
	if p.grant == v.recovery.Grants[p.Node] {
		return true
	}
	if !old.Automatic || !p.automatic || p.Subject != v.station.host.Owner || p.Subject != old.Subject || old.Version == 0 ||
		old.Version != p.ProfileVersion || p.Fingerprint == "" || p.Fingerprint != v.recovery.Pins[p.Node] || old.Fingerprint != p.Fingerprint || v.view.Parent != "" {
		return false
	}
	for _, pending := range v.recovery.Pending {
		if pending.To == p.Node {
			return false
		}
	}
	v.recovery.Grants[p.Node] = p.grant
	v.view.Events = append(v.view.Events, v.nodeLabelLocked(p.Node)+" 已重新核验自有设备接单资格")
	return true
}

// Locality is relative to the author, independent of the current holder or
// leader. Carry it as turn data even when there is no history to retrieve.
// Caller holds v.mu. No cross-user task inherits the private device map.
func (v *voyage) deviceDialogueLocked(worker string) string {
	d := v.recovery.Dialogue
	if v.view.Parent != "" {
		return ""
	}
	owner, _, _ := strings.Cut(v.view.Creator, "/")
	if !managedOwner(owner) || !validManagedNode(v.view.Creator, owner) || !validManagedNode(worker, owner) {
		return d
	}
	label := func(id string) string {
		name := v.recovery.Profiles[id].Name
		if name != "" {
			return name + " · " + id
		}
		return id
	}
	relation := "远端"
	if worker == v.view.Creator {
		relation = "发起端"
	}
	return "用户原话中的本机（发起设备） · " + label(v.view.Creator) + "\n当前执行设备（相对用户为" + relation + "） · " + label(worker) + "\n" + d
}
