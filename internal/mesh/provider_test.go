package mesh

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ct "github.com/doc66666/Rhyaxon/internal/contracts/contracttest"
)

func pairedEnv(t *testing.T, tuneA, tuneB func(*Config)) (*Node, *Node, *ct.Executor, ct.Lab) {
	t.Helper()
	lab := ct.Load(t)
	fake := ct.NewExecutor(lab.Clock)
	b := newTestNode(t, filepath.Join(t.TempDir(), "b"), lab.Request.To, "B", fake, tuneB)
	a := newTestNode(t, filepath.Join(t.TempDir(), "a"), lab.Owner.Node, lab.Owner.Subject, nil, tuneA)
	pairTestNodes(t, a, b)
	return a, b, fake, lab
}

func TestProviderListsOnlyLocalOwnerAndReportsObservedRoute(t *testing.T) {
	a, b, _, lab := pairedEnv(t, nil, nil)
	provider := a.Provider()
	caps, err := provider.List(context.Background(), lab.Owner)
	if err != nil || len(caps) != 1 {
		t.Fatalf("List = %+v, %v", caps, err)
	}
	got := caps[0]
	if got.Name != "mesh.peers" || got.Provider != "mesh" || got.Version != 1 || got.Kind != "read" || got.Scope != "member" || !got.Online {
		t.Fatalf("unexpected capability: %+v", got)
	}
	// A non-owner audience gets no directory entry and no error.
	stranger := lab.Owner
	stranger.Audience = "peer"
	if caps, err := provider.List(context.Background(), stranger); err != nil || len(caps) != 0 {
		t.Fatalf("non-owner List = %+v, %v", caps, err)
	}
	if _, err := provider.Invoke(context.Background(), stranger, peersRequest(lab.Owner, a.now().Add(time.Minute))); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("non-owner Invoke error = %v, want ErrDenied", err)
	}

	req := peersRequest(lab.Owner, a.now().Add(time.Minute))
	result, err := provider.Invoke(context.Background(), lab.Owner, req)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	var peers []c.VisiblePeer
	if err := json.Unmarshal(result.Data, &peers); err != nil {
		t.Fatal(err)
	}
	want := []c.VisiblePeer{{Node: "B/reviewer", Online: true, Route: "direct"}}
	if !reflect.DeepEqual(peers, want) {
		t.Fatalf("peers = %+v, want %+v", peers, want)
	}
	if len(result.Sources) != 0 || result.Artifact != nil {
		t.Fatalf("peers result leaked extra fields: %+v", result)
	}
	// Closing B makes the next observation offline; no relay is claimed.
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	result, err = provider.Invoke(context.Background(), lab.Owner, req)
	if err != nil {
		t.Fatalf("Invoke offline: %v", err)
	}
	if err := json.Unmarshal(result.Data, &peers); err != nil {
		t.Fatal(err)
	}
	want = []c.VisiblePeer{{Node: "B/reviewer", Online: false, Route: "offline"}}
	if !reflect.DeepEqual(peers, want) {
		t.Fatalf("offline peers = %+v, want %+v", peers, want)
	}
}

func TestProviderRejectsBadRequestsAndUnpairedPeersStayInvisible(t *testing.T) {
	a, _, _, lab := pairedEnv(t, nil, nil)
	provider := a.Provider()
	req := peersRequest(lab.Owner, a.now().Add(time.Minute))

	bad := req
	bad.CapabilityVersion = 2
	if _, err := provider.Invoke(context.Background(), lab.Owner, bad); !errors.Is(err, c.ErrUnsupported) {
		t.Fatalf("bad version error = %v, want ErrUnsupported", err)
	}
	bad = req
	bad.ProtocolVersion = 99
	if _, err := provider.Invoke(context.Background(), lab.Owner, bad); !errors.Is(err, c.ErrUnsupported) {
		t.Fatalf("bad protocol error = %v, want ErrUnsupported", err)
	}
	bad = req
	bad.From = "B/reviewer"
	if _, err := provider.Invoke(context.Background(), lab.Owner, bad); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("wrong caller error = %v, want ErrDenied", err)
	}
	bad = req
	bad.Arguments = []byte(`{"path":"/etc/passwd"}`)
	if _, err := provider.Invoke(context.Background(), lab.Owner, bad); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("unexpected args error = %v, want ErrInvalid", err)
	}
	bad = req
	bad.ExpiresAt = a.now().Add(-time.Second)
	if _, err := provider.Invoke(context.Background(), lab.Owner, bad); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("expired read error = %v, want ErrDenied", err)
	}
	bad = req
	bad.MessageID = ""
	if _, err := provider.Invoke(context.Background(), lab.Owner, bad); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("missing message id error = %v, want ErrInvalid", err)
	}

	// A separate node on the same loopback interface has no trust relationship
	// and therefore sees no directory entries, even though it can listen too.
	stranger := newTestNode(t, filepath.Join(t.TempDir(), "stranger"), "C/stranger", "C", nil, nil)
	cp := c.Principal{Subject: "C", Node: "C/stranger", TaskID: "T99", Audience: "owner"}
	result, err := stranger.Provider().Invoke(context.Background(), cp, peersRequest(cp, stranger.now().Add(time.Minute)))
	if err != nil {
		t.Fatalf("stranger local invoke: %v", err)
	}
	var visible []c.VisiblePeer
	if err := json.Unmarshal(result.Data, &visible); err != nil {
		t.Fatal(err)
	}
	if len(visible) != 0 {
		t.Fatalf("stranger saw peers: %+v", visible)
	}
	if len(stranger.TrustedPeers()) != 0 {
		t.Fatal("stranger unexpectedly trusts a peer")
	}
}
