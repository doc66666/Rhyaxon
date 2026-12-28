// Package mcp hosts approved third-party MCP tools. Device-specific drivers
// keep their own identity, sampling and revocation logic.
package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/doc66666/Rhyaxon/internal/redact"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type Command struct {
	Path, Dir string
	Args      []string
}
type Config struct {
	ID       string
	Command  *Command
	Endpoint string
	Tools    []Permission
	// UI-installed tools must still match the definition the owner reviewed, even after restart.
	Expected map[string]string `json:"-"`
}
type Permission struct {
	Capability               string
	Name, Alias, Description string
	Delegated                bool
	Fixed                    map[string]any
}

var idPattern = regexp.MustCompile("^[a-z][a-z0-9_-]{0,26}$")
var (
	ErrConfig      = errors.New("invalid MCP manifest")
	ErrUnavailable = errors.New("MCP 服务不可用或工具版本已变化")
	ErrDenied      = errors.New("未授权的 MCP 工具")
)

func validate(c Config) error {
	if !validSource(c) || len(c.Tools) == 0 {
		return ErrConfig
	}
	names := map[string]bool{}
	for _, p := range c.Tools {
		if !idPattern.MatchString(p.Alias) || p.Name == "" || names[p.Name] || strings.TrimSpace(p.Description) == "" || len([]rune(p.Description)) > 200 || redact.Text(p.Description) != p.Description || strings.ContainsAny(p.Description, "\r\n\x00") {
			return ErrConfig
		}
		names[p.Name] = true
	}
	return nil
}

func validSource(c Config) bool {
	if !idPattern.MatchString(c.ID) || strings.Contains(c.ID, "__") || (c.Command == nil) == (c.Endpoint == "") {
		return false
	}
	if v := c.Command; v != nil {
		return filepath.IsAbs(v.Path) && filepath.IsAbs(v.Dir)
	}
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && (net.ParseIP(u.Hostname()).IsLoopback() || u.Hostname() == "localhost")
}

func transport(c Config) sdk.Transport {
	if v := c.Command; v != nil {
		cmd := exec.Command(v.Path, v.Args...)
		cmd.Dir = v.Dir
		cmd.Env = []string{"PYTHONUTF8=1", "PYTHONIOENCODING=utf-8"}
		for _, key := range []string{"SystemRoot", "PATH", "PATHEXT", "TEMP", "TMP", "LANG", "TZ"} {
			if value, ok := os.LookupEnv(key); ok {
				cmd.Env = append(cmd.Env, key+"="+value)
			}
		}
		hideCommand(cmd)
		return &sdk.CommandTransport{Command: cmd, TerminateDuration: time.Second, MaxLineLength: 2 << 20}
	}
	return &sdk.StreamableClientTransport{Endpoint: c.Endpoint, MaxRetries: -1, HTTPClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

type Hub struct {
	servers []*server
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}
type server struct {
	cfg        Config
	root       context.Context
	mu         sync.RWMutex // never held over I/O
	gate       sync.Mutex
	session    *sdk.ClientSession
	tools      map[string]*entry
	approved   map[string][32]byte
	generation uint64
	dirty      atomic.Uint64
	wake       chan struct{}
	paused     bool
}
type Status struct {
	ID        string   `json:"id"`
	Online    bool     `json:"online"`
	Paused    bool     `json:"paused"`
	Available []string `json:"available"`
	Pending   []string `json:"pending,omitempty"`
}

// Open performs initial discovery before publishing a server. Offline servers
// remain visible to the owner and reconnect without stopping other services.
func Open(ctx context.Context, configs []Config) (*Hub, error) {
	return openHub(ctx, configs, false)
}

// Restore previously reviewed definitions without blocking node startup on
// offline services. The regular monitor publishes them only after discovery.
func Restore(ctx context.Context, cfg Config) (*Hub, error) {
	return openHub(ctx, []Config{cfg}, true)
}

func openHub(ctx context.Context, configs []Config, background bool) (*Hub, error) {
	if len(configs) == 0 {
		return nil, nil
	}
	count := 0
	seen := map[string]bool{}
	for _, c := range configs {
		count += len(c.Tools)
		if err := validate(c); err != nil || seen[c.ID] || count > 48 {
			return nil, ErrConfig
		}
		seen[c.ID] = true
		for _, p := range c.Tools {
			name := c.ID + "." + p.Alias
			if seen[name] {
				return nil, ErrConfig
			}
			seen[name] = true
		}
	}
	root, cancel := context.WithCancel(ctx)
	h := &Hub{cancel: cancel}
	var start sync.WaitGroup
	for _, c := range configs {
		s := &server{root: root, cfg: c, wake: make(chan struct{}, 1), approved: map[string][32]byte{}}
		h.servers = append(h.servers, s)
		if background {
			s.changed()
		} else {
			start.Go(func() { s.refresh(root, false) })
		}
	}
	start.Wait()
	if ctx.Err() != nil {
		cancel()
		for _, s := range h.servers {
			s.disconnect()
		}
		return nil, ctx.Err()
	}
	for _, s := range h.servers {
		h.wg.Go(s.monitor)
	}
	return h, nil
}

// Group combines existing service snapshots for a single authorization check.
// It doesn't own any sessions. Only the original hubs may be closed.
func Group(hubs ...*Hub) *Hub {
	g := &Hub{}
	for _, h := range hubs {
		if h != nil {
			g.servers = append(g.servers, h.servers...)
		}
	}
	return g
}

func (h *Hub) Close() {
	if h == nil || h.cancel == nil {
		return
	}
	h.cancel()
	h.wg.Wait()
}

func (s *server) changed() {
	s.dirty.Add(1)
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
func (s *server) disconnect() {
	s.mu.Lock()
	old := s.session
	s.session = nil
	s.tools = nil
	s.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
}

func (s *server) monitor() {
	defer s.disconnect()
	delay := time.Second
	for {
		s.mu.RLock()
		online, paused := s.session != nil, s.paused
		s.mu.RUnlock()
		interval := delay
		if online || paused {
			interval = 90 * time.Second
		}
		select {
		case <-s.root.Done():
			return
		case <-s.wake:
		case <-time.After(interval):
		}
		if s.root.Err() != nil {
			return
		}
		if err := s.refresh(s.root, false); err != nil {
			delay = min(30*time.Second, delay*2)
		} else {
			delay = time.Second
		}
	}
}

func (s *server) refresh(ctx context.Context, approve bool) error {
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.root.Err() != nil {
		return ErrUnavailable
	}
	s.mu.RLock()
	session, paused := s.session, s.paused
	s.mu.RUnlock()
	if paused {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	stop := context.AfterFunc(s.root, cancel)
	defer stop()
	fresh := session == nil
	if fresh {
		client := sdk.NewClient(&sdk.Implementation{Name: "rhyaxon", Version: "1"}, &sdk.ClientOptions{
			Capabilities:           &sdk.ClientCapabilities{},
			ToolListChangedHandler: func(context.Context, *sdk.ToolListChangedRequest) { s.changed() },
		})
		var err error
		session, err = client.Connect(ctx, transport(s.cfg), &sdk.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
		if err != nil {
			return ErrUnavailable
		}
	}
	gen := s.dirty.Load()
	entries, err := discover(ctx, session, s.cfg)
	if err != nil || s.root.Err() != nil {
		if fresh {
			_ = session.Close()
		} else {
			s.disconnect()
		}
		return ErrUnavailable
	}
	s.mu.Lock()
	s.session = session
	s.tools = entries
	s.generation = gen
	for tag, item := range entries {
		if _, exists := s.approved[tag]; !exists || approve {
			s.approved[tag] = item.version
		}
	}
	s.mu.Unlock()
	if fresh {
		go func() {
			_ = session.Wait()
			s.mu.Lock()
			current := s.session == session
			if current {
				s.session = nil
				s.tools = nil
			}
			s.mu.Unlock()
			if current {
				s.changed()
			}
		}()
	}
	return nil
}

// A changed signature is not silently approved. All published handles pin
// the previous version, even if the alias is subsequently reused.
func discover(ctx context.Context, session *sdk.ClientSession, cfg Config) (map[string]*entry, error) {
	out := map[string]*entry{}
	err := eachTool(ctx, session, func(tool *sdk.Tool) error {
		for _, p := range cfg.Tools {
			if p.Name == tool.Name {
				if expected := cfg.Expected[p.Name]; expected != "" && expected != definition(tool) {
					continue
				}

				tag := "mcp." + cfg.ID + "." + p.Alias
				if out[tag] != nil {
					return ErrConfig
				}
				item, err := compile(tool, p)
				if err != nil {
					return err
				}
				raw, _ := json.Marshal([]any{cfg.ID, p, tool.Name, tool.Description, tool.InputSchema, tool.OutputSchema, tool.Annotations})
				item.version = sha256.Sum256(raw)
				out[tag] = item
			}
		}
		return nil
	})
	return out, err
}

func eachTool(ctx context.Context, session *sdk.ClientSession, visit func(*sdk.Tool) error) error {
	cursor := ""
	seen := map[string]bool{}
	names := map[string]bool{}
	for pages := 0; pages < 64; pages++ {
		if seen[cursor] {
			return ErrUnavailable
		}
		seen[cursor] = true
		list, err := session.ListTools(ctx, &sdk.ListToolsParams{Cursor: cursor})
		if err != nil {
			return err
		}
		for _, tool := range list.Tools {
			if tool == nil || tool.Name == "" || names[tool.Name] {
				return ErrUnavailable
			}
			names[tool.Name] = true
			if err := visit(tool); err != nil {
				return err
			}
		}
		cursor = list.NextCursor
		if cursor == "" {
			return nil
		}
	}
	return ErrUnavailable
}

func definition(t *sdk.Tool) string {
	b, _ := json.Marshal([]any{t.Name, t.Description, t.InputSchema, t.OutputSchema, t.Annotations})
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

type Preview struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Definition  string `json:"definition"`
}

// Inspect lists tools without granting any capability or executing a tool.
func Inspect(ctx context.Context, cfg Config) ([]Preview, error) {
	if !validSource(cfg) {
		return nil, ErrConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client := sdk.NewClient(&sdk.Implementation{Name: "rhyaxon", Version: "1"}, &sdk.ClientOptions{Capabilities: &sdk.ClientCapabilities{}})
	session, err := client.Connect(ctx, transport(cfg), &sdk.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		return nil, ErrUnavailable
	}
	defer session.Close()
	var tools []Preview
	err = eachTool(ctx, session, func(t *sdk.Tool) error {
		if len(tools) >= 512 || len(t.Name) > 256 {
			return ErrConfig
		}
		d := []rune(strings.Join(strings.Fields(redact.Text(t.Description)), " "))
		tools = append(tools, Preview{t.Name, string(d[:min(len(d), 200)]), definition(t)})
		return nil
	})
	if err != nil || len(tools) == 0 {
		return nil, ErrUnavailable
	}
	return tools, nil
}

func (s *server) ready() bool {
	return s.root.Err() == nil && !s.paused && s.session != nil && s.generation == s.dirty.Load()
}
func (h *Hub) Status() []Status {
	if h == nil {
		return nil
	}
	var out []Status
	for _, s := range h.servers {
		s.mu.RLock()
		v := Status{ID: s.cfg.ID, Online: s.ready(), Paused: s.paused}
		for _, p := range s.cfg.Tools {
			tag := "mcp." + s.cfg.ID + "." + p.Alias
			item := s.tools[tag]
			if item != nil && v.Online && item.version == s.approved[tag] {
				v.Available = append(v.Available, tag)
			} else {
				v.Pending = append(v.Pending, tag)
			}
		}
		s.mu.RUnlock()
		out = append(out, v)
	}
	return out
}

func (h *Hub) Action(ctx context.Context, id, op string) error {
	if h == nil {
		return ErrUnavailable
	}
	for _, s := range h.servers {
		if id != s.cfg.ID {
			continue
		}
		switch op {
		case "pause":
			s.gate.Lock()
			s.mu.Lock()
			s.paused = true
			s.mu.Unlock()
			s.disconnect()
			s.gate.Unlock()
			return nil
		case "resume":
			s.mu.Lock()
			s.paused = false
			s.mu.Unlock()
			return s.refresh(ctx, false)
		case "refresh", "approve":
			return s.refresh(ctx, op == "approve")
		}
	}
	return ErrConfig
}

type Handle struct {
	Capability             string
	Tag, Name, Description string
	Schema                 json.RawMessage
	server                 *server
	item                   *entry
}

// Version is local to the host and must never be advertised to peers.
func (v Handle) Version() [32]byte { return v.item.version }
func (v Handle) Delegatable() bool { return v.item.permission.Delegated && v.Current() }

func (v Handle) Current() bool {
	s := v.server
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ready() && s.tools[v.Tag] != nil && s.tools[v.Tag].version == v.item.version && s.approved[v.Tag] == v.item.version
}

// For local use pass owner=true. A peer must have both a delegated tool and
// its exact alias on an authenticated grant. No discovery or I/O under locks.
func (h *Hub) Bind(tags []string, owner bool) ([]Handle, error) {
	var out []Handle
	if h != nil {
		for _, s := range h.servers {
			s.mu.RLock()
			if s.ready() {
				for tag, e := range s.tools {
					if s.approved[tag] != e.version || !owner && (!e.permission.Delegated || !slices.Contains(tags, tag)) {
						continue
					}
					out = append(out, Handle{Tag: tag, Name: "mcp__" + s.cfg.ID + "__" + e.permission.Alias, Capability: e.permission.Capability, Description: e.permission.Description, Schema: slices.Clone(e.schema), server: s, item: e})
				}
			}
			s.mu.RUnlock()
		}
	}
	for _, tag := range tags {
		if strings.HasPrefix(tag, "mcp.") && !slices.ContainsFunc(out, func(v Handle) bool { return v.Tag == tag }) {
			return nil, ErrDenied
		}
	}
	slices.SortFunc(out, func(a, b Handle) int { return strings.Compare(a.Tag, b.Tag) })
	return out, nil
}

func (v Handle) Call(ctx context.Context, raw json.RawMessage) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	args, err := v.item.arguments(raw)
	if err != nil {
		return "", err
	}
	s := v.server
	s.mu.RLock()
	session := s.session
	s.mu.RUnlock()
	if session == nil || !v.Current() {
		return "", ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// Never replay a call automatically. Its outcome may be unknown.
	result, err := session.CallTool(ctx, &sdk.CallToolParams{Name: v.item.permission.Name, Arguments: args})
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if !v.Current() {
		return "", ErrUnavailable
	}
	s.mu.RLock()
	same := session == s.session
	s.mu.RUnlock()
	if !same {
		return "", ErrUnavailable
	}
	if err != nil {
		s.changed()
		return "", fmt.Errorf("MCP 调用未能确认，未重放")
	}
	return v.item.output(result)
}
