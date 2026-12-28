package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	mc "github.com/doc66666/Rhyaxon/internal/extensions/mcp"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// The owner-managed registry lives beside the node state, independent of the
// launch manifest (which may also control hardware). Only this local API can
// change it. Neither a peer RPC nor a model tool accepts installation requests.
type extensionBook struct {
	root context.Context
	dir  string
	// writes, including legacy skill reload, are serialized by station.reloadMu.
	// Readers take skillMu only to copy published snapshots, never over I/O.
	state  extensionState
	hubs   map[string]*mc.Hub
	scanMu sync.Mutex
	scans  map[string]*discovery
}
type extensionState struct {
	Serial uint64
	Items  map[string]installed
}
type installed struct {
	Spec   extensionSpec
	Folder string
}
type extensionSpec struct {
	Kind             string       `json:"kind"`
	ID               string       `json:"id"`
	Version          uint64       `json:"version"`
	Disabled         bool         `json:"disabled,omitempty"`
	Body             string       `json:"body,omitempty"`
	Delegated        bool         `json:"delegated,omitempty"`
	ShareDescription bool         `json:"shareDescription,omitempty"`
	Mode             string       `json:"mode,omitempty"`
	Address          string       `json:"address,omitempty"`
	Dir              string       `json:"dir,omitempty"`
	Args             []string     `json:"args,omitempty"`
	Tools            []chosenTool `json:"tools,omitempty"`
}
type chosenTool struct {
	Name        string `json:"name"`
	Alias       string `json:"alias"`
	Description string `json:"description"`
	Capability  string `json:"capability"`
	Delegated   bool   `json:"delegated"`
	Definition  string `json:"definition"`
}
type discovery struct {
	item  installed
	tools []mc.Preview
	timer *time.Timer
}
type extensionRequest struct {
	Op    string
	Token string
	Spec  extensionSpec
}

var errStale = errors.New("配置已变化，请刷新后重试")
var errSourceConfig = errors.New("请核对服务标识、来源和参数，配置中不能包含密钥")
var errSelection = errors.New("工具清单或定义有变化，请重新发现并选择工具")
var errRules = errors.New("请检查技能标识和内容。正文应为 1 至 16384 字节的 UTF-8 文本，不能包含密钥")
var errWrite = errors.New("扩展配置未保存，请检查本机数据目录")
var errService = errors.New("未能取得可用工具，请检查程序、参数或服务地址")
var serviceID = regexp.MustCompile("^[a-z][a-z0-9_-]{0,26}$")
var capabilityID = regexp.MustCompile("^[a-z][a-z0-9_.-]{0,63}$")
var digestID = regexp.MustCompile("^[a-f0-9]{64}$")

func (v extensionSpec) key() string      { return v.Kind + "/" + v.ID }
func (v extensionSpec) revision() string { return fmt.Sprintf("v%d", v.Version) }
func (v extensionSpec) skill() localSkill {
	return localSkill{body: v.Body, revision: v.revision(), delegated: v.Delegated, shareDescription: v.ShareDescription, managed: true}
}
func (v extensionSpec) valid() error {
	if v.Kind == "skill" {
		if !extensionName.MatchString(v.ID) || v.ID == "lab07-review" || v.Body == "" || len(v.Body) > 16384 || !utf8.ValidString(v.Body) || strings.ContainsRune(v.Body, 0) || workspace.Redact(v.Body) != v.Body || v.ShareDescription && !v.Delegated || v.Mode != "" || v.Address != "" || len(v.Args)+len(v.Tools) != 0 || v.Dir != "" {
			return errRules
		}
		return nil
	}
	if v.Kind != "mcp" || !serviceID.MatchString(v.ID) || strings.Contains(v.ID, "__") || v.Delegated || v.ShareDescription || v.Body != "" || v.Address == "" || len(v.Args) > 64 {
		return errSourceConfig
	}
	for _, a := range append([]string{v.Address, v.Dir}, v.Args...) {
		if len(a) > 4096 || strings.ContainsAny(a, "\r\n\x00") || workspace.Redact(a) != a {
			return errSourceConfig
		}
	}
	switch v.Mode {
	case "http":
		if v.Dir != "" || len(v.Args) != 0 {
			return errSourceConfig
		}
	case "stdio":
		if !filepath.IsAbs(v.Address) || !filepath.IsAbs(v.Dir) {
			return errSourceConfig
		}
	case "npm":
		if !mc.ValidPackage(v.Address) || v.Dir != "" {
			return errPackage
		}
	default:
		return errSourceConfig
	}
	return nil
}
func (s *station) skillList() any {
	s.skillMu.RLock()
	skills := maps.Clone(s.skills)
	reloadable := s.skillManifest != ""
	var entries []map[string]any
	for _, item := range s.addons.state.Items {
		v := item.Spec
		if v.Kind == "skill" {
			entries = append(entries, map[string]any{"id": v.ID, "version": v.Version, "revision": v.revision(), "disabled": v.Disabled, "delegated": v.Delegated, "description": skillDescription(v.Body)})
		}
	}
	s.skillMu.RUnlock()
	for _, sk := range skills.catalog(nil, "") {
		entries = append(entries, map[string]any{"id": sk.ID, "revision": sk.Revision, "description": sk.Description, "delegated": skills[sk.ID].delegated})
	}
	slices.SortFunc(entries, func(a, b map[string]any) int { return strings.Compare(a["id"].(string), b["id"].(string)) })
	entries = append(entries, map[string]any{"id": "lab07-review", "builtin": true, "description": "根据实验讲义和采样结果核对记录。"})
	return map[string]any{"items": entries, "reloadable": reloadable}
}

func (s *station) allMCP() *mc.Hub {
	s.skillMu.RLock()
	defer s.skillMu.RUnlock()
	return mc.Group(append([]*mc.Hub{s.mcp}, slices.Collect(maps.Values(s.addons.hubs))...)...)
}

type serviceStatus struct {
	mc.Status
	Version   uint64   `json:"version,omitempty"`
	Mode      string   `json:"mode,omitempty"`
	Delegated []string `json:"delegated,omitempty"`
}

func (s *station) services() []serviceStatus {
	var list []serviceStatus
	for _, v := range s.mcp.Status() {
		list = append(list, serviceStatus{Status: v})
	}
	s.skillMu.RLock()
	defer s.skillMu.RUnlock()
	for _, item := range s.addons.state.Items {
		v := item.Spec
		if v.Kind != "mcp" {
			continue
		}
		row := serviceStatus{Status: mc.Status{ID: v.ID, Paused: v.Disabled}, Version: v.Version, Mode: v.Mode}
		if statuses := s.addons.hubs[v.ID].Status(); len(statuses) > 0 {
			row.Status = statuses[0]
		}
		for _, t := range v.Tools {
			if t.Delegated {
				row.Delegated = append(row.Delegated, "mcp."+v.ID+"."+t.Alias)
			}
		}
		list = append(list, row)
	}
	slices.SortFunc(list, func(a, b serviceStatus) int { return strings.Compare(a.ID, b.ID) })
	return list
}

func (b *extensionBook) connect(ctx context.Context, item installed, restoring bool) (*mc.Hub, error) {
	v := item.Spec
	if v.Kind != "mcp" || v.Disabled {
		return nil, nil
	}
	cfg, err := b.config(item)
	if err != nil {
		return nil, err
	}
	if len(v.Tools) == 0 || len(v.Tools) > 48 {
		return nil, errSelection
	}
	cfg.Expected = map[string]string{}
	for _, p := range v.Tools {
		if !digestID.MatchString(p.Definition) || p.Capability != "" && !capabilityID.MatchString(p.Capability) {
			return nil, errSelection
		}
		cfg.Expected[p.Name] = p.Definition
		cfg.Tools = append(cfg.Tools, mc.Permission{Name: p.Name, Alias: p.Alias, Capability: p.Capability, Description: p.Description, Delegated: p.Delegated})
	}
	if restoring {
		return mc.Restore(b.root, cfg)
	}
	hub, err := mc.Open(b.root, []mc.Config{cfg})
	if ctx.Err() != nil || err != nil || len(hub.Status()[0].Available) != len(v.Tools) {
		hub.Close()
		return nil, errSelection
	}
	return hub, nil
}
func (s *station) openExtensions(ctx context.Context, dir string) error {
	s.skillMu.Lock()
	defer s.skillMu.Unlock()
	b := &s.addons
	b.root = ctx
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	b.dir = abs
	b.hubs = map[string]*mc.Hub{}
	b.scans = map[string]*discovery{}
	b.state.Items = map[string]installed{}
	f, err := os.Open(filepath.Join(abs, "registry.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return errWrite
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 8<<20))
	var state extensionState
	if err != nil || decodeLocal(data, &state) != nil || state.Items == nil {
		return errWrite
	}
	legacy := s.mcp.Status()
	for key, item := range state.Items {
		v := item.Spec
		if v.key() != key || v.Version == 0 || v.Version > state.Serial || v.valid() != nil || v.Kind == "skill" && s.skills[v.ID].body != "" || v.Kind == "mcp" && slices.ContainsFunc(legacy, func(st mc.Status) bool { return st.ID == v.ID }) {
			return errStale
		}
	}
	b.state = state
	for _, item := range state.Items {
		v := item.Spec
		if v.Kind == "mcp" && !v.Disabled {
			hub, err := b.connect(ctx, item, true)
			if err == nil {
				b.hubs[v.ID] = hub
			}
		}
	}
	return nil
}

func (s *station) closeExtensions() {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	for _, hub := range s.addons.hubs {
		hub.Close()
	}
	s.addons.scanMu.Lock()
	defer s.addons.scanMu.Unlock()
	for token := range s.addons.scans {
		s.addons.discard(token)
	}
}

func (b *extensionBook) write(state extensionState) error {
	if os.MkdirAll(b.dir, 0700) != nil {
		return errWrite
	}
	f, err := os.CreateTemp(b.dir, ".registry-*")
	if err != nil {
		return errWrite
	}
	defer os.Remove(f.Name())
	data, err := json.Marshal(state)
	if err == nil && len(data) >= 8<<20 {
		err = errWrite
	}
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil || os.Rename(f.Name(), filepath.Join(b.dir, "registry.json")) != nil {
		return errWrite
	}
	return nil
}

// Discovery is short lived. An install consumes the exact source and definitions
// that were inspected. Clients cannot use a stale ticket to substitute a command.
func (b *extensionBook) discard(token string) {
	if d := b.scans[token]; d != nil {
		d.timer.Stop()
		delete(b.scans, token)
		b.clean(d.item.Folder)
	}
}
func (b *extensionBook) scan(ctx context.Context, v extensionSpec) (any, error) {
	if v.Kind != "mcp" || len(v.Tools) != 0 {
		return nil, errSourceConfig
	}
	if err := v.valid(); err != nil {
		return nil, err
	}
	item := installed{Spec: v}
	if v.Mode == "npm" {
		folder, err := b.installPackage(ctx, v.Address)
		if err != nil {
			return nil, err
		}
		item.Folder = folder
	}
	cfg, err := b.config(item)
	if err != nil {
		b.clean(item.Folder)
		return nil, err
	}
	tools, err := mc.Inspect(ctx, cfg)
	if err != nil || ctx.Err() != nil {
		b.clean(item.Folder)
		return nil, errService
	}
	token := rand.Text()
	b.scanMu.Lock()
	defer b.scanMu.Unlock()
	if b.root.Err() != nil || len(b.scans) >= 8 {
		b.clean(item.Folder)
		return nil, errors.New("请关闭其他安装窗口后再试")
	}
	timer := time.AfterFunc(15*time.Minute, func() { b.scanMu.Lock(); defer b.scanMu.Unlock(); b.discard(token) })
	b.scans[token] = &discovery{item, tools, timer}
	return map[string]any{"token": token, "tools": tools}, nil
}
func (b *extensionBook) prepared(q extensionRequest) (installed, error) {
	b.scanMu.Lock()
	defer b.scanMu.Unlock()
	d := b.scans[q.Token]
	v := q.Spec
	if d == nil || d.item.Spec.ID != v.ID || d.item.Spec.Version != v.Version || len(v.Tools) == 0 {
		return installed{}, errSelection
	}
	next := d.item
	for _, t := range v.Tools {
		if !slices.ContainsFunc(d.tools, func(p mc.Preview) bool { return t.Name == p.Name && t.Definition == p.Definition }) {
			return installed{}, errSelection
		}
		next.Spec.Tools = append(next.Spec.Tools, t)
	}
	d.timer.Stop()
	delete(b.scans, q.Token)
	return next, nil
}

func (s *station) changeExtension(ctx context.Context, q extensionRequest) (any, error) {
	b := &s.addons
	if b.dir == "" || b.root.Err() != nil {
		return nil, errWrite
	}
	v := q.Spec
	if q.Op == "discard" {
		b.scanMu.Lock()
		defer b.scanMu.Unlock()
		b.discard(q.Token)
		return true, nil
	}
	if q.Op == "scan" {
		return b.scan(ctx, v)
	}
	if v.Kind != "mcp" && v.Kind != "skill" {
		return nil, errSourceConfig
	}
	key := v.key()
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	current, exists := b.state.Items[key]
	if current.Spec.Version != v.Version {
		return nil, errStale
	}
	if q.Op == "edit" && exists {
		return current.Spec, nil
	}
	if !exists && q.Op != "save" {
		return nil, errStale
	}
	next := current
	switch q.Op {
	case "remove":
	case "toggle":
		next.Spec.Disabled = !current.Spec.Disabled
	case "save":
		if v.Kind == "mcp" {
			var err error
			next, err = b.prepared(q)
			if err != nil {
				return nil, err
			}
		} else {
			v.Body = strings.TrimSpace(strings.TrimPrefix(v.Body, "\ufeff"))
			next = installed{Spec: v}
		}
		// Editing a disabled extension cannot silently turn it back on.
		next.Spec.Disabled = current.Spec.Disabled
	default:
		return nil, errSourceConfig
	}
	published := false
	defer func() {
		if !published && next.Folder != current.Folder {
			b.clean(next.Folder)
		}
	}()
	newState := extensionState{Serial: b.state.Serial + 1, Items: maps.Clone(b.state.Items)}
	delete(newState.Items, key)
	var hub *mc.Hub
	if q.Op != "remove" {
		next.Spec.Version = newState.Serial
		if err := next.Spec.valid(); err != nil {
			return nil, err
		}
		if v.Kind == "skill" && s.skills[v.ID].body != "" {
			return nil, errStale
		}
		count, skills := 0, len(s.skills)
		for _, status := range s.mcp.Status() {
			if v.Kind == "mcp" && status.ID == v.ID {
				return nil, errStale
			}
			count += len(status.Available) + len(status.Pending)
		}
		newState.Items[key] = next
		for _, a := range newState.Items {
			if a.Spec.Kind == "skill" {
				skills++
			} else {
				count += len(a.Spec.Tools)
			}
		}
		if count > 48 || skills > 32 {
			return nil, errors.New("本机最多登记 48 个 MCP 工具和 32 个扩展技能")
		}
		var err error
		candidate := next
		if q.Op == "save" {
			candidate.Spec.Disabled = false
		}
		hub, err = b.connect(ctx, candidate, false)
		if err != nil {
			return nil, err
		}
		if next.Spec.Disabled {
			hub.Close()
			hub = nil
		}
	}
	if ctx.Err() != nil || b.root.Err() != nil || b.write(newState) != nil {
		hub.Close()
		return nil, errWrite
	}
	s.skillMu.Lock()
	var old *mc.Hub
	if v.Kind == "mcp" {
		old = b.hubs[v.ID]
		delete(b.hubs, v.ID)
		if hub != nil {
			b.hubs[v.ID] = hub
		}
	}
	b.state = newState
	published = true
	s.skillMu.Unlock()
	old.Close()
	if q.Op == "remove" || next.Folder != current.Folder {
		b.clean(current.Folder)
	}
	return true, nil
}

func (s *station) extensionAPI(w http.ResponseWriter, r *http.Request) {
	// The main loopback handler also validates Host. Require an explicit origin
	// here, including for viewing a locally installed document or program args.
	if r.Header.Get("Origin") != "http://"+r.Host || r.Header.Get("Sec-Fetch-Site") != "same-origin" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-Rhyaxon-Settings") != "extensions" {
		http.Error(w, "请从本机能力中心操作", http.StatusForbidden)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 192<<10))
	var q extensionRequest
	if err != nil || !utf8.Valid(raw) || decodeLocal(raw, &q) != nil {
		http.Error(w, "配置格式或大小不正确", 400)
		return
	}
	v, err := s.changeExtension(r.Context(), q)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	respond(w, v, nil)
}
