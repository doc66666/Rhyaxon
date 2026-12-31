package main

import (
	"context"
	"encoding/json"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/sandbox"
)

const maxSlotHint = 4096

var _ c.Directory = (*station)(nil)

func (s *station) localResources() c.Resources {
	h := s.host
	var material string
	if s.guides != nil {
		name := strings.ToLower(s.guides["collection"] + "." + s.guides["current"])
		if bridge.ValidMaterial(name) {
			material = name
		}
	}
	free, queueable, unlimited := s.engine.Capacity()
	// Legacy peers understand only a bounded availability hint. This
	// projection never changes how many jobs the local scheduler admits.
	r := c.Resources{Queueable: queueable, Unlimited: unlimited, Material: material, PeerReads: true, Devices: s.peripherals.snapshot(), Node: h.Node, Subject: h.Owner, Fingerprint: s.fingerprint, OS: runtime.GOOS, Arch: runtime.GOARCH, CPU: runtime.NumCPU(), Slots: min(free, maxSlotHint), Tools: s.tools, Online: true, Route: "local"}
	s.card.apply(&r)
	if r.CommunicationOnly() {
		r.Slots = 0
		r.Queueable = false
		r.Unlimited = false
		r.PeerReads = false
	}
	r.CapabilityIDs = bridge.CapabilityIDs(r)
	return r
}
func discoverTools() []string {
	tools := []string{}
	for _, name := range []string{"git", "go", "node", "python", "python3", "java", "cargo", "docker", "ffmpeg", "cmake", "gcc", "nvidia-smi"} {
		if _, err := sandbox.FindTool(name); err == nil {
			tools = append(tools, name)
		}
	}
	if runtime.GOOS != "windows" && slices.Contains(tools, "python3") && !slices.Contains(tools, "python") {
		tools = append(tools, "python")
	}
	return tools
}
func (s *station) Candidates(ctx context.Context, p c.Principal, n c.Needs) ([]c.Resources, error) {
	if p.TaskID == "" || p != s.host.OwnerFor(p.TaskID) {
		return nil, c.ErrDenied
	}
	if s.link == nil {
		return nil, c.ErrDisabled
	}
	found, err := s.link.lookup(ctx, searchSpec{Kind: "profile", Tags: n.Tags, localOnly: true, Limit: maxHints})
	if err != nil {
		return nil, err
	}
	checked := map[string]bool{}
	for _, hint := range found.Hints {
		checked[hint.Node] = true
	}
	var peers []localPeer
	for _, peer := range s.link.localPeers().Peers {
		if checked[peer.Node] {
			peers = append(peers, peer)
		}
	}
	return bridge.Match(s.profiles(peers), n, time.Now())
}
func (s *station) profiles(peers []localPeer) []c.Resources {
	profiles := []c.Resources{}
	for _, peer := range peers {
		if !peer.Online {
			continue
		}
		p, ok := s.link.Identity(peer.Node)
		if !ok {
			continue
		}
		var profile *c.Resources
		var files []c.Artifact
		for _, item := range peer.Shares {
			if item.Peer != s.host.Node || time.Now().After(item.Expires) {
				continue
			}
			if (item.Kind == "profile" || item.Kind == "plan" && item.Automatic && !item.Project && item.BoundTask == "") && item.Profile != nil {
				r := item.Profile
				// Never take identity, online status, lease, or file catalog from
				// self-advertised profile fields.
				if r.CPU <= 0 || r.CPU > 65536 || r.Slots < 0 || r.Slots > maxSlotHint {
					continue
				}
				if _, err := bridge.Labels([]string{r.Arch, r.OS}); err != nil {
					continue
				}
				tools, err := bridge.Labels(r.Tools)
				if err != nil {
					continue
				}
				tags, err := bridge.Labels(r.Tags)
				if err != nil {
					continue
				}
				if !validCardText(r.DisplayName, r.Role, r.Description) {
					continue
				}
				profile = &c.Resources{ProfileVersion: r.ProfileVersion, DisplayName: r.DisplayName, Role: r.Role, Description: r.Description, Devices: bridge.DeviceView(r.Devices, true), Node: peer.Node, Subject: p.Subject, Fingerprint: s.link.Pin(peer.Node), Online: true, Route: peer.Route, Expires: item.Expires, OS: r.OS, Arch: r.Arch, CPU: r.CPU, Slots: r.Slots, Unlimited: r.Unlimited, Queueable: r.Queueable, Tags: tags, Tools: tools}
			}
			if item.Kind == "file" && item.Artifact != nil && item.Artifact.Ref == item.ID {
				files = append(files, *item.Artifact)
			}
		}
		if profile != nil {
			profile.Files = files
			profiles = append(profiles, *profile)
		}
	}
	return profiles
}
func (s *station) promptDirectory(snapshot localNetwork) string {
	rows := snapshot.Peers
	peers := make([]c.VisiblePeer, 0, len(rows))
	for _, r := range rows {
		peers = append(peers, r.VisiblePeer)
	}
	profiles := s.profiles(rows)
	for i := range profiles {
		profiles[i].Files = nil
	}
	b, _ := json.Marshal(struct {
		Peers    []c.VisiblePeer
		Profiles []c.Resources
	}{peers, profiles})
	return string(b)
}
