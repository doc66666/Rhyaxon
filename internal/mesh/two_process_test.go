package mesh

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ct "github.com/doc66666/Rhyaxon/internal/contracts/contracttest"
)

const helperPrefix = "MESHCTL "

type helperCommand struct {
	Cmd             string      `json:"cmd"`
	Invite          *Invitation `json:"invite,omitempty"`
	InviterAudience string      `json:"inviterAudience,omitempty"`
	Addresses       []string    `json:"addresses,omitempty"`
}

type helperReply struct {
	Event      string      `json:"event"`
	PID        int         `json:"pid,omitempty"`
	Addr       string      `json:"addr,omitempty"`
	Acceptance *Acceptance `json:"acceptance,omitempty"`
	Writes     int         `json:"writes,omitempty"`
	Receipts   int         `json:"receipts,omitempty"`
}

func emitHelper(v helperReply) {
	data, _ := json.Marshal(v)
	fmt.Fprintln(os.Stdout, helperPrefix+string(data))
}

// TestMeshHelperProcess is the receiver side of the two-process test. It is a
// no-op during normal `go test` runs and only acts when spawned by the parent.
func TestMeshHelperProcess(t *testing.T) {
	if os.Getenv("MESH_HELPER") != "1" {
		t.Skip("helper process only")
	}
	lab := ct.Load(t)
	dir := os.Getenv("MESH_DIR")
	if dir == "" {
		t.Fatal("MESH_DIR is required")
	}
	fake := ct.NewExecutor(lab.Clock)
	var dropped atomic.Bool
	node, err := NewNode(Config{
		Dir:           dir,
		Node:          lab.Request.To,
		Subject:       "B",
		OwnerAudience: "owner",
		ListenAddr:    "127.0.0.1:0",
		Executor:      fake,
		Attempts:      1,
		RetryDelay:    time.Millisecond,
		RPCTimeout:    3 * time.Second,
		// Simulate a reply lost after the fake executor committed the write.
		ReplyFault: func(kind string) error {
			if kind == kindSend && dropped.CompareAndSwap(false, true) {
				return errDroppedReply
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := node.Start(); err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	emitHelper(helperReply{Event: "ready", PID: os.Getpid(), Addr: node.Addr()})

	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var cmd helperCommand
		if err := json.Unmarshal(scanner.Bytes(), &cmd); err != nil {
			t.Fatalf("bad helper command: %v", err)
		}
		switch cmd.Cmd {
		case "accept":
			acc, err := node.AcceptInvitation(cmd.Invite, AcceptOptions{
				InviterAudience: cmd.InviterAudience,
				Addresses:       cmd.Addresses,
			})
			if err != nil {
				t.Fatalf("AcceptInvitation: %v", err)
			}
			// The receiver host pre-authorized exactly the lab fixture for the
			// authenticated remote owner principal. Nothing is granted by wire.
			if err := fake.Allow(lab.Owner, lab.Request); err != nil {
				t.Fatalf("fake Allow: %v", err)
			}
			emitHelper(helperReply{Event: "accepted", Addr: node.Addr(), Acceptance: acc})
		case "counts":
			w, r := fake.Counts()
			emitHelper(helperReply{Event: "counts", Writes: w, Receipts: r})
		case "close":
			emitHelper(helperReply{Event: "bye"})
			return
		default:
			t.Fatalf("unknown helper command %q", cmd.Cmd)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
}

type helperProcess struct {
	t          *testing.T
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	stdout     *bufio.Reader
	stderr     bytes.Buffer
	transcript strings.Builder
	done       chan struct{}
	waitErr    error
	pid        int
	addr       string
}

func startHelperProcess(t *testing.T, dir string) *helperProcess {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestMeshHelperProcess$", "-test.timeout=60s")
	cmd.Env = append(os.Environ(), "MESH_HELPER=1", "MESH_DIR="+dir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	h := &helperProcess{t: t, cmd: cmd, stdin: stdin, stdout: bufio.NewReader(stdoutPipe), done: make(chan struct{})}
	cmd.Stderr = &h.stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		h.waitErr = cmd.Wait()
		close(h.done)
	}()
	t.Cleanup(func() {
		_ = h.stdin.Close()
		select {
		case <-h.done:
		case <-time.After(4 * time.Second):
			_ = h.cmd.Process.Kill()
			<-h.done
			t.Logf("helper process killed on cleanup")
		}
		if t.Failed() {
			t.Logf("helper stderr: %s", h.stderr.String())
			if h.transcript.Len() > 0 {
				t.Logf("helper stdout:\n%s", h.transcript.String())
			}
		}
	})
	ready := h.readEvent()
	if ready.Event != "ready" || ready.PID == 0 || ready.Addr == "" {
		t.Fatalf("unexpected helper greeting: %+v", ready)
	}
	h.pid, h.addr = ready.PID, ready.Addr
	return h
}

func (h *helperProcess) readEvent() helperReply {
	h.t.Helper()
	for {
		line, err := h.stdout.ReadString('\n')
		if err != nil {
			select {
			case <-h.done:
				h.t.Fatalf("helper exited before replying: %v (wait=%v, stderr=%s, stdout=%s)", err, h.waitErr, h.stderr.String(), h.transcript.String())
			default:
			}
			h.t.Fatalf("reading helper reply: %v (stderr=%s, stdout=%s)", err, h.stderr.String(), h.transcript.String())
		}
		if !strings.HasPrefix(line, helperPrefix) {
			h.transcript.WriteString(line)
			continue
		}
		var out helperReply
		if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, helperPrefix))), &out); err != nil {
			h.t.Fatalf("invalid helper reply %q: %v", line, err)
		}
		return out
	}
}

func (h *helperProcess) call(cmd helperCommand) helperReply {
	h.t.Helper()
	data, err := json.Marshal(cmd)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.stdin.Write(append(data, '\n')); err != nil {
		h.t.Fatalf("write helper command: %v", err)
	}
	return h.readEvent()
}

func setupTwoProcess(t *testing.T, attempts int) (*Node, ct.Lab, *helperProcess) {
	t.Helper()
	lab := ct.Load(t)
	child := startHelperProcess(t, filepath.Join(t.TempDir(), "receiver"))
	if child.pid == os.Getpid() {
		t.Fatal("receiver did not run in a separate process")
	}
	sender := newTestNode(t, filepath.Join(t.TempDir(), "sender"), lab.Owner.Node, lab.Owner.Subject, nil, func(cfg *Config) {
		cfg.Attempts = attempts
		cfg.RetryDelay = 2 * time.Millisecond
		cfg.RPCTimeout = 3 * time.Second
	})
	inv, err := sender.CreateInvitation(5*time.Minute, "owner")
	if err != nil {
		t.Fatal(err)
	}
	ev := child.call(helperCommand{Cmd: "accept", Invite: inv, InviterAudience: "owner"})
	if ev.Event != "accepted" || ev.Acceptance == nil || ev.Addr != child.addr {
		t.Fatalf("unexpected accept event: %+v", ev)
	}
	peer, err := sender.CompleteInvitation(ev.Acceptance)
	if err != nil {
		t.Fatal(err)
	}
	if peer.Node != lab.Request.To || len(peer.Addresses) != 1 || peer.Addresses[0] != child.addr {
		t.Fatalf("sender pinned unexpected receiver address: %+v", peer)
	}
	return sender, lab, child
}

func TestTwoProcessQueryAfterDroppedReply(t *testing.T) {
	sender, lab, child := setupTwoProcess(t, 1)
	got, err := sender.Send(context.Background(), lab.Owner, lab.Request)
	if !errors.Is(err, c.ErrOffline) || got.Status != "" {
		t.Fatalf("first Send after dropped reply = %+v err=%v, want ErrOffline", got, err)
	}
	counts := child.call(helperCommand{Cmd: "counts"})
	if counts.Event != "counts" || counts.Writes != 1 || counts.Receipts != 1 {
		t.Fatalf("receiver counts after lost reply = %+v, want writes=1 receipts=1", counts)
	}
	recovered, err := sender.Query(context.Background(), lab.Owner, lab.Request.Operation())
	if err != nil || recovered.Status != c.Committed || recovered.TaskID != "T07" || recovered.Operation != lab.Request.Operation() {
		t.Fatalf("cross-process Query = %+v err=%v", recovered, err)
	}
	counts = child.call(helperCommand{Cmd: "counts"})
	if counts.Writes != 1 || counts.Receipts != 1 {
		t.Fatalf("Query changed receiver counts: %+v", counts)
	}
	resent, err := sender.Send(context.Background(), lab.Owner, lab.Request)
	if err != nil || resent.Status != c.Committed || resent.Operation != lab.Request.Operation() {
		t.Fatalf("same-request resend = %+v err=%v", resent, err)
	}
	counts = child.call(helperCommand{Cmd: "counts"})
	if counts.Writes != 1 || counts.Receipts != 1 {
		t.Fatalf("resend duplicated receiver work: %+v", counts)
	}
}

func TestTwoProcessBoundedResendRecoversDroppedReply(t *testing.T) {
	sender, lab, child := setupTwoProcess(t, 2)
	got, err := sender.Send(context.Background(), lab.Owner, lab.Request)
	if err != nil || got.Status != c.Committed || got.TaskID != "T07" || got.Operation != lab.Request.Operation() {
		t.Fatalf("Send with automatic resend = %+v err=%v", got, err)
	}
	counts := child.call(helperCommand{Cmd: "counts"})
	if counts.Writes != 1 || counts.Receipts != 1 {
		t.Fatalf("automatic resend duplicated receiver work: %+v", counts)
	}
	again, err := sender.Query(context.Background(), lab.Owner, lab.Request.Operation())
	if err != nil || again.Status != c.Committed {
		t.Fatalf("Query after recovered reply = %+v err=%v", again, err)
	}
	counts = child.call(helperCommand{Cmd: "counts"})
	if counts.Writes != 1 || counts.Receipts != 1 {
		t.Fatalf("query changed receiver counts: %+v", counts)
	}
}
