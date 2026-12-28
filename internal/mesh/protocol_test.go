package mesh

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestWireFrameRoundTripAndStrictDecode(t *testing.T) {
	in := wireFrame{Version: 1, RPCID: "r1", Kind: kindSend, Request: &c.Request{
		ProtocolVersion: 1, MessageID: "m1", TaskID: "T1", OperationID: "op1", To: "B/reviewer", From: "A/workstation",
	}}
	var buf bytes.Buffer
	if err := writeFrame(&buf, in); err != nil {
		t.Fatal(err)
	}
	out, err := readFrame(&buf)
	if err != nil || out.RPCID != in.RPCID || out.Kind != in.Kind || out.Request == nil || out.Request.OperationID != "op1" {
		t.Fatalf("roundtrip = %+v, %v", out, err)
	}
	// Unknown fields are rejected in v1 rather than silently ignored.
	var strict bytes.Buffer
	if err := writeFrame(&strict, wireFrame{Version: 1, RPCID: "r1", Kind: kindPing}); err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"version":1,"rpcId":"r1","kind":"ping","unexpected":true}`)
	strict.Reset()
	var head [4]byte
	binary.BigEndian.PutUint32(head[:], uint32(len(payload)))
	strict.Write(head[:])
	strict.Write(payload)
	if _, err := readFrame(&strict); !errors.Is(err, ErrProtocol) {
		t.Fatalf("unknown field error = %v, want ErrProtocol", err)
	}
	// Oversized and zero-length frames are rejected before allocation.
	for _, n := range []uint32{0, maxFrameBytes + 1} {
		binary.BigEndian.PutUint32(head[:], n)
		if _, err := readFrame(bytes.NewReader(head[:])); !errors.Is(err, ErrProtocol) {
			t.Fatalf("length %d error = %v, want ErrProtocol", n, err)
		}
	}
	// A reply carrying the wrong RPC id is treated as a protocol mismatch by rpc.
	var replyBuf bytes.Buffer
	if err := writeReply(&replyBuf, wireReply{Version: 1, RPCID: "other", OK: true}); err != nil {
		t.Fatal(err)
	}
	reply, err := readReply(&replyBuf)
	if err != nil || reply.RPCID != "other" || !reply.OK {
		t.Fatalf("reply roundtrip = %+v, %v", reply, err)
	}
}

func TestStableWireErrorCodesDoNotLeakRawText(t *testing.T) {
	errs := []error{
		c.ErrInvalid, c.ErrUnsupported, c.ErrDenied, c.ErrOffline, c.ErrConflict, c.ErrGap,
		c.ErrNotFound, c.ErrDisabled, context.Canceled, context.DeadlineExceeded,
	}
	for _, err := range errs {
		code := errorCode(err)
		back := errorFromCode(code)
		if back == nil || !errors.Is(back, err) {
			t.Fatalf("code %q did not round-trip (%v -> %v)", code, err, back)
		}
	}
	if code := errorCode(errors.New("secret detail: token=abc")); code != "internal" {
		t.Fatalf("unknown error code = %q, want internal", code)
	}
	remote := errorFromCode("future-code")
	if !errors.Is(remote, ErrRemote) || strings.Contains(remote.Error(), "secret") {
		t.Fatalf("unknown remote error = %v", remote)
	}
	if errorFromCode("") != nil {
		t.Fatal("empty error code should succeed")
	}
}
