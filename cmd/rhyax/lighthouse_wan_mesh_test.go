//go:build mesh

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Opt-in, two separate machines. Only the initial pairing files cross the
// management channel. A controller stops the first service at the CUT event.
// Neither node gets a failover instruction, new token or retry from the test.
func TestLighthouseWANFailover(t *testing.T) {
	role := os.Getenv("RHYAXON_WAN_TEST_ROLE")
	if role == "" {
		t.Skip("two-host test; see docs/lighthouse.md")
	}
	dir := os.Getenv("RHYAXON_WAN_TEST_DIR")
	if !filepath.IsAbs(dir) || (role != "lead" && role != "worker") {
		t.Fatal("use an isolated absolute directory and lead or worker")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 110*time.Second)
	defer cancel()
	const size = 16*bridge.ChunkSize + 17
	var data []byte
	var calls atomic.Int32
	if role == "worker" {
		data = make([]byte, size)
		_, err := rand.Read(data)
		mustPlan(t, err)
	}
	model := modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if role == "lead" {
			if in.Role == "navigator" {
				return `{"steps":[{"id":"digest","node":"lab/worker","check":"compute file digest"}]}`, nil
			}
			for _, word := range strings.FieldsFunc(in.Goal, func(r rune) bool { return !(r >= 'a' && r <= 'f' || r >= '0' && r <= '9') }) {
				if len(word) == 64 {
					return fmt.Sprintf(`{"answer":"%s"}`, word), nil
				}
			}
			return "", errors.New("remote digest missing")
		}
		if calls.Add(1) != 1 {
			return "", errors.New("duplicate execution")
		}
		fmt.Println("WAN START", time.Now().UTC().Format(time.RFC3339Nano))
		h := sha256.New()
		// Pace the work, independently of the connection and fault injector.
		for i := 0; i < len(data); i += bridge.ChunkSize {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(700 * time.Millisecond):
			}
			h.Write(data[i:min(i+bridge.ChunkSize, len(data))])
		}
		result := fmt.Sprintf("%x", h.Sum(nil))
		fmt.Println("WAN FINISH", time.Now().UTC().Format(time.RFC3339Nano), result)
		return "sha256 " + result, nil
	})
	e, err := rhyax.New("", model)
	mustPlan(t, err)
	t.Cleanup(e.Close)
	s := localStation(e, "lab/"+role)
	s.lighthouseFile = filepath.Join(dir, "primary.json")
	s.lighthouseBackups = []string{filepath.Join(dir, "backup.json")}
	mustPlan(t, s.connect(t.TempDir(), "127.0.0.1:0"))
	defer s.link.Close()
	net := s.link.(*meshLink)
	waitStrict(t, ctx, func() bool {
		w := net.WANStatus()
		return len(w.Lighthouses) == 2 && w.Lighthouses[0].Reserved && w.Lighthouses[1].Reserved
	})
	emit := func(name string, value any) {
		raw, err := json.Marshal(value)
		mustPlan(t, err)
		path := filepath.Join(dir, name)
		mustPlan(t, os.WriteFile(path+".tmp", raw, 0600))
		mustPlan(t, os.Rename(path+".tmp", path))
		fmt.Println("WAN READY", name)
	}
	read := func(name string) []byte {
		path := filepath.Join(dir, name)
		waitStrict(t, ctx, func() bool { _, err := os.Stat(path); return err == nil })
		raw, err := os.ReadFile(path)
		mustPlan(t, err)
		return raw
	}
	verify := func() {
		w := net.WANStatus()
		fmt.Printf("WAN ROUTE direct=%d switches=%d lights=%+v calls=%d registrations=%d late=%d\n", w.Connections, w.RelaySwitches, w.Lighthouses, calls.Load(), w.Reservations, w.LateRenewals)
		if w.Connections != 0 || w.RelaySwitches != 1 || w.Lighthouses[0].Reserved || w.Lighthouses[0].RelayStreams == 0 || !w.Lighthouses[1].Reserved || w.Lighthouses[1].RelayStreams == 0 {
			t.Fatal("wrong route")
		}
	}
	if role == "worker" {
		acc, err := net.Pair("accept", read("invitation.json"))
		mustPlan(t, err)
		_, err = s.action(ctx, request{Op: "allowPlan", Peer: "lab/lead", Tags: []string{"digest"}})
		mustPlan(t, err)
		_, err = s.host.Share(ctx, "lab/lead", "file", "", false, data)
		mustPlan(t, err)
		emit("acceptance.json", acc)
		read("done")
		verify()
		if calls.Load() != 1 {
			t.Fatal("wrong execution count")
		}
		return
	}
	inv, err := net.Pair("invite", nil)
	mustPlan(t, err)
	emit("invitation.json", inv)
	_, err = net.Pair("complete", read("acceptance.json"))
	mustPlan(t, err)
	const peer = "lab/worker"
	shares, err := s.action(ctx, request{Op: "list", Peer: peer})
	mustPlan(t, err)
	var file bridge.Share
	for _, x := range shares.([]bridge.Share) {
		if x.Kind == "file" {
			file = x
		}
	}
	if file.Artifact == nil || file.Artifact.Bytes != size {
		t.Fatal("no file")
	}
	w := net.WANStatus()
	if w.Connections != 0 || w.Lighthouses[0].RelayStreams == 0 || w.Lighthouses[1].RelayStreams != 0 {
		t.Fatal("missing primary route")
	}
	audit := &failoverAudit{link: s.link}
	s.link = audit
	raw, err := json.Marshal(planInput{Goal: "Compute the SHA-256 of your shared file", Peers: []string{peer}})
	mustPlan(t, err)
	begin := time.Now()
	_, err = s.action(ctx, request{Op: "plan", Payload: raw})
	mustPlan(t, err)
	plan := s.plans.items[0]
	defer plan.cancel()
	waitStrict(t, ctx, func() bool {
		select {
		case <-plan.done:
			t.Fatal("ended early", plan.snapshot().Phase)
		default:
		}
		return audit.receiptQueries.Load() > 0
	})
	who, ok := net.Identity(peer)
	if !ok {
		t.Fatal("missing peer")
	}
	who.TaskID = file.ID
	tap := &wanPull{meshLink: net}
	var cut time.Time
	var last int64
	start := time.Now()
	r, err := s.host.ReceiveProgress(ctx, tap, who, file, func(n int64) {
		if n < last {
			t.Fatal("rewound checkpoint")
		}
		last = n
		if n >= 2*bridge.ChunkSize && cut.IsZero() {
			cut = time.Now()
			fmt.Printf("WAN CUT offset=%d elapsed=%s\n", n, time.Since(begin).Round(time.Millisecond))
		}
		fmt.Printf("WAN PROGRESS offset=%d ms=%d switches=%d\n", n, time.Since(start).Milliseconds(), net.WANStatus().RelaySwitches)
	})
	mustPlan(t, err)
	elapsed := time.Since(start)
	if cut.IsZero() || r.Status != c.Committed || len(tap.offsets) < 2 || tap.offsets[0] != 0 || tap.offsets[1] < 2*bridge.ChunkSize {
		t.Fatal("missing resumption", r.Status, tap.offsets)
	}
	f, err := s.host.Inbox.OpenCommitted(ctx, who, r.Operation)
	mustPlan(t, err)
	defer f.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, f)
	mustPlan(t, err)
	select {
	case <-plan.done:
	case <-ctx.Done():
		t.Fatal("no plan result")
	}
	v := plan.snapshot()
	digest := fmt.Sprintf("%x", hash.Sum(nil))
	fmt.Printf("WAN RESULT phase=%s dispatch=%d queries=%d takeovers=%d bytes=%d sha256=%s offsets=%v file=%s total=%s\n", v.Phase, audit.sent.Load(), audit.receiptQueries.Load(), len(v.Takeovers), n, digest, tap.offsets, elapsed.Round(time.Millisecond), time.Since(begin).Round(time.Millisecond))
	if v.Phase != "completed" || v.Answer != digest || n != size || audit.sent.Load() != 1 || len(v.Takeovers) != 0 {
		t.Fatal("wrong task or file result", v.Answer)
	}
	verify()
}

type wanPull struct {
	*meshLink
	offsets []int64
}

func (p *wanPull) OpenArtifact(ctx context.Context, o c.StreamOpen, offset int64) (bridge.ArtifactReader, error) {
	p.offsets = append(p.offsets, offset)
	fmt.Println("WAN OPEN", offset)
	reader, err := p.meshLink.OpenArtifact(ctx, o, offset)
	if err == nil {
		w := p.WANStatus()
		fmt.Printf("WAN RESUMED offset=%d switches=%d registrations=%d late=%d\n", offset, w.RelaySwitches, w.Reservations, w.LateRenewals)
	}
	return reader, err
}
