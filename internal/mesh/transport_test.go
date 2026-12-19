package mesh

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ct "github.com/doc66666/Rhyaxon/internal/contracts/contracttest"
)

var errDroppedReply = errors.New("injected: reply dropped after handling")

func dropFirstReply(kind string) func(string) error {
	var dropped atomic.Bool
	return func(got string) error {
		if got == kind && dropped.CompareAndSwap(false, true) {
			return errDroppedReply
		}
		return nil
	}
}

func TestSendAuthenticatesPeerAndIsIdempotentByOperation(t *testing.T) {
	a, _, fake, lab := pairedEnv(t, nil, nil)
	if err := fake.Allow(lab.Owner, lab.Request); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	first, err := a.Send(ctx, lab.Owner, lab.Request)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if first.Status != c.Committed || first.TaskID != "T07" || first.Operation != lab.Request.Operation() {
		t.Fatalf("unexpected receipt: %+v", first)
	}
	// Concurrent transport retries with the same logical operation must not
	// create additional writes; the injected executor owns that guarantee.
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := a.Send(ctx, lab.Owner, lab.Request)
			if err != nil || got.Status != c.Committed || got.Operation != lab.Request.Operation() {
				t.Errorf("retry got %+v err=%v", got, err)
			}
		}()
	}
	wg.Wait()
	if writes, receipts := fake.Counts(); writes != 1 || receipts != 1 {
		t.Fatalf("writes=%d receipts=%d, want 1/1", writes, receipts)
	}
	got, err := a.Query(ctx, lab.Owner, lab.Request.Operation())
	if err != nil || got.Status != c.Committed || got.TaskID != "T07" {
		t.Fatalf("Query: %+v %v", got, err)
	}
	// Reusing the same operation id with a changed action is not idempotent.
	changed := lab.Request
	changed.PlanVersion++
	got, err = a.Send(ctx, lab.Owner, changed)
	if err != nil || got.Status != c.Denied {
		t.Fatalf("changed request: %+v %v", got, err)
	}
	if writes, receipts := fake.Counts(); writes != 1 || receipts != 1 {
		t.Fatalf("changed request executed again: %d/%d", writes, receipts)
	}
}

func TestConcurrentIndependentTasksDoNotCollapse(t *testing.T) {
	a, _, fake, lab := pairedEnv(t, nil, nil)
	aReq := lab.Request
	bReq := lab.Request
	bReq.OperationID, bReq.TaskID, bReq.MessageID, bReq.GrantRef = "op-08", "T08", "m-02", "grant-08"
	pB := lab.Owner
	pB.TaskID = "T08"
	if err := fake.Allow(lab.Owner, aReq); err != nil {
		t.Fatal(err)
	}
	if err := fake.Allow(pB, bReq); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, item := range []struct {
		p c.Principal
		r c.Request
	}{{lab.Owner, aReq}, {pB, bReq}} {
		for range 12 {
			wg.Add(1)
			go func(p c.Principal, r c.Request) {
				defer wg.Done()
				got, err := a.Send(context.Background(), p, r)
				if err != nil || got.Status != c.Committed || got.TaskID != r.TaskID || got.Operation != r.Operation() {
					t.Errorf("task %s got %+v err=%v", r.TaskID, got, err)
				}
			}(item.p, item.r)
		}
	}
	wg.Wait()
	if writes, receipts := fake.Counts(); writes != 2 || receipts != 2 {
		t.Fatalf("writes=%d receipts=%d, want 2/2", writes, receipts)
	}
	// T07 must not be able to read T08's operation.
	got, err := a.Query(context.Background(), lab.Owner, bReq.Operation())
	if err != nil || got.Status != c.Denied {
		t.Fatalf("cross-task query: %+v %v", got, err)
	}
	if writes, receipts := fake.Counts(); writes != 2 || receipts != 2 {
		t.Fatalf("lookups changed counts: %d/%d", writes, receipts)
	}
}

func TestDroppedReplyNeverCausesBlindResend(t *testing.T) {
	for _, tc := range []struct {
		name     string
		attempts int
		wantErr  bool
	}{
		{name: "single attempt then query", attempts: 1, wantErr: true},
		{name: "bounded automatic resend", attempts: 2, wantErr: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _, fake, lab := pairedEnv(t,
				func(cfg *Config) { cfg.Attempts = tc.attempts; cfg.RetryDelay = time.Millisecond },
				func(cfg *Config) { cfg.ReplyFault = dropFirstReply(kindSend) })
			if err := fake.Allow(lab.Owner, lab.Request); err != nil {
				t.Fatal(err)
			}
			got, err := a.Send(context.Background(), lab.Owner, lab.Request)
			if tc.wantErr {
				if !errors.Is(err, c.ErrOffline) {
					t.Fatalf("Send error = %v, want ErrOffline after lost reply", err)
				}
			} else if err != nil || got.Status != c.Committed {
				t.Fatalf("resend got %+v err=%v", got, err)
			}
			if writes, receipts := fake.Counts(); writes != 1 || receipts != 1 {
				t.Fatalf("after dropped reply writes=%d receipts=%d, want 1/1", writes, receipts)
			}
			// The acknowledgement was lost, not the write. Query recovers it.
			got, err = a.Query(context.Background(), lab.Owner, lab.Request.Operation())
			if err != nil || got.Status != c.Committed || got.TaskID != "T07" {
				t.Fatalf("Query: %+v %v", got, err)
			}
			// Explicitly resending the same logical request is also idempotent.
			got, err = a.Send(context.Background(), lab.Owner, lab.Request)
			if err != nil || got.Status != c.Committed {
				t.Fatalf("explicit resend: %+v %v", got, err)
			}
			if writes, receipts := fake.Counts(); writes != 1 || receipts != 1 {
				t.Fatalf("recovery caused extra writes: %d/%d", writes, receipts)
			}
		})
	}
}

func TestReceiptStatusesArePreserved(t *testing.T) {
	for _, tc := range []struct {
		name        string
		prepare     func(*ct.Executor, ct.Lab) c.Request
		want        c.Status
		wantWrites  int
		wantReceipt int
	}{
		{
			name: "F1 committed",
			prepare: func(f *ct.Executor, l ct.Lab) c.Request {
				if err := f.Allow(l.Owner, l.Request); err != nil {
					panic(err)
				}
				return l.Request
			},
			want: c.Committed, wantWrites: 1, wantReceipt: 1,
		},
		{
			name: "F2 uncertain",
			prepare: func(f *ct.Executor, l ct.Lab) c.Request {
				if err := f.Allow(l.Owner, l.Request); err != nil {
					panic(err)
				}
				f.StopNextAt(c.Uncertain)
				return l.Request
			},
			want: c.Uncertain, wantWrites: 1, wantReceipt: 0,
		},
		{
			name: "F3 revoked",
			prepare: func(f *ct.Executor, l ct.Lab) c.Request {
				if err := f.Allow(l.Owner, l.Request); err != nil {
					panic(err)
				}
				f.Revoke(l.Request.GrantRef)
				return l.Request
			},
			want: c.Denied,
		},
		{
			name: "F4 artifact changed",
			prepare: func(f *ct.Executor, l ct.Lab) c.Request {
				if err := f.Allow(l.Owner, l.Request); err != nil {
					panic(err)
				}
				r := l.Request
				artifact := *r.Artifact
				artifact.Ref = "other"
				r.Artifact = &artifact
				return r
			},
			want: c.Denied,
		},
		{
			name: "F5 expired",
			prepare: func(f *ct.Executor, l ct.Lab) c.Request {
				if err := f.Allow(l.Owner, l.Request); err != nil {
					panic(err)
				}
				f.Advance(301 * time.Second)
				return l.Request
			},
			want: c.Expired,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _, fake, lab := pairedEnv(t, nil, nil)
			req := tc.prepare(fake, lab)
			got, err := a.Send(context.Background(), lab.Owner, req)
			if err != nil || got.Status != tc.want {
				t.Fatalf("Send: %+v %v, want status %s", got, err, tc.want)
			}
			if writes, receipts := fake.Counts(); writes != tc.wantWrites || receipts != tc.wantReceipt {
				t.Fatalf("counts = %d/%d, want %d/%d", writes, receipts, tc.wantWrites, tc.wantReceipt)
			}
			if tc.want == c.Uncertain {
				got, err = a.Query(context.Background(), lab.Owner, req.Operation())
				if err != nil || got.Status != c.Uncertain {
					t.Fatalf("uncertain lookup: %+v %v", got, err)
				}
				if writes, receipts := fake.Counts(); writes != 1 || receipts != 0 {
					t.Fatalf("uncertain lookup changed counts: %d/%d", writes, receipts)
				}
			}
		})
	}
}

func TestStrangerAndForgedEnvelopeCannotReachExecutor(t *testing.T) {
	a, _, fake, lab := pairedEnv(t, nil, nil)
	if err := fake.Allow(lab.Owner, lab.Request); err != nil {
		t.Fatal(err)
	}
	stranger := newTestNode(t, filepath.Join(t.TempDir(), "stranger"), "C/stranger", "C", nil, nil)
	pC := c.Principal{Subject: "C", Node: "C/stranger", TaskID: "T99", Audience: "owner"}
	rC := lab.Request
	rC.From = "C/stranger"
	rC.TaskID = "T99"
	// Outgoing calls to an unpaired node are refused before any socket opens.
	if _, err := stranger.Send(context.Background(), pC, rC); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("unpaired Send error = %v, want ErrDenied", err)
	}
	// A stranger that dials the receiver directly gets no executor access:
	// the TLS key is not pinned in B's trust store, so B closes the channel.
	raw, err := net.DialTimeout("tcp", a.TrustedPeers()[0].Addresses[0], time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(2 * time.Second))
	strangerCert, err := stranger.currentCertificate()
	if err != nil {
		t.Fatal(err)
	}
	tlsConn := tls.Client(raw, clientTLSConfig(strangerCert))
	if err := tlsConn.Handshake(); err == nil {
		_ = writeFrame(tlsConn, wireFrame{Version: uint32(c.Version), RPCID: "stranger-rpc", Kind: kindSend, Request: &rC})
		if reply, err := readReply(tlsConn); err == nil {
			t.Fatalf("stranger received reply: %+v", reply)
		}
	}
	// Even an authenticated trusted client cannot change From inside JSON.
	target, _ := a.trust.get(lab.Request.To)
	forged := lab.Request
	forged.From = "C/stranger"
	reply, err := a.attemptRPC(context.Background(), target, wireFrame{
		Version: uint32(c.Version), RPCID: "forged-rpc", Kind: kindSend, Request: &forged,
	})
	if err != nil {
		t.Fatalf("trusted forged attempt transport error: %v", err)
	}
	if reply.OK || reply.Error != "denied" {
		t.Fatalf("forged From reply = %+v, want denied", reply)
	}
	if writes, receipts := fake.Counts(); writes != 0 || receipts != 0 {
		t.Fatalf("untrusted/forged traffic reached executor: %d/%d", writes, receipts)
	}
}

func TestPinnedServerKeyRejectsRogueListener(t *testing.T) {
	a, _, fake, lab := pairedEnv(t, nil, nil)
	rogue := newTestNode(t, filepath.Join(t.TempDir(), "rogue"), "C/rogue", "C", nil, nil)
	peer := a.TrustedPeers()[0]
	// Advertise the rogue listener under B's pinned name/key: dialing must fail
	// because the certificate key is not the pinned B key.
	peer.Addresses = []string{rogue.Addr()}
	if err := a.trust.put(peer); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Send(context.Background(), lab.Owner, lab.Request); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("rogue server Send error = %v, want ErrDenied", err)
	}
	if writes, receipts := fake.Counts(); writes != 0 || receipts != 0 {
		t.Fatalf("rogue path executed: %d/%d", writes, receipts)
	}
}

func TestOfferUsesAuthenticatedPrincipalAndNeverCreatesGrant(t *testing.T) {
	var gotPrincipal c.Principal
	var gotOffer c.Offer
	a, _, fake, lab := pairedEnv(t, nil, func(cfg *Config) {
		cfg.OfferPolicy = OfferPolicyFunc(func(_ context.Context, p c.Principal, offer c.Offer) (c.Terms, error) {
			gotPrincipal, gotOffer = p, offer
			if offer.Capability != "artifact.import" || offer.Scope != "one-log-review" {
				return c.Terms{Willing: false}, nil
			}
			return c.Terms{Willing: true, Scope: offer.Scope}, nil
		})
	})
	offer := c.Offer{
		To:         lab.Request.To,
		Capability: "artifact.import",
		Scope:      "one-log-review",
		ExpiresAt:  a.now().Add(time.Minute),
	}
	terms, err := a.Offer(context.Background(), lab.Owner, offer)
	if err != nil || !terms.Willing || terms.Scope != offer.Scope {
		t.Fatalf("Offer = %+v, %v", terms, err)
	}
	want := c.Principal{Subject: "A", Node: "A/workstation", Audience: "owner"}
	if gotPrincipal != want || gotOffer.Scope != offer.Scope {
		t.Fatalf("policy saw principal=%+v offer=%+v", gotPrincipal, gotOffer)
	}
	offer.Scope = "not-allowed"
	terms, err = a.Offer(context.Background(), lab.Owner, offer)
	if err != nil || terms.Willing {
		t.Fatalf("unexpected willingness: %+v %v", terms, err)
	}
	if writes, receipts := fake.Counts(); writes != 0 || receipts != 0 {
		t.Fatalf("offer executed writes: %d/%d", writes, receipts)
	}
	offer.ExpiresAt = a.now().Add(-time.Second)
	if _, err := a.Offer(context.Background(), lab.Owner, offer); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("expired offer error = %v, want ErrInvalid", err)
	}
}

func TestReceiverWithoutExecutorIsDisabled(t *testing.T) {
	a := newTestNode(t, filepath.Join(t.TempDir(), "a"), "A/workstation", "A", nil, nil)
	b := newTestNode(t, filepath.Join(t.TempDir(), "b"), "B/reviewer", "B", nil, nil)
	pairTestNodes(t, a, b)
	lab := ct.Load(t)
	if _, err := a.Send(context.Background(), lab.Owner, lab.Request); !errors.Is(err, c.ErrDisabled) {
		t.Fatalf("Send without executor error = %v, want ErrDisabled", err)
	}
	if _, err := a.Query(context.Background(), lab.Owner, lab.Request.Operation()); !errors.Is(err, c.ErrDisabled) {
		t.Fatalf("Query without executor error = %v, want ErrDisabled", err)
	}
}

func TestInvalidLocalSendIsRejectedBeforeDial(t *testing.T) {
	a := newTestNode(t, filepath.Join(t.TempDir(), "a"), "A/workstation", "A", nil, nil)
	lab := ct.Load(t)
	ctx := context.Background()
	if _, err := a.Send(ctx, lab.Owner, lab.Request); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("unpaired target error = %v, want ErrDenied", err)
	}
	p := lab.Owner
	p.Audience = ""
	if _, err := a.Send(ctx, p, lab.Request); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("missing local audience error = %v, want ErrDenied", err)
	}
	if _, err := a.Offer(ctx, lab.Owner, c.Offer{}); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("empty offer error = %v, want ErrInvalid", err)
	}
	bad := lab.Request
	bad.ProtocolVersion = 2
	if _, err := a.Send(ctx, lab.Owner, bad); !errors.Is(err, c.ErrUnsupported) {
		t.Fatalf("bad protocol error = %v, want ErrUnsupported", err)
	}
}
