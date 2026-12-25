package mesh

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// TestMeshWallClockSoak is the opt-in real-time evidence harness for issue
// #13. Normal test runs skip it. For a real run:
//
//	MESH_SOAK_RUN=1 MESH_SOAK_DURATION=25h10m MESH_SOAK_INTERVAL=10m \
//	MESH_SOAK_REPORT=/absolute/path/report.json go test -count=1 -run '^TestMeshWallClockSoak$' ./internal/mesh
//
// It performs real TLS handshakes (one new connection per query), keeps a
// separate persistent authenticated mux session open for the whole run, and
// records actual certificate rotation, fixed identity continuity and the
// dropped-reply/receipt-dedup counters. It does not use Config.Now fakes.
func TestMeshWallClockSoak(t *testing.T) {
	if os.Getenv("MESH_SOAK_RUN") != "1" {
		t.Skip("wall-clock soak disabled; set MESH_SOAK_RUN=1")
	}
	planned := 25*time.Hour + 10*time.Minute
	if raw := os.Getenv("MESH_SOAK_DURATION"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			t.Fatalf("invalid MESH_SOAK_DURATION: %v", err)
		}
		planned = d
	}
	interval := 10 * time.Minute
	if raw := os.Getenv("MESH_SOAK_INTERVAL"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			t.Fatalf("invalid MESH_SOAK_INTERVAL: %v", err)
		}
		interval = d
	}
	reportPath := os.Getenv("MESH_SOAK_REPORT")
	if reportPath == "" {
		reportPath = filepath.Join(t.TempDir(), "mesh-soak-report.json")
	}

	a, b, fake, lab := pairedEnv(t,
		func(cfg *Config) { cfg.Attempts = 1 },
		func(cfg *Config) {
			cfg.ReplyFault = dropFirstReply(kindSend)
			cfg.MuxHandler = soakMuxHandler
		},
	)
	req := lab.Request
	req.MessageID = "soak-initial-message"
	req.OperationID = "soak-operation-1"
	if err := fake.Allow(lab.Owner, req); err != nil {
		t.Fatal(err)
	}

	start := time.Now().UTC()
	report := &soakReport{
		State: "running", StartedAt: start, PlannedDuration: planned.String(), Interval: interval.String(),
		NodeA: a.identity.Node, NodeB: b.identity.Node, TaskID: lab.Owner.TaskID,
		OperationID: req.OperationID, InitialA: inspectSoakCert(a), InitialB: inspectSoakCert(b),
		PersistentSessionKept: true, IdentityUnchanged: true, PeersUnchanged: true,
	}
	report.InitialKeys = soakPeerKeys(a) + "|" + soakPeerKeys(b)
	report.FinalA, report.FinalB = report.InitialA, report.InitialB
	fail := func(format string, args ...any) {
		report.State = "failed"
		report.Failure = fmt.Sprintf(format, args...)
		report.UpdatedAt = time.Now().UTC()
		report.ElapsedSeconds = time.Since(start).Seconds()
		report.FinalA, report.FinalB = inspectSoakCert(a), inspectSoakCert(b)
		report.FinalKeys = soakPeerKeys(a) + "|" + soakPeerKeys(b)
		_ = writeSoakReport(reportPath, report)
		t.Fatalf("%s", report.Failure)
	}
	write := func(state string) {
		report.State = state
		report.UpdatedAt = time.Now().UTC()
		report.ElapsedSeconds = time.Since(start).Seconds()
		report.FinalA, report.FinalB = inspectSoakCert(a), inspectSoakCert(b)
		report.FinalKeys = soakPeerKeys(a) + "|" + soakPeerKeys(b)
		if err := writeSoakReport(reportPath, report); err != nil {
			t.Fatalf("write soak report: %v", err)
		}
	}
	write("running")

	// One real request is delivered and committed, its reply is deliberately
	// lost, and every subsequent probe only queries the original operation.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	if _, err := a.Send(ctx, lab.Owner, req); !errors.Is(err, c.ErrOffline) {
		cancel()
		fail("initial dropped-reply Send error = %v, want ErrOffline", err)
	}
	first, err := a.Query(ctx, lab.Owner, req.Operation())
	cancel()
	if err != nil || first.Status != c.Committed || first.Operation != req.Operation() {
		fail("initial Query = %+v, err=%v", first, err)
	}
	if writes, receipts := fake.Counts(); writes != 1 || receipts != 1 {
		fail("initial executor counts = %d/%d, want 1/1", writes, receipts)
	}
	report.InitialReceipt = first
	report.Writes, report.Receipts = 1, 1

	persistent, err := a.DialMux(context.Background(), b.identity.Node)
	if err != nil {
		fail("DialMux persistent session: %v", err)
	}
	defer persistent.Close()
	report.PersistentOpenedAt = time.Now().UTC()
	write("running")

	lastPersistAlive := true
	runProbe := func(index int) {
		select {
		case <-persistent.Done():
			lastPersistAlive = false
			fail("persistent mux session ended at probe %d: %v", index, persistent.Err())
		default:
		}
		report.PersistentSessionKept = report.PersistentSessionKept && lastPersistAlive
		probe := soakProbe{At: time.Now().UTC(), Index: index, PersistentAlive: lastPersistAlive}
		probe.ElapsedSeconds = probe.At.Sub(start).Seconds()

		hbCtx, hbCancel := context.WithTimeout(context.Background(), 10*time.Second)
		hbStart := time.Now()
		hbErr := soakHeartbeat(hbCtx, persistent, a.identity.Node, b.identity.Node, index)
		hbCancel()
		probe.HeartbeatMillis = time.Since(hbStart).Milliseconds()
		if hbErr != nil {
			fail("probe %d persistent heartbeat failed: %v", index, hbErr)
		}
		report.Heartbeats++

		qCtx, qCancel := context.WithTimeout(context.Background(), 30*time.Second)
		qStart := time.Now()
		got, qErr := a.Query(qCtx, lab.Owner, req.Operation())
		qCancel()
		probe.QueryMillis = time.Since(qStart).Milliseconds()
		probe.QueryOK = qErr == nil && got.Status == c.Committed && got.Operation == req.Operation()
		probe.Receipt = got
		if !probe.QueryOK {
			fail("probe %d Query error = %v, receipt = %+v", index, qErr, got)
		}
		report.Queries++
		probe.CertA, probe.CertB = inspectSoakCert(a), inspectSoakCert(b)
		probe.Writes, probe.Receipts = fake.Counts()
		if probe.Writes != 1 || probe.Receipts != 1 {
			fail("probe %d executor counts = %d/%d, want 1/1", index, probe.Writes, probe.Receipts)
		}
		report.Writes, report.Receipts = probe.Writes, probe.Receipts
		t.Logf("soak probe=%d elapsed=%.3fs hb=%dms query=%dms certRotations=%d/%d writes/receipts=%d/%d",
			index, probe.ElapsedSeconds, probe.HeartbeatMillis, probe.QueryMillis,
			probe.CertA.Rotations, probe.CertB.Rotations, probe.Writes, probe.Receipts)
		report.Probes = append(report.Probes, probe)
		report.RenewalObserved = report.FinalA.Rotations > report.InitialA.Rotations || report.FinalB.Rotations > report.InitialB.Rotations ||
			probe.CertA.Rotations > report.InitialA.Rotations || probe.CertB.Rotations > report.InitialB.Rotations
		report.IdentityUnchanged = report.InitialA.IdentityFingerprint == probe.CertA.IdentityFingerprint &&
			report.InitialB.IdentityFingerprint == probe.CertB.IdentityFingerprint
		report.PeersUnchanged = soakPeerKeys(a)+"|"+soakPeerKeys(b) == report.InitialKeys
		if !report.IdentityUnchanged || !report.PeersUnchanged {
			fail("probe %d identity/trust continuity changed", index)
		}
		write("running")
	}

	// Exercise the persistent session immediately, then at each interval.
	runProbe(0)
	for index := 1; ; index++ {
		remaining := time.Until(start.Add(planned))
		if remaining <= 0 {
			break
		}
		wait := interval
		if remaining < wait {
			wait = remaining
		}
		timer := time.NewTimer(wait)
		<-timer.C
		if time.Since(start) < planned {
			// Wake slightly before the deadline due to timer granularity; run
			// this probe and loop to wait for the remainder if necessary.
		}
		runProbe(index)
	}

	report.ElapsedSeconds = time.Since(start).Seconds()
	report.FinalA, report.FinalB = inspectSoakCert(a), inspectSoakCert(b)
	report.FinalKeys = soakPeerKeys(a) + "|" + soakPeerKeys(b)
	report.Writes, report.Receipts = fake.Counts()
	report.FinalReceipt = report.Probes[len(report.Probes)-1].Receipt
	report.IdentityUnchanged = report.InitialA.IdentityFingerprint == report.FinalA.IdentityFingerprint &&
		report.InitialB.IdentityFingerprint == report.FinalB.IdentityFingerprint
	report.PeersUnchanged = report.FinalKeys == report.InitialKeys
	report.RenewalObserved = report.FinalA.Rotations > report.InitialA.Rotations || report.FinalB.Rotations > report.InitialB.Rotations
	report.PersistentSessionKept = report.PersistentSessionKept && lastPersistAlive
	select {
	case <-persistent.Done():
		report.PersistentSessionKept = false
	default:
	}
	if !report.IdentityUnchanged || !report.PeersUnchanged {
		fail("final identity/trust continuity changed")
	}
	if !report.PersistentSessionKept {
		fail("persistent mux session did not survive the full soak")
	}
	if report.Writes != 1 || report.Receipts != 1 {
		fail("final counts = %d/%d, want 1/1", report.Writes, report.Receipts)
	}
	if report.ElapsedSeconds < planned.Seconds()-interval.Seconds() {
		fail("elapsed %.3fs shorter than planned %s", report.ElapsedSeconds, planned)
	}
	if planned >= 25*time.Hour {
		if !report.RenewalObserved || report.FinalA.Rotations <= report.InitialA.Rotations || report.FinalB.Rotations <= report.InitialB.Rotations {
			fail("25h soak completed without observing real certificate rotation on both nodes")
		}
	}
	write("passed")
	t.Logf("soak passed: elapsed=%.3fs rotations=%d→%d / %d→%d queries=%d heartbeats=%d renewal=%v",
		report.ElapsedSeconds,
		report.InitialA.Rotations, report.FinalA.Rotations, report.InitialB.Rotations, report.FinalB.Rotations,
		report.Queries, report.Heartbeats, report.RenewalObserved)
}

func soakMuxHandler(sess *Session) {
	ctx := context.Background()
	for {
		st, err := sess.Accept(ctx)
		if err != nil {
			return
		}
		go func(st *Stream) {
			for {
				if _, err := st.Recv(ctx); err != nil {
					_ = st.Close()
					return
				}
			}
		}(st)
	}
}

func soakHeartbeat(ctx context.Context, sess *Session, from, to string, index int) error {
	o := muxControlOpen(fmt.Sprintf("soak-hb-%d", index), from, to, "T-soak", time.Now().Add(time.Hour).UTC())
	st, err := sess.OpenStream(ctx, o)
	if err != nil {
		return err
	}
	if err := st.Send(ctx, []byte(fmt.Sprintf("heartbeat-%d", index))); err != nil {
		st.Reset("heartbeat")
		return err
	}
	return st.Close()
}

type soakCert struct {
	Serial              string    `json:"serial,omitempty"`
	NotBefore           time.Time `json:"notBefore,omitempty"`
	NotAfter            time.Time `json:"notAfter,omitempty"`
	Rotations           int       `json:"rotations"`
	IdentityFingerprint string    `json:"identityFingerprint"`
	IdentityKeyHex      string    `json:"identityKeyHex"`
}

func inspectSoakCert(n *Node) soakCert {
	n.certMu.Lock()
	defer n.certMu.Unlock()
	out := soakCert{
		Rotations: n.certRotations, IdentityFingerprint: Fingerprint(n.identity.PublicKey),
		IdentityKeyHex: hex.EncodeToString(n.identity.PublicKey),
	}
	if n.cert.Leaf != nil {
		out.Serial = n.cert.Leaf.SerialNumber.String()
		out.NotBefore = n.cert.Leaf.NotBefore.UTC()
		out.NotAfter = n.cert.Leaf.NotAfter.UTC()
	}
	return out
}

func soakPeerKeys(n *Node) string {
	var buf []byte
	for _, p := range n.TrustedPeers() {
		buf = append(buf, []byte(p.Node+"="+hex.EncodeToString(p.PublicKey)+";")...)
	}
	return string(buf)
}

type soakProbe struct {
	At              time.Time `json:"at"`
	Index           int       `json:"index"`
	ElapsedSeconds  float64   `json:"elapsedSeconds"`
	PersistentAlive bool      `json:"persistentAlive"`
	HeartbeatMillis int64     `json:"heartbeatMillis"`
	QueryMillis     int64     `json:"queryMillis"`
	QueryOK         bool      `json:"queryOK"`
	Receipt         c.Receipt `json:"receipt"`
	CertA           soakCert  `json:"certA"`
	CertB           soakCert  `json:"certB"`
	Writes          int       `json:"writes"`
	Receipts        int       `json:"receipts"`
}

type soakReport struct {
	State                 string      `json:"state"`
	StartedAt             time.Time   `json:"startedAt"`
	UpdatedAt             time.Time   `json:"updatedAt"`
	ElapsedSeconds        float64     `json:"elapsedSeconds"`
	PlannedDuration       string      `json:"plannedDuration"`
	Interval              string      `json:"interval"`
	NodeA                 string      `json:"nodeA"`
	NodeB                 string      `json:"nodeB"`
	TaskID                string      `json:"taskId"`
	OperationID           string      `json:"operationId"`
	InitialReceipt        c.Receipt   `json:"initialReceipt"`
	FinalReceipt          c.Receipt   `json:"finalReceipt"`
	InitialA              soakCert    `json:"initialCertA"`
	InitialB              soakCert    `json:"initialCertB"`
	FinalA                soakCert    `json:"finalCertA"`
	FinalB                soakCert    `json:"finalCertB"`
	InitialKeys           string      `json:"initialPeerKeys"`
	FinalKeys             string      `json:"finalPeerKeys"`
	PersistentOpenedAt    time.Time   `json:"persistentOpenedAt"`
	PersistentSessionKept bool        `json:"persistentSessionKept"`
	RenewalObserved       bool        `json:"renewalObserved"`
	IdentityUnchanged     bool        `json:"identityUnchanged"`
	PeersUnchanged        bool        `json:"peersUnchanged"`
	Heartbeats            int         `json:"heartbeats"`
	Queries               int         `json:"queries"`
	Writes                int         `json:"writes"`
	Receipts              int         `json:"receipts"`
	Probes                []soakProbe `json:"probes"`
	Failure               string      `json:"failure,omitempty"`
}

func writeSoakReport(path string, report *soakReport) error {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
