package mesh

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const (
	maxFrameBytes = 1 << 20

	kindOffer = "offer"
	kindSend  = "send"
	kindQuery = "query"
	kindPing  = "ping"
)

var (
	// ErrProtocol means a peer sent a malformed, oversized, or mismatched frame.
	ErrProtocol = errors.New("mesh protocol error")
	// ErrRemote is returned for a handler failure with no stable contract code.
	ErrRemote = errors.New("remote mesh handler failed")
)

// wireFrame is the v1 mesh RPC envelope. Only the authenticated peer is
// trusted for identity; From/To/TaskID fields inside the body are claims that
// the receiver checks against that peer and its injected executor.
type wireFrame struct {
	Version   uint32       `json:"version"`
	RPCID     string       `json:"rpcId"`
	Kind      string       `json:"kind"`
	TaskID    string       `json:"taskId,omitempty"`
	Offer     *c.Offer     `json:"offer,omitempty"`
	Request   *c.Request   `json:"request,omitempty"`
	Operation *c.Operation `json:"operation,omitempty"`
}

type wireReply struct {
	Version uint32     `json:"version"`
	RPCID   string     `json:"rpcId"`
	OK      bool       `json:"ok"`
	Error   string     `json:"error,omitempty"`
	Terms   *c.Terms   `json:"terms,omitempty"`
	Receipt *c.Receipt `json:"receipt,omitempty"`
}

func writeFrame(w io.Writer, frame wireFrame) error {
	data, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	if len(data) == 0 || len(data) > maxFrameBytes {
		return fmt.Errorf("%w: frame too large", ErrProtocol)
	}
	var head [4]byte
	binary.BigEndian.PutUint32(head[:], uint32(len(data)))
	if _, err := w.Write(head[:]); err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func readFrame(r io.Reader) (wireFrame, error) {
	var out wireFrame
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return out, err
	}
	n := binary.BigEndian.Uint32(head[:])
	if n == 0 || n > maxFrameBytes {
		return out, fmt.Errorf("%w: invalid frame length", ErrProtocol)
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return out, err
	}
	if err := decodeStrict(data, &out); err != nil {
		return out, fmt.Errorf("%w: invalid frame JSON", ErrProtocol)
	}
	return out, nil
}

func writeReply(w io.Writer, reply wireReply) error {
	data, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	if len(data) == 0 || len(data) > maxFrameBytes {
		return fmt.Errorf("%w: reply too large", ErrProtocol)
	}
	var head [4]byte
	binary.BigEndian.PutUint32(head[:], uint32(len(data)))
	if _, err := w.Write(head[:]); err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func readReply(r io.Reader) (wireReply, error) {
	var out wireReply
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return out, err
	}
	n := binary.BigEndian.Uint32(head[:])
	if n == 0 || n > maxFrameBytes {
		return out, fmt.Errorf("%w: invalid reply length", ErrProtocol)
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return out, err
	}
	if err := decodeStrict(data, &out); err != nil {
		return out, fmt.Errorf("%w: invalid reply JSON", ErrProtocol)
	}
	return out, nil
}

func errorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, c.ErrInvalid):
		return "invalid"
	case errors.Is(err, c.ErrUnsupported):
		return "unsupported"
	case errors.Is(err, c.ErrDenied):
		return "denied"
	case errors.Is(err, c.ErrOffline):
		return "offline"
	case errors.Is(err, c.ErrConflict):
		return "conflict"
	case errors.Is(err, c.ErrGap):
		return "gap"
	case errors.Is(err, c.ErrNotFound):
		return "not_found"
	case errors.Is(err, c.ErrDisabled):
		return "disabled"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	default:
		return "internal"
	}
}

func errorFromCode(code string) error {
	switch code {
	case "":
		return nil
	case "invalid":
		return c.ErrInvalid
	case "unsupported":
		return c.ErrUnsupported
	case "denied":
		return c.ErrDenied
	case "offline":
		return c.ErrOffline
	case "conflict":
		return c.ErrConflict
	case "gap":
		return c.ErrGap
	case "not_found":
		return c.ErrNotFound
	case "disabled":
		return c.ErrDisabled
	case "cancelled":
		return context.Canceled
	case "timeout":
		return context.DeadlineExceeded
	default:
		return fmt.Errorf("%w: %s", ErrRemote, code)
	}
}
