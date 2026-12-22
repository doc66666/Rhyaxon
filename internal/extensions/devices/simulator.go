// Package devices exposes the locally registered, read-only simulated probe.
package devices

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"unicode/utf8"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// ErrTool means the approved simulator received the call and reported failure.
var ErrTool = errors.New("simulated probe read failed")

const protocol = "2025-11-25"
const tool = "read_sample"

// Command is supplied by the authenticated local host after program approval.
// Path, Dir and Args must never come from a capability invocation.
type Command struct {
	Path, Dir string
	Args      []string
}

type session struct {
	in  *json.Encoder
	out *bufio.Scanner
	id  int
}

func (s *session) send(method string, params any, reply any) error {
	if err := s.write(method, params, reply != nil); err != nil {
		return err
	}
	if reply == nil {
		return nil
	}
	return s.receive(reply)
}
func (s *session) write(method string, params any, request bool) error {
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		msg["params"] = params
	}
	if request {
		s.id++
		msg["id"] = s.id
	}
	if err := s.in.Encode(msg); err != nil {
		return c.ErrOffline
	}
	return nil
}
func (s *session) receive(reply any) error {
	if !s.out.Scan() {
		return c.ErrOffline
	}
	var response struct {
		Version string `json:"jsonrpc"`
		ID      int
		Result  json.RawMessage
		Error   json.RawMessage
	}
	if json.Unmarshal(s.out.Bytes(), &response) != nil || response.Version != "2.0" || response.ID != s.id || len(response.Error) != 0 || len(response.Result) == 0 || string(response.Result) == "null" || json.Unmarshal(response.Result, reply) != nil {
		return c.ErrInvalid
	}
	return nil
}

// Each operation gets a short-lived session with the registered simulator.
// The simulator advertises one fixed tool and no asynchronous list changes.
func (command Command) run(ctx context.Context, device string, gate func(func() error) error) (c.Reading, error) {
	var sample c.Reading
	if !filepath.IsAbs(command.Path) || !filepath.IsAbs(command.Dir) {
		return sample, c.ErrInvalid
	}
	cmd := exec.CommandContext(ctx, command.Path, command.Args...)
	cmd.Dir = command.Dir
	cmd.Env = []string{}
	if root := os.Getenv("SystemRoot"); root != "" {
		cmd.Env = append(cmd.Env, "SystemRoot="+root)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return sample, c.ErrOffline
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return sample, c.ErrOffline
	}
	defer stdout.Close()
	if err = cmd.Start(); err != nil {
		return sample, c.ErrOffline
	}
	defer func() {
		// EOF gives the simulator a chance to exit normally. CommandContext bounds shutdown.
		_ = stdin.Close()
		_ = stdout.Close()
		_ = cmd.Wait()
	}()
	stop := context.AfterFunc(ctx, func() { _ = stdout.Close(); _ = stdin.Close() })
	defer stop()
	s := session{in: json.NewEncoder(stdin), out: bufio.NewScanner(stdout)}
	if err = s.discover(); err != nil {
		return sample, err
	}
	if gate == nil {
		return sample, nil
	}
	var reply struct {
		IsError           bool
		StructuredContent json.RawMessage
	}
	err = gate(func() error {
		return s.write("tools/call", map[string]any{"name": tool, "arguments": c.DeviceQuery{Device: device}}, true)
	})
	if err != nil {
		return sample, err
	}
	if err = s.receive(&reply); err != nil {
		return sample, err
	}
	if reply.IsError {
		return c.Reading{}, ErrTool
	}
	if json.Unmarshal(reply.StructuredContent, &sample) != nil || !validReading(reply.StructuredContent, sample, device) {
		return c.Reading{}, c.ErrInvalid
	}
	return sample, nil
}

func (s *session) discover() error {
	var init struct {
		ProtocolVersion string
		Capabilities    struct{ Tools *struct{ ListChanged bool } }
	}
	err := s.send("initialize", map[string]any{"protocolVersion": protocol, "clientInfo": map[string]string{"name": "rhyaxon-probe", "version": "1"}, "capabilities": struct{}{}}, &init)
	if err != nil {
		return err
	}
	if init.ProtocolVersion != protocol || init.Capabilities.Tools == nil || init.Capabilities.Tools.ListChanged {
		return c.ErrUnsupported
	}
	if err = s.send("notifications/initialized", nil, nil); err != nil {
		return err
	}
	params := map[string]string{}
	seen := map[string]bool{}
	found := false
	for page := 0; page < 16; page++ {
		var list struct {
			Tools []struct {
				Name        string
				InputSchema struct{ Type string }
			}
			NextCursor string
		}
		if err = s.send("tools/list", params, &list); err != nil {
			return err
		}
		for _, item := range list.Tools {
			if item.Name == tool {
				if found || item.InputSchema.Type != "object" {
					return c.ErrUnsupported
				}
				found = true
			}
		}
		if list.NextCursor == "" {
			if found {
				return nil
			}
			return c.ErrUnsupported
		}
		if seen[list.NextCursor] {
			return c.ErrInvalid
		}
		seen[list.NextCursor] = true
		params["cursor"] = list.NextCursor
	}
	return c.ErrInvalid
}

func validReading(raw json.RawMessage, s c.Reading, device string) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return false
	}
	for _, key := range []string{"device", "source", "sample_id", "elapsed_s", "value", "unit", "quality", "revision"} {
		v, ok := fields[key]
		if !ok || (string(v) == "null" && key != "value") {
			return false
		}
	}
	return s.Device == device && s.Source == "simulated" && s.SampleID != "" && utf8.RuneCountInString(s.SampleID) <= 64 && s.Unit == "°C" && s.Revision > 0 && s.ElapsedSeconds >= 0 &&
		((s.Quality == "valid" && s.Value != nil) || (s.Quality == "missing" && s.Value == nil))
}
