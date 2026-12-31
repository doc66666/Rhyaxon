package main

import (
	"context"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

type workStatus struct {
	Paused       bool
	ProfileReady bool
	Slots        int
}

func (a workStatus) reason() string {
	switch {
	case a.Paused:
		return "设备已暂停接单"
	case !a.ProfileReady:
		return "设备尚未完成档案配置"
	case a.Slots < 1:
		return "设备没有可用执行槽位或模型"
	default:
		return "设备在线，当前没有可用的任务授权"
	}
}

type ownWorkGate struct {
	mu       sync.Mutex
	checking bool
	sandbox  bool
	retry    time.Time
}

func (s *station) workEpoch(p c.Principal) string {
	if !managedOwner(s.host.Owner) || p.Audience != "own-device" || p.Subject != s.host.Owner || p.Node == s.host.Node {
		return ""
	}
	link, ok := s.link.(deskLink)
	if !ok {
		return ""
	}
	return link.ownerEpochs()[p.Node]
}
func (s *station) ownWorkPaused() bool {
	s.desk.mu.Lock()
	defer s.desk.mu.Unlock()
	return s.communicationOnly() || s.desk.state.PauseOwnWork
}
func (s *station) pauseOwnWork(pause bool) error {
	pause = pause || s.communicationOnly()
	g := &s.workGate
	g.mu.Lock()
	defer g.mu.Unlock()
	s.desk.mu.Lock()
	err := s.desk.update(func(d *deskState) { d.PauseOwnWork = pause })
	s.desk.mu.Unlock()
	if err == nil && pause {
		s.host.StopOwnWork()
	} else if err == nil {
		s.host.ResumeOwnWork()
	}
	return err
}

// A slow Docker/AppContainer probe must not hold the P2P directory open.
// Only advertise engineering once our own sandbox actually started.
func (s *station) ensureOwnWork(ctx context.Context, p c.Principal) {
	if s.communicationOnly() || s.workEpoch(p) == "" {
		return
	}
	g := &s.workGate
	g.mu.Lock()
	defer g.mu.Unlock()
	if s.ownWorkPaused() || s.card.version() == 0 {
		return
	}
	r := s.localResources()
	if r.Slots > 0 && supportsProjects(r.Tools) && !g.sandbox && !g.checking && time.Now().After(g.retry) {
		g.checking = true
		go func() {
			probe, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			err := s.checkProject(probe)
			g.mu.Lock()
			defer g.mu.Unlock()
			g.checking = false
			g.sandbox = err == nil
			g.retry = time.Now().Add(time.Minute)
			if err == nil && !s.ownWorkPaused() {
				s.host.EnsureOwnWork(probe, p, true)
			}
		}()
	}
	s.host.EnsureOwnWork(ctx, p, g.sandbox && supportsProjects(r.Tools))
}
