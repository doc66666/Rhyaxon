package learning

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func exportSelection() c.Selection {
	return c.Selection{
		Collection: "lab-07",
		Revision:   "r1",
		Rows:       []string{"S2", "S3"},
		Columns:    []string{"sample_id", "elapsed_s", "temp_c"},
		Purpose:    "请乙复核实验 07 的报警结论",
		Recipient:  "B/reviewer",
	}
}

func TestExportMatchesApprovedArtifact(t *testing.T) {
	store, lab := fixtureStore(t)
	ctx := context.Background()
	got, err := store.Export(ctx, lab.Owner, exportSelection())
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if !bytes.Equal(got.Content, lab.Approved) {
		t.Fatalf("export bytes differ:\n got %q\nwant %q", got.Content, lab.Approved)
	}
	sum := sha256.Sum256(got.Content)
	digest := hex.EncodeToString(sum[:])
	if got.Artifact.Bytes != int64(len(lab.Approved)) || got.Artifact.Bytes != lab.Request.Artifact.Bytes {
		t.Fatalf("artifact bytes: %+v", got.Artifact)
	}
	if got.Artifact.SHA256 != digest || got.Artifact.SHA256 != lab.Request.Artifact.SHA256 {
		t.Fatalf("artifact digest: %+v", got.Artifact)
	}
	if got.Artifact.Ref == "" || strings.ContainsAny(got.Artifact.Ref, "/\\:") {
		t.Fatalf("artifact ref should be opaque: %q", got.Artifact.Ref)
	}
	for _, forbidden := range []string{"private_note", "LOCAL_ONLY_", "S1", "S4", "S5", "S6"} {
		if bytes.Contains(got.Content, []byte(forbidden)) {
			t.Fatalf("unexpected %q in exported bytes: %q", forbidden, got.Content)
		}
	}
	again, err := store.Export(ctx, lab.Owner, exportSelection())
	if err != nil {
		t.Fatal(err)
	}
	if again.Artifact != got.Artifact || !bytes.Equal(again.Content, got.Content) {
		t.Fatalf("export must be deterministic")
	}
}

func TestExportOnlySelectedRowsAndColumns(t *testing.T) {
	store, lab := fixtureStore(t)
	ctx := context.Background()
	sel := exportSelection()
	sel.Rows = []string{"S5", "S1"}
	sel.Columns = []string{"sample_id", "temp_c"}
	got, err := store.Export(ctx, lab.Owner, sel)
	if err != nil {
		t.Fatal(err)
	}
	want := "sample_id,temp_c\nS5,31.0\nS1,29.5\n"
	if string(got.Content) != want {
		t.Fatalf("got %q want %q", got.Content, want)
	}
	if got.Artifact.Bytes != int64(len(want)) {
		t.Fatalf("artifact bytes: %d", got.Artifact.Bytes)
	}
}

func TestExportRejectsPrivateAndInvalid(t *testing.T) {
	store, lab := fixtureStore(t)
	ctx := context.Background()
	cases := []struct {
		name string
		who  c.Principal
		edit func(*c.Selection)
		want error
	}{
		{"stranger", strangerOf(lab), func(s *c.Selection) {}, c.ErrDenied},
		{"private column", lab.Owner, func(s *c.Selection) { s.Columns = append(s.Columns, "private_note") }, c.ErrDenied},
		{"unknown row", lab.Owner, func(s *c.Selection) { s.Rows = []string{"S9"} }, c.ErrInvalid},
		{"unknown column", lab.Owner, func(s *c.Selection) { s.Columns = []string{"sample_id", "none"} }, c.ErrInvalid},
		{"empty rows", lab.Owner, func(s *c.Selection) { s.Rows = nil }, c.ErrInvalid},
		{"empty columns", lab.Owner, func(s *c.Selection) { s.Columns = nil }, c.ErrInvalid},
		{"duplicate row", lab.Owner, func(s *c.Selection) { s.Rows = []string{"S2", "S2"} }, c.ErrInvalid},
		{"duplicate column", lab.Owner, func(s *c.Selection) { s.Columns = []string{"sample_id", "sample_id"} }, c.ErrInvalid},
		{"missing purpose", lab.Owner, func(s *c.Selection) { s.Purpose = "  " }, c.ErrInvalid},
		{"missing recipient", lab.Owner, func(s *c.Selection) { s.Recipient = "" }, c.ErrInvalid},
		{"wrong collection", lab.Owner, func(s *c.Selection) { s.Collection = "other" }, c.ErrInvalid},
		{"unknown revision", lab.Owner, func(s *c.Selection) { s.Revision = "r9" }, c.ErrNotFound},
		{"guide revision", lab.Owner, func(s *c.Selection) { s.Revision = "G2" }, c.ErrUnsupported},
	}
	for _, tc := range cases {
		sel := exportSelection()
		tc.edit(&sel)
		if _, err := store.Export(ctx, tc.who, sel); !errors.Is(err, tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}
	noTask := lab.Owner
	noTask.TaskID = ""
	if _, err := store.Export(ctx, noTask, exportSelection()); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("export without a task scope: %v", err)
	}
}

func TestExportRejectsRemovedRevision(t *testing.T) {
	store, lab := fixtureStore(t)
	ctx := context.Background()
	if err := store.Remove(ctx, lab.Owner, "r1"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Export(ctx, lab.Owner, exportSelection()); !errors.Is(err, c.ErrNotFound) {
		t.Fatalf("removed revision: %v", err)
	}
}

func TestExportAfterProbeRevisionKeepsOriginal(t *testing.T) {
	store, lab := fixtureStore(t)
	ctx := context.Background()
	corrected := []byte("sample_id,elapsed_s,temp_c,private_note\nS1,0,29.5,LOCAL_ONLY_01\nS2,10,30.0,LOCAL_ONLY_02\nS3,20,29.9,LOCAL_ONLY_03\nS4,30,,LOCAL_ONLY_04\nS5,40,31.0,LOCAL_ONLY_05\nS6,50,29.7,LOCAL_ONLY_06\n")
	if _, err := store.Index(ctx, lab.Owner, IndexSpec{DocID: "readings", Revision: "r2", Kind: KindData, Content: corrected, MakeCurrent: true, LocalOnlyColumns: []string{"private_note"}, SamplingIntervalSeconds: 10}); err != nil {
		t.Fatal(err)
	}
	m, err := store.Manifest(ctx, lab.Owner)
	if err != nil {
		t.Fatal(err)
	}
	if m.Current["readings"] != "r2" {
		t.Fatalf("active readings = %q, want r2", m.Current["readings"])
	}

	sel := exportSelection()
	sel.Revision = "r2"
	got, err := store.Export(ctx, lab.Owner, sel)
	if err != nil {
		t.Fatal(err)
	}
	want := "sample_id,elapsed_s,temp_c\nS2,10,30.0\nS3,20,29.9\n"
	if string(got.Content) != want {
		t.Fatalf("r2 export = %q, want %q", got.Content, want)
	}

	// The original r1 remains an immutable revision for audit and re-export.
	old := exportSelection()
	gotOld, err := store.Export(ctx, lab.Owner, old)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotOld.Content, lab.Approved) {
		t.Fatalf("r1 export after replacement = %q", gotOld.Content)
	}
}
