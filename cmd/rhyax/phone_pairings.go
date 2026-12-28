package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/doc66666/Rhyaxon/internal/checkpoint"
)

// Phone secrets stay on the handset. Persist only their digests, scoped to
// this workstation identity. A limited session is never upgraded on restore.
type phoneBook struct {
	Node, Pin string
	Devices   map[string]mobileGrant
}

func phoneDigest(token string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(token))) }
func (m *mobileHub) restorePhones() error {
	s := m.station.Load()
	if m.phoneFile == "" || s == nil || s.fingerprint == "" {
		return nil
	}
	raw, err := os.ReadFile(m.phoneFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var b phoneBook
	if err = json.Unmarshal(raw, &b); err != nil {
		return err
	}
	if b.Node != s.host.Node || b.Pin != s.fingerprint {
		return nil
	}
	for key, g := range b.Devices {
		if len(key) != 64 || !g.Own || g.ID == "" || g.Until != 0 {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		m.sessions[key] = &mobileSession{g, ctx, cancel}
	}
	return nil
}
func (m *mobileHub) savePhonesLocked(except string) error {
	if m.phoneFile == "" {
		return nil
	}
	s := m.station.Load()
	if s == nil || s.fingerprint == "" {
		return errors.New("请先完成设备登记")
	}
	b := phoneBook{s.host.Node, s.fingerprint, map[string]mobileGrant{}}
	for k, g := range m.sessions {
		if k != except && g.Own {
			b.Devices[k] = g.mobileGrant
		}
	}
	f, err := os.CreateTemp(filepath.Dir(m.phoneFile), ".phones-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(b)
	if err == nil {
		err = f.Sync()
	}
	if ce := f.Close(); err == nil {
		err = ce
	}
	if err != nil {
		return err
	}
	return checkpoint.Replace(f.Name(), m.phoneFile)
}
