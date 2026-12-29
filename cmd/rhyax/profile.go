package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/sandbox"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// The user ID is the signed mesh subject. Human labels are editable hints,
// never keys for membership, permission checks or routing.
func validManagedNode(node, owner string) bool {
	user, id, ok := strings.Cut(node, "/")
	if !ok || user != owner || len(id) != 34 || !strings.HasPrefix(id, "d-") {
		return false
	}
	_, err := hex.DecodeString(id[2:])
	return err == nil && id == strings.ToLower(id)
}

func managedOwner(id string) bool {
	if len(id) != 34 || !strings.HasPrefix(id, "u-") {
		return false
	}
	_, err := hex.DecodeString(id[2:])
	return err == nil && strings.ToLower(id) == id
}

type nodeCard struct {
	mu       sync.RWMutex
	path     string
	approved profileDraft
	scan     string
	checked  int64
	found    []string
}

type profileDraft struct {
	Version     uint64   `json:"version"`
	Name        string   `json:"name"`
	Role        string   `json:"role"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	Tools       []string `json:"tools"`
}

type profileReview struct {
	Draft     profileDraft `json:"draft"`
	Scan      string       `json:"scan"`
	Checked   int64        `json:"checked"`
	Found     []string     `json:"found"`
	Resources c.Resources  `json:"resources"`
}

func validCardText(name, role, description string) bool {
	for _, v := range []string{name, role, description} {
		if !utf8.ValidString(v) || strings.ContainsFunc(v, unicode.IsControl) || workspace.Redact(v) != v {
			return false
		}
	}
	return utf8.RuneCountInString(name) <= 48 && utf8.RuneCountInString(role) <= 48 && utf8.RuneCountInString(description) <= 240
}

func (d *profileDraft) normalize() error {
	d.Name, d.Role, d.Description = strings.TrimSpace(d.Name), strings.TrimSpace(d.Role), strings.TrimSpace(d.Description)
	if d.Name == "" || !validCardText(d.Name, d.Role, d.Description) {
		return c.ErrInvalid
	}
	var err error
	if d.Tags, err = bridge.Labels(d.Tags); err != nil {
		return err
	}
	d.Tools, err = bridge.Labels(d.Tools)
	return err
}

func (s *station) openCard(dir string) error {
	card := &s.card
	card.path = filepath.Join(dir, "profile.json")
	b, err := os.ReadFile(card.path)
	if err == nil {
		var saved struct {
			Node, Pin string
			Draft     profileDraft
		}
		if decodeLocal(b, &saved) != nil || saved.Node != s.host.Node || saved.Pin != s.fingerprint || saved.Draft.Version == 0 || saved.Draft.normalize() != nil {
			return c.ErrConflict
		}
		card.approved = saved.Draft
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	card.found = slices.Clone(s.tools)
	card.scan, card.checked = rand.Text(), time.Now().UnixMilli()
	return nil
}
func (s *station) rescan() {
	tools := discoverTools()
	card := &s.card
	card.mu.Lock()
	defer card.mu.Unlock()
	card.found, card.scan, card.checked = tools, rand.Text(), time.Now().UnixMilli()
}
func (card *nodeCard) version() uint64 {
	card.mu.RLock()
	defer card.mu.RUnlock()
	return card.approved.Version
}
func (card *nodeCard) inventory() []string {
	card.mu.RLock()
	defer card.mu.RUnlock()
	return slices.Clone(card.found)
}
func (card *nodeCard) apply(r *c.Resources) {
	card.mu.RLock()
	defer card.mu.RUnlock()
	d := card.approved
	if d.Version == 0 {
		return
	}
	r.DisplayName, r.Role, r.Description, r.ProfileVersion = d.Name, d.Role, d.Description, d.Version
	r.Tags = slices.Clone(d.Tags)
	r.Tools = intersection(d.Tools, card.found)
}
func intersection(selected, found []string) []string {
	out := []string{}
	for _, v := range selected {
		if slices.Contains(found, v) {
			out = append(out, v)
		}
	}
	return out
}

func defaultToolTags(tools []string) []string {
	return intersection([]string{"node", "go", "python", "java", "cargo", "ffmpeg", "docker"}, tools)
}

// The first desktop package shipped Git and Node. Upgrade only its untouched
// machine-generated cards and only for SDKs actually supplied by this install.
func (r *profileReview) addBundledTools(hostname, appDir string) bool {
	d := &r.Draft
	if d.Version != 1 || hostname == "" || d.Name != hostname || d.Role != "" || d.Description != "" ||
		!slices.Contains(d.Tools, "git") || !slices.Contains(d.Tools, "node") || !slices.Equal(d.Tags, defaultToolTags(d.Tools)) {
		return false
	}
	updated := false
	for _, name := range []string{"go", "python"} {
		if slices.Contains(d.Tools, name) || !slices.Contains(r.Found, name) {
			continue
		}
		path, err := sandbox.FindTool(name)
		expected := filepath.Join(appDir, "Tools", name, name+".exe")
		if name == "go" {
			expected = filepath.Join(appDir, "Tools", "go", "bin", "go.exe")
		}
		if err == nil && strings.EqualFold(path, expected) {
			d.Tools = append(d.Tools, name)
			updated = true
		}
	}
	if updated {
		d.Tools = intersection(d.Tools, r.Found)
		d.Tags = defaultToolTags(d.Tools)
	}
	return updated
}

func (s *station) reviewCard() profileReview {
	r := s.localResources()
	card := &s.card
	card.mu.RLock()
	defer card.mu.RUnlock()
	d := card.approved
	d.Tags, d.Tools = slices.Clone(d.Tags), slices.Clone(d.Tools)
	if d.Version == 0 {
		_, d.Name, _ = strings.Cut(s.host.Node, "/")
		if managedOwner(s.host.Owner) {
			d.Name = "我的设备"
		}
		d.Tools = slices.Clone(card.found)
		d.Tags = defaultToolTags(d.Tools)
	}
	return profileReview{d, card.scan, card.checked, slices.Clone(card.found), r}
}
func (s *station) saveCard(d profileDraft, scan string) error {
	if err := d.normalize(); err != nil {
		return err
	}
	card := &s.card
	card.mu.Lock()
	defer card.mu.Unlock()
	if scan != card.scan || d.Version != card.approved.Version {
		return c.ErrConflict
	}
	if len(intersection(d.Tools, card.found)) != len(d.Tools) {
		return c.ErrInvalid
	}
	d.Version++
	f, err := os.CreateTemp(filepath.Dir(card.path), ".profile-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(struct {
		Node, Pin string
		Draft     profileDraft
	}{s.host.Node, s.fingerprint, d})
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), card.path); err != nil {
		return err
	}
	card.approved = d
	return nil
}
func (s *station) profileAction(a request) (any, error) {
	if s.link == nil || s.card.path == "" {
		return nil, c.ErrDisabled
	}
	switch a.Op {
	case "profile.review":
	case "profile.scan":
		s.rescan()
	case "profile.save":
		var q struct {
			Draft profileDraft
			Scan  string
		}
		if err := decodeLocal(a.Payload, &q); err != nil {
			return nil, err
		}
		if err := s.saveCard(q.Draft, q.Scan); err != nil {
			return nil, err
		}
	default:
		return nil, c.ErrUnsupported
	}
	return s.reviewCard(), nil
}
