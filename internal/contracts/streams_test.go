package contracts

import (
	"testing"
	"time"
)

func TestStreamScopeAndContiguousApply(t *testing.T) {
	now := time.Now()
	open := StreamOpen{StreamID: "s", Kind: StreamMedia, From: "source", To: "viewer", TaskID: "T", GrantRef: "grant", ViewVersion: 1, ExpiresAt: now.Add(time.Minute)}
	if open.Validate(now) != ErrDenied {
		t.Fatal("unrestricted media")
	}
	open.Direction = ReceiveOnly
	if open.Validate(now) != nil || open.Validate(open.ExpiresAt) == nil {
		t.Fatal("media validity")
	}
	open.AfterSeq = 1
	if open.Validate(now) == nil {
		t.Fatal("media consumed task seq")
	}
	v := EventCursor{TaskID: "T", AfterSeq: 4, ViewVersion: 1, GrantRef: "grant"}
	count := 0
	apply := func(Event) error { count++; return nil }
	if v.Apply(Event{TaskID: "T", Seq: 4}, apply) != nil || count != 0 {
		t.Fatal("duplicate applied")
	}
	if v.Apply(Event{TaskID: "T", Seq: 6}, apply) != ErrGap || v.AfterSeq != 4 {
		t.Fatal("gap")
	}
	if v.Apply(Event{TaskID: "other", Seq: 5}, apply) == nil {
		t.Fatal("mixed tasks")
	}
	e := Event{TaskID: "T", Seq: 5}
	if v.Apply(e, func(Event) error { return ErrConflict }) != ErrConflict || v.AfterSeq != 4 {
		t.Fatal("acknowledged failed apply")
	}
	if v.Apply(e, apply) != nil || count != 1 || v.AfterSeq != 5 {
		t.Fatal("wrong cursor")
	}
}
