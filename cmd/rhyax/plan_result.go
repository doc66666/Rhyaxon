package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/workspace"
	"strings"
	"time"
)

func (s *station) controlTurn(ctx context.Context, original c.Request, kind string, offset int) (c.Receipt, error) {
	r := original
	r.CapabilityVersion = 1
	r.MessageID, r.OperationID, r.Capability = rand.Text(), bridge.PlanPrefix+rand.Text(), kind
	r.Arguments, _ = json.Marshal(bridge.TurnRef{Operation: original.OperationID, Offset: offset})
	r.ExpiresAt = time.Now().Add(s.admissionWindow(r.To))
	call, cancel := context.WithTimeout(ctx, s.directoryWait(r.To))
	defer cancel()
	ack, err := s.sendPlan(call, s.host.OwnerFor(r.TaskID), r)
	if err != nil {
		return c.Receipt{}, err
	}
	if ack.Operation != r.Operation() || ack.TaskID != r.TaskID || ack.Status != c.Committed {
		return c.Receipt{}, c.ErrInvalid
	}
	return ack, nil
}
func (s *station) readTurn(ctx context.Context, r c.Request, info bridge.WorkResult, inline string) (string, error) {
	if info.Bytes == 0 && info.Digest == "" {
		return inline, nil
	}
	if info.Bytes <= bridge.TextChunk || info.Bytes > workspace.AssetLimit || len(info.Digest) != 64 || inline != "" {
		return "", c.ErrInvalid
	}
	var out strings.Builder
	for out.Len() < info.Bytes {
		part, err := s.controlTurn(ctx, r, bridge.ResultCapability, out.Len())
		if err != nil {
			return "", err
		}
		var raw []byte
		if part.Result == nil || json.Unmarshal(part.Result.Data, &raw) != nil || len(raw) != min(bridge.TextChunk, info.Bytes-out.Len()) {
			return "", c.ErrInvalid
		}
		out.Write(raw)
	}
	if projectDigest(out.String()) != info.Digest {
		return "", c.ErrInvalid
	}
	return out.String(), nil
}
