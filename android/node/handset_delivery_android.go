//go:build android && mesh

package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// This is an import destination, never a worker. The shared desk synchronizer
// performs the download and StepRun.Import hashes the original wire bytes.
func phoneReceiptRoot(s *station) string {
	return filepath.Join(filepath.Dir(s.lighthouseFile), "received", mobileRef(s.host.Node))
}

// Serialize receipt-index commits. The active handset engine stays stopped.
var phoneReceipts sync.Mutex

// The accepted project tree is published under the empty delivery key.
// It is not a worker step and therefore has no p.State entry.
func phoneCurrentDelivery(p planProgress, id string, v bridge.Delivery) bool {
	if p.Phase != "completed" || p.Applied[id] != p.Required[id] || v.Digest == "" || p.Deliveries[id].Digest != v.Digest || len(v.Files) == 0 {
		return false
	}
	if id == "" {
		return p.Project && v.Kind == "project"
	}
	for _, st := range p.Steps {
		if st.ID == id {
			return p.State[id] == "completed" && st.Delivery == v.Kind
		}
	}
	return false
}

func handsetImport(s *station, p planProgress, id string, v bridge.Delivery, data []byte) (string, []string, error) {
	if !receivesFiles(p, s.host.Node) || !phoneCurrentDelivery(p, id, v) {
		return "", nil, errors.New("交付版本已变化")
	}
	phoneReceipts.Lock()
	defer phoneReceipts.Unlock()
	store, err := rhyax.OpenHandsetReceipts(phoneReceiptRoot(s))
	if err != nil {
		return "", nil, err
	}
	defer store.Close()
	v.Folder, v.Files, err = store.ImportStepCopy(p.ID, data, v.Digest)
	if err == nil {
		err = handsetCheckOutput(s, p, id, v)
	}
	return v.Folder, v.Files, err
}
func handsetRelay(s *station, v bridge.Delivery) ([]byte, error) {
	if phoneManifest(s, v) == nil {
		return nil, errors.New("文件未核验")
	}
	store, err := rhyax.OpenHandsetReceipts(phoneReceiptRoot(s))
	if err != nil {
		return nil, err
	}
	defer store.Close()
	return store.ReadStepFiles(v.Folder, v.Files, v.Digest)
}
func handsetCheckOutput(s *station, p planProgress, id string, v bridge.Delivery) error {
	if !slices.Equal(p.Deliveries[id].Files, v.Files) || !phoneFolder(s, v.Folder) {
		return errors.New("交付文件清单不符")
	}
	// Bind local reads to the imported bytes. Keep the manifest outside the
	// delivery so a file inside the package cannot replace it.
	root, err := os.OpenRoot(v.Folder)
	if err != nil {
		return err
	}
	defer root.Close()
	hashes := map[string]string{}
	for _, name := range v.Files {
		b, err := root.ReadFile(name)
		if err != nil {
			return err
		}
		hashes[name] = fmt.Sprintf("%x", sha256.Sum256(b))
	}
	b, _ := json.Marshal(hashes)
	return os.WriteFile(v.Folder+"."+v.Digest+".json", b, 0600)
}
func phoneFolder(s *station, path string) bool {
	return filepath.Dir(path) == phoneReceiptRoot(s) && (strings.HasPrefix(filepath.Base(path), "receipt-") || strings.HasPrefix(filepath.Base(path), "axon-"))
}
func phoneManifest(s *station, d bridge.Delivery) map[string]string {
	if !phoneFolder(s, d.Folder) || len(d.Digest) != 64 || strings.ContainsAny(d.Digest, "/\\") {
		return nil
	}
	b, err := os.ReadFile(d.Folder + "." + d.Digest + ".json")
	var m map[string]string
	if err != nil || json.Unmarshal(b, &m) != nil || len(m) != len(d.Files) {
		return nil
	}
	for _, name := range d.Files {
		if len(m[name]) != 64 || !fs.ValidPath(name) {
			return nil
		}
	}
	return m
}

// Availability is a local projection. Neither paths nor a lost phone copy
// are written into the signed plan, its transfer cursor or the source flag.
type phoneFiles struct {
	Files      []string `json:"files,omitempty"`
	Digest     string   `json:"digest,omitempty"`
	Saved      bool     `json:"saved,omitempty"`
	SourceGone bool     `json:"sourceGone,omitempty"`
	Missing    []string `json:"missing,omitempty"`
	Unreadable bool     `json:"unreadable,omitempty"`
}

func phoneAvailability(s *station, p planProgress, id string, d bridge.Delivery) phoneFiles {
	state := phoneFiles{Files: d.Files, Digest: d.Digest, SourceGone: p.missingSource(id)}
	if !receivesFiles(p, s.host.Node) || d.Folder == "" || len(d.Files) == 0 {
		return state
	}
	if !phoneFolder(s, d.Folder) {
		state.Unreadable = true
		return state
	}
	if info, err := os.Stat(phoneReceiptRoot(s)); err != nil || !info.IsDir() {
		state.Unreadable = true
		return state
	}
	// A lost file must not disable the other files from the same delivery.
	for _, name := range d.Files {
		if !fs.ValidPath(name) {
			state.Unreadable = true
			return state
		}
		if _, err := os.Stat(filepath.Join(d.Folder, name)); errors.Is(err, fs.ErrNotExist) {
			state.Missing = append(state.Missing, name)
		} else if err != nil {
			state.Unreadable = true
			return state
		}
	}
	if phoneManifest(s, d) == nil {
		state.Unreadable = true
		return state
	}
	state.Saved = len(state.Missing) == 0
	return state
}

type phoneProof struct {
	Kind   string   `json:"kind"`
	Checks []string `json:"checks,omitempty"`
	phoneFiles
	Partial string `json:"partial,omitempty"`
}

func phonePlanDetail(s *station, p planProgress) any {
	row := handsetTask(p)
	row.Answer = p.Answer
	state := planState(s, p)
	proofs := map[string]phoneProof{}
	for _, st := range p.Steps {
		id := st.ID
		d := p.Deliveries[id]
		item := phoneProof{Kind: st.Delivery, Partial: p.Partial[id]}
		if p.Applied[id] == p.Required[id] && p.State[id] == "completed" && d.Kind == st.Delivery {
			item.Checks = d.Checks
			item.phoneFiles = state.Outputs[mobileRef("step", id)]
			item.Digest, item.Files = d.Digest, d.Files
		}
		proofs[mobileRef("step", id)] = item
	}
	if tree := p.Deliveries[""]; phoneCurrentDelivery(p, "", tree) {
		proofs[mobileRef("step", "")] = phoneProof{Kind: tree.Kind, Checks: tree.Checks, phoneFiles: state.Outputs[mobileRef("step", "")]}
	}
	if p.Detail != "" {
		row.Answer = ""
	}
	return map[string]any{"task": row, "state": state, "events": p.Events, "proofs": proofs, "checks": p.Checks}
}
func phoneOutput(s *station, p planProgress, step, name, digest, key string) (any, error) {
	invalid := errors.New("本地文件尚未同步、已变更或不属于本次交付")
	if !receivesFiles(p, s.host.Node) || p.Detail != "" || p.Phase != "completed" || !fs.ValidPath(name) {
		return nil, invalid
	}
	for id, d := range p.Deliveries {
		if mobileRef("step", id) != step || d.Digest != digest || !phoneCurrentDelivery(p, id, d) || !slices.Contains(d.Files, name) {
			continue
		}
		want := phoneManifest(s, d)[name]
		if want == "" {
			return nil, invalid
		}
		root, err := os.OpenRoot(d.Folder)
		if err != nil {
			return nil, invalid
		}
		defer root.Close()
		b, err := root.ReadFile(name)
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != want {
			return nil, invalid
		}
		return phoneFileView(b, want, key)
	}
	return nil, invalid
}

func phoneFileView(b []byte, want, key string) (any, error) {
	invalid := errors.New("无法导出文件，请重新选择保存位置")
	if key == "" {
		view := map[string]any{"bytes": len(b), "sha256": want}
		if utf8.Valid(b) && !slices.Contains(b, byte(0)) {
			cut := min(len(b), 128<<10)
			for cut < len(b) && !utf8.RuneStart(b[cut]) {
				cut--
			}
			view["text"] = string(b[:cut])
			view["truncated"] = cut < len(b)
		}
		return view, nil
	}
	if !mobileMessageKey.MatchString(key) {
		return nil, invalid
	}
	f, err := os.OpenFile(filepath.Join(os.TempDir(), "received-"+key), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, invalid
	}
	_, err = f.Write(b)
	if e := f.Close(); err != nil || e != nil {
		return nil, invalid
	}
	return true, nil
}

// A compact update omits delivery rows. After validating the expanded
// payload, re-associate only exact copies from this identity and task.
// Keep a missing local copy distinct from a file never received.
func handsetRestore(s *station, p planProgress) planProgress {
	if p.Phase != "completed" || len(p.Deliveries) == 0 || !receivesFiles(p, s.host.Node) {
		return p
	}
	phoneReceipts.Lock()
	defer phoneReceipts.Unlock()
	store, err := rhyax.OpenHandsetReceipts(phoneReceiptRoot(s))
	if err != nil {
		return p
	}
	defer store.Close()
	dirs := store.HandsetReceiptDirs(p.ID)
	for id, d := range p.Deliveries {
		if !phoneCurrentDelivery(p, id, d) || d.Folder != "" {
			continue
		}
		for _, dir := range dirs {
			d.Folder = dir
			if phoneManifest(s, d) == nil {
				continue
			}
			if _, err := store.ReadStepFiles(dir, d.Files, d.Digest); err == nil {
				p.Deliveries[id] = d
				break
			}
			if localDeliveryMissing(dir, d.Files) {
				// A confirmed, locally removed original stays absent. Each open and
				// relay still verifies bytes independently.
				p.Deliveries[id] = d
			}
		}
	}
	return p
}
