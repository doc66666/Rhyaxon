package mesh

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const (
	muxProtocol       = "rhyaxon-mesh-mux/v1"
	muxVersion        = 1
	muxHeaderSize     = 26
	maxStreamIDBytes  = 128
	maxMuxPayload     = 256 << 10
	maxStreamsPerSess = 64
)

type muxFrameType uint8

const (
	frameOpen       muxFrameType = 1
	frameOpenAck    muxFrameType = 2
	frameOpenReject muxFrameType = 3
	frameData       muxFrameType = 4
	frameAck        muxFrameType = 5
	frameEnd        muxFrameType = 6
	frameReset      muxFrameType = 7
	frameResume     muxFrameType = 8
)

const flagFinal uint16 = 1 << 0

// muxFrame is the generic StreamFrame kept inside mesh as agreed in #6.
// Sequence numbers are per stream and per connection; artifact offsets are
// absolute byte offsets and, unlike sequence numbers, survive reconnects.
type muxFrame struct {
	Type     muxFrameType
	Flags    uint16
	StreamID string
	Seq      uint64
	Offset   uint64
	Payload  []byte
}

func encodeMuxFrame(f muxFrame) ([]byte, error) {
	if len(f.StreamID) == 0 || len(f.StreamID) > maxStreamIDBytes {
		return nil, fmt.Errorf("%w: invalid stream id length", ErrProtocol)
	}
	if len(f.Payload) > maxMuxPayload {
		return nil, fmt.Errorf("%w: mux payload too large", ErrProtocol)
	}
	if f.Type < frameOpen || f.Type > frameResume {
		return nil, fmt.Errorf("%w: unknown mux frame type", ErrProtocol)
	}
	buf := make([]byte, muxHeaderSize+len(f.StreamID)+len(f.Payload))
	buf[0] = muxVersion
	buf[1] = byte(f.Type)
	binary.BigEndian.PutUint16(buf[2:4], f.Flags)
	binary.BigEndian.PutUint16(buf[4:6], uint16(len(f.StreamID)))
	binary.BigEndian.PutUint64(buf[6:14], f.Seq)
	binary.BigEndian.PutUint64(buf[14:22], f.Offset)
	binary.BigEndian.PutUint32(buf[22:26], uint32(len(f.Payload)))
	copy(buf[muxHeaderSize:], f.StreamID)
	copy(buf[muxHeaderSize+len(f.StreamID):], f.Payload)
	return buf, nil
}

func readMuxFrame(r io.Reader) (muxFrame, error) {
	var out muxFrame
	var head [muxHeaderSize]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return out, err
	}
	if head[0] != muxVersion {
		return out, fmt.Errorf("%w: unsupported mux version", ErrProtocol)
	}
	out.Type = muxFrameType(head[1])
	if out.Type < frameOpen || out.Type > frameResume {
		return out, fmt.Errorf("%w: unknown mux frame type", ErrProtocol)
	}
	out.Flags = binary.BigEndian.Uint16(head[2:4])
	idLen := int(binary.BigEndian.Uint16(head[4:6]))
	out.Seq = binary.BigEndian.Uint64(head[6:14])
	out.Offset = binary.BigEndian.Uint64(head[14:22])
	payloadLen := binary.BigEndian.Uint32(head[22:26])
	if idLen == 0 || idLen > maxStreamIDBytes || payloadLen > maxMuxPayload {
		return out, fmt.Errorf("%w: invalid mux frame lengths", ErrProtocol)
	}
	tail := make([]byte, idLen+int(payloadLen))
	if _, err := io.ReadFull(r, tail); err != nil {
		return out, err
	}
	out.StreamID = string(tail[:idLen])
	if payloadLen > 0 {
		out.Payload = append([]byte(nil), tail[idLen:]...)
	}
	if out.Offset > math.MaxInt64 && (out.Type == frameData || out.Type == frameResume) {
		return out, fmt.Errorf("%w: invalid mux offset", ErrProtocol)
	}
	return out, nil
}

func writeMuxFrame(w io.Writer, f muxFrame) error {
	buf, err := encodeMuxFrame(f)
	if err != nil {
		return err
	}
	_, err = w.Write(buf)
	return err
}

const (
	priorityControl = iota
	priorityEvents
	priorityArtifact
	priorityMedia
	priorityCount
)

func streamPriority(kind c.StreamKind) int {
	switch kind {
	case c.StreamControl:
		return priorityControl
	case c.StreamEvents:
		return priorityEvents
	case c.StreamArtifact:
		return priorityArtifact
	case c.StreamMedia:
		return priorityMedia
	default:
		return priorityArtifact
	}
}

func streamWindow(kind c.StreamKind) int {
	switch kind {
	case c.StreamControl:
		return 32
	case c.StreamEvents:
		return 16
	case c.StreamArtifact:
		return 4
	case c.StreamMedia:
		return 4
	default:
		return 4
	}
}

func framePriority(f muxFrame, kind c.StreamKind) int {
	switch f.Type {
	case frameOpen, frameOpenAck, frameOpenReject, frameAck, frameReset, frameResume:
		return priorityControl
	default:
		return streamPriority(kind)
	}
}

// artifactResumeOffset returns the starting offset of a new artifact stream
// and enforces that resume offsets are byte bounded.
func validArtifactOffset(offset int64, size int64) bool {
	return offset >= 0 && offset <= size && size >= 0
}
