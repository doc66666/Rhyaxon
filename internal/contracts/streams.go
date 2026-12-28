package contracts

import (
	"encoding/hex"
	"time"
)

type StreamKind string

const (
	StreamControl  StreamKind = "control"
	StreamEvents   StreamKind = "task_events"
	StreamArtifact StreamKind = "artifact"
	StreamMedia    StreamKind = "media"
	ReceiveOnly               = "receive_only"
	MaxChunkSize              = 192 << 10
)

// StreamOpen describes a logical stream, independent of a connection or frame.
// From is the producer, To the consumer. The host authenticates both endpoints
// and checks the live grant on open, resume and subsequent delivery.
type StreamOpen struct {
	StreamID    string     `json:"streamId"`
	Kind        StreamKind `json:"kind"`
	From        string     `json:"from"`
	To          string     `json:"to"`
	TaskID      string     `json:"taskId"`
	AttemptID   string     `json:"attemptId,omitempty"`
	OperationID string     `json:"operationId,omitempty"`
	GrantRef    string     `json:"grantRef"`
	ExpiresAt   time.Time  `json:"expiresAt"`
	ViewVersion uint64     `json:"viewVersion"`
	AfterSeq    uint64     `json:"afterSeq,omitempty"`
	Artifact    *Artifact  `json:"artifact,omitempty"`
	ChunkSize   int        `json:"chunkSize,omitempty"`
	Direction   string     `json:"direction,omitempty"`
}

// Validate checks shape only. It never confers authorization.
func (s StreamOpen) Validate(now time.Time) error {
	if s.StreamID == "" || s.From == "" || s.To == "" || s.From == s.To || s.TaskID == "" || s.GrantRef == "" || s.ViewVersion == 0 || !s.ExpiresAt.After(now) {
		return ErrInvalid
	}
	if s.Kind != StreamEvents && s.AfterSeq != 0 || s.Kind != StreamMedia && s.Direction != "" || s.Kind != StreamArtifact && (s.Artifact != nil || s.ChunkSize != 0) {
		return ErrInvalid
	}
	switch s.Kind {
	case StreamArtifact:
		if s.OperationID == "" || s.AttemptID == "" || s.Artifact == nil || s.Artifact.Ref == "" || s.Artifact.Bytes < 0 || len(s.Artifact.SHA256) != 64 || s.ChunkSize != MaxChunkSize {
			return ErrInvalid
		}
		if _, err := hex.DecodeString(s.Artifact.SHA256); err != nil {
			return ErrInvalid
		}
	case StreamMedia:
		if s.Direction != ReceiveOnly {
			return ErrDenied
		}
	case StreamControl, StreamEvents:
	default:
		return ErrUnsupported
	}
	return nil
}

// EventCursor belongs to one authorized view of a task. Recreate it from a
// snapshot when the grant changes or the log no longer covers AfterSeq.
type EventCursor struct {
	TaskID      string `json:"taskId"`
	GrantRef    string `json:"grantRef"`
	ViewVersion uint64 `json:"viewVersion"`
	AfterSeq    uint64 `json:"afterSeq"`
}

func (v *EventCursor) Apply(e Event, apply func(Event) error) error {
	if v.TaskID == "" || v.GrantRef == "" || v.ViewVersion == 0 || e.TaskID != v.TaskID || e.Seq == 0 || apply == nil {
		return ErrInvalid
	}
	if e.Seq <= v.AfterSeq {
		return nil
	}
	if e.Seq != v.AfterSeq+1 {
		return ErrGap
	}
	if err := apply(e); err != nil {
		return err
	}
	v.AfterSeq = e.Seq
	return nil
}

type ArtifactChunk struct {
	StreamID string `json:"streamId"`
	Offset   int64  `json:"offset"`
	Data     []byte `json:"data"`
	Final    bool   `json:"final"`
}

// NextOffset is the first missing byte. Only Receipt.Committed proves publication.
type ArtifactCursor struct {
	StreamID   string `json:"streamId"`
	NextOffset int64  `json:"nextOffset"`
}
