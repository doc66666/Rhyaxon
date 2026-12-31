package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Only committed files from this exact child revision can become cross-user
// output. No path or share supplied in a model response is dereferenced.
func (s *station) stageOutputs(id string, p *planProgress) ([]string, error) {
	if p.Parent != id || p.Phase != "completed" {
		return nil, c.ErrConflict
	}
	var out []string
	for step, d := range p.Deliveries {
		if d.Digest == "" || p.Required[step] != p.Applied[step] {
			continue
		}
		raw, err := s.engine.ReadStepFiles(d.Folder, d.Files, d.Digest)
		if err != nil {
			return nil, err
		}
		if err = s.cacheOutput(id, d.Digest, raw); err != nil {
			return nil, err
		}
		p.Answer = strings.ReplaceAll(p.Answer, d.Folder+string(filepath.Separator), "")
		p.Answer = strings.ReplaceAll(p.Answer, d.Folder, "交付文件")
		out = append(out, d.Digest)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func validOutputKey(h string) bool {
	b, e := hex.DecodeString(h)
	return e == nil && len(b) == sha256.Size && h == strings.ToLower(h)
}
func checkOutput(raw []byte, h string) (rhyax.StepFiles, error) {
	var f rhyax.StepFiles
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != h || json.Unmarshal(raw, &f) != nil || len(f) == 0 {
		return nil, c.ErrInvalid
	}
	for name := range f {
		if !fs.ValidPath(name) || name == "." || !filepath.IsLocal(name) || strings.ContainsAny(name, "\\:\x00\r\n") {
			return nil, c.ErrInvalid
		}
	}
	return f, nil
}
func (s *station) cacheOutput(id, h string, raw []byte) error {
	if !validCoopID.MatchString(id) || !validOutputKey(h) || s.coop.dir == "" {
		return c.ErrInvalid
	}
	if _, err := checkOutput(raw, h); err != nil {
		return err
	}
	dir := filepath.Join(s.coop.dir, "outputs", id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".partial-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(raw)
	if err == nil {
		err = tmp.Sync()
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, h))
}
func (s *station) output(id, h string) ([]byte, error) {
	if !validCoopID.MatchString(id) || !validOutputKey(h) || s.coop.dir == "" {
		return nil, c.ErrInvalid
	}
	raw, err := os.ReadFile(filepath.Join(s.coop.dir, "outputs", id, h))
	if err != nil {
		return nil, err
	}
	if _, err = checkOutput(raw, h); err != nil {
		return nil, err
	}
	return raw, nil
}
func (s *station) offerOutputs(ctx context.Context, peer, pin string, m coopWire) (any, error) {
	b := &s.coop
	b.Lock()
	j := b.state.Jobs[m.ID]
	if j == nil || j.terminal() || j.Spec.Project || j.Index < 0 || j.Spec.Origin != peer || j.OriginPin != pin ||
		j.Reports[j.Index].State != "done" || j.Reports[j.Index].Version != len(j.Notes) || !slices.Contains(j.Reports[j.Index].Outputs, m.Known) {
		b.Unlock()
		return nil, c.ErrDenied
	}
	b.Unlock()
	raw, err := s.output(m.ID, m.Known)
	if err != nil {
		return nil, c.ErrInvalid
	}
	sh, err := s.host.ShareBranch(ctx, peer, raw)
	if err != nil {
		return nil, err
	}
	return s.grantBundle(j, peer, pin, sh)
}
func (s *station) pullOutputs(ctx context.Context, j *coopJob, index int, r coopReport) error {
	id, peer, pin := j.Spec.ID, j.Spec.Parties[index].Peer, j.Pins[index]
	for _, h := range r.Outputs {
		if !validOutputKey(h) {
			return c.ErrInvalid
		}
		// A digest learned from another branch is not proof of authorship.
		if slices.Contains(j.Reports[index].Outputs, h) {
			if _, err := s.output(id, h); err == nil {
				continue
			}
		}
		var sh bridge.Share
		if err := s.coopCall(ctx, peer, pin, "bundle", coopWire{ID: id, Action: "outputs", Known: h}, &sh); err != nil {
			return err
		}
		if !sh.Branch || sh.Kind != "file" || sh.Peer != s.host.Node || sh.Artifact == nil || sh.Artifact.SHA256 != h || s.coopEpoch(peer) != pin {
			return c.ErrDenied
		}
		raw, err := s.receiveBundle(ctx, peer, &sh)
		if err != nil {
			return err
		}
		if s.coopEpoch(peer) != pin {
			return c.ErrDenied
		}
		if err = s.cacheOutput(id, h, raw); err != nil {
			return err
		}
		_ = s.coopCall(ctx, peer, pin, "received", coopWire{ID: id, Action: sh.ID}, nil)
	}
	return nil
}

// Publish a multi-directory tree intact, and keep standalone filenames
// unchanged. Keep distinct versions if two parties supplied the same name.
func (s *station) publishOutputs(j *coopJob) error {
	var staged []coopFile
	seen := map[string]string{}
	var root *os.Root
	defer func() {
		if root != nil {
			root.Close()
		}
	}()
	write := func(name string, body []byte) error {
		sum := fmt.Sprintf("%x", sha256.Sum256(body))
		original := name
		for n := 2; seen[strings.ToLower(name)] != ""; n++ {
			if seen[strings.ToLower(name)] == sum {
				return nil
			}
			ext := filepath.Ext(original)
			name = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(original, ext), n, ext)
		}
		if root == nil {
			dir := filepath.Join(s.coop.dir, "deliveries", j.Spec.ID)
			if e := os.MkdirAll(dir, 0700); e != nil {
				return e
			}
			var e error
			root, e = os.OpenRoot(dir)
			if e != nil {
				return e
			}
		}
		f, e := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e == nil {
			_, e = f.Write(body)
			if x := f.Close(); e == nil {
				e = x
			}
			if e != nil {
				root.Remove(name)
				return e
			}
		} else if !os.IsExist(e) {
			return e
		}
		b, e := root.ReadFile(name)
		if e != nil || !bytes.Equal(b, body) {
			return c.ErrConflict
		}
		seen[strings.ToLower(name)] = sum
		staged = append(staged, coopFile{name, sum, len(body)})
		return nil
	}
	for i, r := range j.Reports {
		if j.Spec.Origin != s.host.Node && i != j.Index {
			continue
		}
		for _, h := range r.Outputs {
			raw, err := s.output(j.Spec.ID, h)
			if err != nil {
				return err
			}
			files, err := checkOutput(raw, h)
			if err != nil {
				return err
			}
			names := files.Names()
			if slices.ContainsFunc(names, func(n string) bool { return strings.Contains(n, "/") }) {
				var buf bytes.Buffer
				z := zip.NewWriter(&buf)
				for _, n := range names {
					w, e := z.Create(n)
					if e != nil {
						return e
					}
					if _, e = w.Write(files[n]); e != nil {
						return e
					}
				}
				if e := z.Close(); e != nil {
					return e
				}
				if e := write("交付文件.zip", buf.Bytes()); e != nil {
					return e
				}
			} else {
				for _, n := range names {
					if e := write(n, files[n]); e != nil {
						return e
					}
				}
			}
		}
	}
	if len(staged) > 0 {
		j.Files = staged
	}
	return nil
}
