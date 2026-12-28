package main

import (
	"context"
	"crypto/rand"
	"strconv"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	l "github.com/doc66666/Rhyaxon/internal/learning"
)

type labDraft struct {
	ID        string    `json:"id"`
	Recipient string    `json:"recipient"`
	CSV       string    `json:"csv"`
	SHA256    string    `json:"sha256"`
	Until     time.Time `json:"until"`
	base, pin string
}

// Caller holds lesson.mu. A draft never appears in the model's report.
// A share is created only by the owner confirming this particular preview.
func (s *station) labExport(ctx context.Context, a request, v labView) (any, error) {
	b := &s.lesson
	if s.link == nil || b.sampling || v.Pending != nil {
		return nil, c.ErrDenied
	}
	if a.Op == "lab07.share" {
		d := b.draft
		if d == nil || a.ID != d.ID || len(a.Payload) != 0 || v.Digest != d.base || !d.Until.After(b.clock()) || s.link.Pin(d.Recipient) != d.pin {
			return nil, c.ErrDenied
		}
		if _, ok := s.link.Identity(d.Recipient); !ok {
			return nil, c.ErrDenied
		}
		b.draft = nil
		return s.host.Share(ctx, d.Recipient, "file", "实验报告.csv", false, []byte(d.CSV))
	}
	var q struct{ Recipient, Base string }
	if decodeLocal(a.Payload, &q) != nil || v.Digest != q.Base {
		return nil, c.ErrConflict
	}
	pin := s.link.Pin(q.Recipient)
	if _, ok := s.link.Identity(q.Recipient); !ok || pin == "" {
		return nil, c.ErrDenied
	}
	owner := s.host.OwnerFor(v.Task)
	store := b.store
	// Recompute the projection from revised rows. Never reuse an original
	// approved fixture as the output of a subsequent correction.
	if v.Current.Revision != 1 {
		var data strings.Builder
		data.WriteString("sample_id,elapsed_s,temp_c\n")
		for _, row := range v.Current.Readings {
			if row.SampleID != "S2" && row.SampleID != "S3" {
				continue
			}
			if row.Value == nil {
				return nil, c.ErrInvalid
			}
			num := strconv.FormatFloat(*row.Value, 'f', -1, 64)
			if !strings.Contains(num, ".") {
				num += ".0"
			}
			data.WriteString(row.SampleID + "," + strconv.FormatInt(row.ElapsedSeconds, 10) + "," + num + "\n")
		}
		store = l.NewStore(l.Config{ID: "lab-07", Owner: owner.Subject})
		if _, err := store.Index(ctx, owner, l.IndexSpec{DocID: "readings", Revision: "r2", Kind: l.KindData, Content: []byte(data.String()), MakeCurrent: true}); err != nil {
			return nil, err
		}
	}
	e, err := store.Export(ctx, owner, c.Selection{Collection: "lab-07", Revision: "r" + strconv.Itoa(v.Current.Revision), Rows: []string{"S2", "S3"}, Columns: []string{"sample_id", "elapsed_s", "temp_c"}, Recipient: q.Recipient, Purpose: "实验复核"})
	if err != nil {
		return nil, err
	}
	b.draft = &labDraft{ID: rand.Text(), Recipient: q.Recipient, CSV: string(e.Content), SHA256: e.Artifact.SHA256, Until: b.clock().Add(5 * time.Minute), base: v.Digest, pin: pin}
	return b.draft, nil
}
