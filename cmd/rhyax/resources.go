package main

import (
	"context"
	"encoding/json"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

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
	return c.Resources{Material: material, PeerReads: true, Devices: s.peripherals.snapshot(), Node: h.Node, Subject: h.Owner, Fingerprint: s.fingerprint, OS: runtime.GOOS, Arch: runtime.GOARCH, CPU: runtime.NumCPU(), Slots: s.engine.FreeSlots(), Tools: s.tools, Online: true, Route: "local"}
}
func discoverTools() []string {
	tools := []string{}
	for _, name := range []string{"git", "go", "node", "python", "python3", "java", "cargo", "docker", "ffmpeg", "cmake", "gcc", "nvidia-smi"} {
		if _, err := exec.LookPath(name); err == nil {
			tools = append(tools, name)
		}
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
	peers, err := s.link.Directory(ctx)
	if err != nil {
		return nil, err
	}
	return bridge.Match(s.profiles(ctx, peers), n, time.Now())
}
func (s *station) profiles(ctx context.Context, peers []c.VisiblePeer) []c.Resources {
	var wg sync.WaitGroup
	out := make(chan c.Resources, len(peers))
	for _, peer := range peers {
		if !peer.Online {
			continue
		}
		wg.Go(func() {
			p, ok := s.link.Identity(peer.Node)
			if !ok {
				return
			}
			var shares []bridge.Share
			if s.host.Call(ctx, s.link, peer.Node, bridge.Share{Task: "directory"}, "share.list", nil, &shares) != nil {
				return
			}
			var profile *c.Resources
			var files []c.Artifact
			for _, item := range shares {
				if item.Peer != s.host.Node || time.Now().After(item.Expires) {
					continue
				}
				if item.Kind == "profile" && item.Profile != nil {
					r := item.Profile
					// Never take identity, online status, lease, or file catalog from
					// self-advertised profile fields.
					if r.CPU <= 0 || r.CPU > 65536 || r.Slots < 0 || r.Slots > 4096 {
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
					profile = &c.Resources{Devices: bridge.DeviceView(r.Devices, true), Node: peer.Node, Subject: p.Subject, Fingerprint: s.link.Pin(peer.Node), Online: true, Route: peer.Route, Expires: item.Expires, OS: r.OS, Arch: r.Arch, CPU: r.CPU, Slots: r.Slots, Tags: tags, Tools: tools}
				}
				if item.Kind == "file" && item.Artifact != nil && item.Artifact.Ref == item.ID {
					files = append(files, *item.Artifact)
				}
			}
			if profile != nil {
				profile.Files = files
				out <- *profile
			}
		})
	}
	wg.Wait()
	close(out)
	profiles := []c.Resources{}
	for r := range out {
		profiles = append(profiles, r)
	}
	return profiles
}
func (s *station) promptDirectory(ctx context.Context, peers []c.VisiblePeer) string {
	profiles := s.profiles(ctx, peers)
	for i := range profiles {
		profiles[i].Files = nil
	}
	b, _ := json.Marshal(struct {
		Peers    []c.VisiblePeer
		Profiles []c.Resources
	}{peers, profiles})
	return string(b)
}
