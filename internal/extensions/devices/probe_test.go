package devices_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ct "github.com/doc66666/Rhyaxon/internal/contracts/contracttest"
	"github.com/doc66666/Rhyaxon/internal/extensions/devices"
)

// The helper runs only in a child process. Its working directory contains a
// synthetic reading and a counter. A separate process handles each MCP session.
func TestSimulatorProcess(t *testing.T) {
	if len(os.Args) < 2 || os.Args[len(os.Args)-1] != "rhyaxon-simulated-probe" {
		return
	}
	runSimulator()
	os.Exit(0)
}

func runSimulator() {
	scanner := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	mode, _ := os.ReadFile("mode")
	stage := 0
	for scanner.Scan() {
		var q struct {
			JSONRPC, Method string
			ID              int
			Params          json.RawMessage
		}
		if json.Unmarshal(scanner.Bytes(), &q) != nil || q.JSONRPC != "2.0" {
			return
		}
		var result any
		switch q.Method {
		case "initialize":
			if stage != 0 || q.ID == 0 {
				return
			}
			var params struct{ ProtocolVersion string }
			if json.Unmarshal(q.Params, &params) != nil || params.ProtocolVersion != "2025-11-25" {
				return
			}
			version := params.ProtocolVersion
			if string(mode) == "old" {
				version = "old"
			}
			result = map[string]any{"protocolVersion": version, "serverInfo": map[string]string{"name": "synthetic probe", "version": "1"}, "capabilities": map[string]any{"tools": map[string]bool{"listChanged": false}}}
			stage = 1
		case "notifications/initialized":
			if stage != 1 || q.ID != 0 {
				return
			}
			stage = 2
			continue
		case "tools/list":
			if stage != 2 || q.ID == 0 {
				return
			}
			var params struct{ Cursor string }
			if json.Unmarshal(q.Params, &params) != nil {
				return
			}
			if params.Cursor == "" {
				result = map[string]any{"tools": []any{}, "nextCursor": "page2"}
				break
			}
			if params.Cursor != "page2" {
				return
			}
			if string(mode) == "pause-list" {
				if os.WriteFile("listed", nil, 0600) != nil {
					return
				}
				for {
					if _, err := os.Stat("resume"); err == nil {
						break
					}
					time.Sleep(5 * time.Millisecond)
				}
			}
			name := "read_sample"
			if string(mode) == "no-tool" {
				name = "other"
			}
			entry := map[string]any{"name": name, "inputSchema": map[string]string{"type": "object"}}
			tools := []any{entry}
			if string(mode) == "duplicate" {
				tools = append(tools, entry)
			}
			result = map[string]any{"tools": tools}
			stage = 3
		case "tools/call":
			if stage != 3 || q.ID == 0 {
				return
			}
			var params struct {
				Name      string
				Arguments c.DeviceQuery
			}
			if json.Unmarshal(q.Params, &params) != nil || params.Name != "read_sample" || params.Arguments.Device != "probe-07" {
				return
			}
			if string(mode) == "exit" {
				return
			}
			log, err := os.OpenFile("calls", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
			if err != nil {
				return
			}
			_, err = log.WriteString("R")
			log.Close()
			if err != nil {
				return
			}
			data, err := os.ReadFile("sample.json")
			if err != nil {
				return
			}
			content := map[string]any{"content": []any{}, "structuredContent": json.RawMessage(data)}
			if string(mode) == "tool-error" {
				content["isError"] = true
			}
			result = content
		default:
			return
		}
		if out.Encode(map[string]any{"jsonrpc": "2.0", "id": q.ID, "result": result}) != nil {
			return
		}
	}
}

type setup struct {
	lab   ct.Lab
	cmd   devices.Command
	probe *devices.Probe
	req   c.Request
	clock time.Time
}

func start(t *testing.T) *setup {
	t.Helper()
	l := ct.Load(t)
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s := &setup{lab: l, clock: l.Clock, cmd: devices.Command{Path: exe, Dir: dir, Args: []string{"-test.run=^TestSimulatorProcess$", "--", "rhyaxon-simulated-probe"}}, req: l.ReadRequest("device.read", c.DeviceQuery{Device: l.Reading.Device})}
	raw, err := os.ReadFile(filepath.Join(l.Dir, "sensor.json"))
	if err != nil {
		t.Fatal(err)
	}
	s.write(t, "sample.json", string(raw))
	s.probe, err = devices.Register(t.Context(), l.Reading.Device, l.Owner, s.cmd, func() time.Time { return s.clock })
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func (s *setup) write(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.cmd.Dir, name), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
func (s *setup) calls(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.cmd.Dir, "calls"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return len(b)
}
func rejected(t *testing.T, p *devices.Probe, who c.Principal, r c.Request, expected error) {
	t.Helper()
	got, err := p.Invoke(t.Context(), who, r)
	if !errors.Is(err, expected) || !reflect.DeepEqual(got, c.Result{}) {
		t.Fatalf("want empty result and %v, got %+v and %v", expected, got, err)
	}
}
func TestProbeCatalogAndRevocation(t *testing.T) {
	s := start(t)
	ctx := t.Context()
	owner := s.lab.Owner
	member := owner
	member.Subject = "member"
	member.Audience = "member"
	stranger := member
	stranger.Node = "B/node"
	cat := ct.ReadCatalog{Provider: s.probe, Now: func() time.Time { return s.clock }}
	expiry := s.clock.Add(time.Minute)
	if err := s.probe.ShareView(member, expiry); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		p    c.Principal
		want int
	}{{owner, 1}, {member, 1}, {stranger, 0}} {
		got, err := cat.List(ctx, tc.p)
		if err != nil || len(got) != tc.want {
			t.Fatal(got, err)
		}
		if tc.p == member && (got[0].ExpiresAt == nil || !got[0].ExpiresAt.Equal(expiry) || !got[0].Online) {
			t.Fatal(got)
		}
	}
	res, err := cat.Propose(ctx, owner, s.req)
	if err != nil || res.Result == nil {
		t.Fatal(res, err)
	}
	var sample c.Reading
	if json.Unmarshal(res.Result.Data, &sample) != nil || !reflect.DeepEqual(sample, s.lab.Reading) {
		t.Fatal(string(res.Result.Data))
	}
	rejected(t, s.probe, member, s.req, c.ErrDenied)
	rejected(t, s.probe, stranger, s.req, c.ErrDenied)
	s.clock = expiry
	if got, err := cat.List(ctx, member); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	s.probe.Disconnect()
	if got, err := cat.List(ctx, owner); err != nil || len(got) != 1 || got[0].Online {
		t.Fatal(got, err)
	}
	rejected(t, s.probe, owner, s.req, c.ErrOffline)
	if err = s.probe.Reconnect(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = cat.Propose(ctx, owner, s.req); err != nil {
		t.Fatal(err)
	}
	s.probe.Revoke()
	rejected(t, s.probe, owner, s.req, c.ErrDenied)
	if got, err := cat.List(ctx, owner); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if err = s.probe.Reconnect(ctx); !errors.Is(err, c.ErrDenied) {
		t.Fatal(err)
	}
	if got := s.calls(t); got != 2 {
		t.Fatalf("actual simulator reads = %d, want 2", got)
	}
}

func TestProbeChecksBeforeDriver(t *testing.T) {
	s := start(t)
	for _, arg := range []string{`{}`, `{"device":"other"}`, `{"device":"probe-07","extra":1}`, "null", "broken"} {
		r := s.req
		r.Arguments = json.RawMessage(arg)
		rejected(t, s.probe, s.lab.Owner, r, c.ErrInvalid)
	}
	r := s.req
	r.ExpiresAt = s.clock
	rejected(t, s.probe, s.lab.Owner, r, c.ErrDenied)
	r = s.req
	r.From = "other"
	rejected(t, s.probe, s.lab.Owner, r, c.ErrDenied)
	r = s.req
	r.CapabilityVersion++
	rejected(t, s.probe, s.lab.Owner, r, c.ErrUnsupported)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.probe.Invoke(ctx, s.lab.Owner, s.req); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if got := s.calls(t); got != 0 {
		t.Fatal(got)
	}
}
func TestSimulatorDiscoveryAndResults(t *testing.T) {
	s := start(t)
	for _, mode := range []string{"old", "no-tool", "duplicate"} {
		s.write(t, "mode", mode)
		if err := s.probe.Reconnect(t.Context()); !errors.Is(err, c.ErrUnsupported) {
			t.Fatal(mode, err)
		}
	}
	s.write(t, "mode", "")
	if err := s.probe.Reconnect(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.write(t, "sample.json", `{"device":"probe-07","source":"simulated"}`)
	rejected(t, s.probe, s.lab.Owner, s.req, c.ErrInvalid)
	for _, tc := range []struct {
		value, quality string
		wantNil        bool
	}{{"0", "valid", false}, {"null", "missing", true}} {
		s.write(t, "sample.json", `{"device":"probe-07","source":"simulated","sample_id":"S3","elapsed_s":0,"unit":"°C","quality":"`+tc.quality+`","value":`+tc.value+`,"revision":1,"private_note":"LOCAL_ONLY_TEST"}`)
		r, err := s.probe.Invoke(t.Context(), s.lab.Owner, s.req)
		var got c.Reading
		var fields map[string]any
		if err != nil || json.Unmarshal(r.Data, &got) != nil || json.Unmarshal(r.Data, &fields) != nil || (got.Value == nil) != tc.wantNil || len(fields) != 8 {
			t.Fatal(string(r.Data), err)
		}
	}
	s.write(t, "mode", "tool-error")
	rejected(t, s.probe, s.lab.Owner, s.req, devices.ErrTool)
	s.write(t, "mode", "exit")
	rejected(t, s.probe, s.lab.Owner, s.req, c.ErrOffline)
	if listed, _ := s.probe.List(t.Context(), s.lab.Owner); len(listed) != 1 || listed[0].Online {
		t.Fatal(listed)
	}
}

func TestRevokeWhileListingTools(t *testing.T) {
	s := start(t)
	s.write(t, "mode", "pause-list")
	done := make(chan error, 1)
	go func() { _, err := s.probe.Invoke(t.Context(), s.lab.Owner, s.req); done <- err }()
	deadline := time.Now().Add(4 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(s.cmd.Dir, "listed")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("simulator did not reach discovery gate")
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.probe.Revoke()
	s.write(t, "resume", "yes")
	if err := <-done; !errors.Is(err, c.ErrDenied) {
		t.Fatal(err)
	}
	if got := s.calls(t); got != 0 {
		t.Fatalf("read after revocation: %d", got)
	}
}
