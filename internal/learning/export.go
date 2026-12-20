package learning

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/contracts"
)

// Export implements contracts.Draft. It produces a new, independent CSV that
// contains only the selected rows and columns of one pinned immutable
// revision, in the requested order. Local-only columns are refused, and the
// final bytes are checked again for the LOCAL_ONLY_ marker as defence in depth.
//
// Byte format follows the lab convention: UTF-8 without BOM, LF line endings
// and a trailing LF. Values are written verbatim so numeric text such as
// "30.0" is never re-formatted. Content stays local; the caller (role 4) must
// obtain explicit approval before handing it to the transport layer.
func (s *Store) Export(ctx context.Context, p contracts.Principal, sel contracts.Selection) (contracts.Exported, error) {
	if err := ctx.Err(); err != nil {
		return contracts.Exported{}, err
	}
	if err := s.authorize(p); err != nil {
		return contracts.Exported{}, err
	}
	if p.TaskID == "" {
		return contracts.Exported{}, contracts.ErrDenied
	}
	if sel.Collection == "" || sel.Collection != s.cfg.ID {
		return contracts.Exported{}, contracts.ErrInvalid
	}
	if strings.TrimSpace(sel.Revision) == "" || strings.TrimSpace(sel.Purpose) == "" || strings.TrimSpace(sel.Recipient) == "" {
		return contracts.Exported{}, contracts.ErrInvalid
	}
	if len(sel.Rows) == 0 || len(sel.Columns) == 0 || hasDuplicate(sel.Rows) || hasDuplicate(sel.Columns) {
		return contracts.Exported{}, contracts.ErrInvalid
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	rev, ok := s.revs[sel.Revision]
	if !ok {
		return contracts.Exported{}, contracts.ErrNotFound
	}
	if rev.Kind != KindData || rev.Table == nil {
		return contracts.Exported{}, contracts.ErrUnsupported
	}

	colIdx := make([]int, 0, len(sel.Columns))
	for _, col := range sel.Columns {
		idx, exists := rev.Table.colIndex[col]
		if !exists {
			return contracts.Exported{}, contracts.ErrInvalid
		}
		if rev.LocalOnly[col] {
			return contracts.Exported{}, contracts.ErrDenied
		}
		colIdx = append(colIdx, idx)
	}
	rows := make([]Row, 0, len(sel.Rows))
	for _, id := range sel.Rows {
		idx, exists := rev.Table.idIndex[id]
		if !exists {
			return contracts.Exported{}, contracts.ErrInvalid
		}
		rows = append(rows, rev.Table.Rows[idx])
	}

	var buf bytes.Buffer
	writeCSVLine(&buf, sel.Columns)
	for _, row := range rows {
		values := make([]string, len(colIdx))
		for i, idx := range colIdx {
			values[i] = row.Values[idx]
		}
		writeCSVLine(&buf, values)
	}
	out := buf.Bytes()
	if bytes.Contains(out, []byte("LOCAL_ONLY_")) {
		return contracts.Exported{}, contracts.ErrDenied
	}
	sum := sha256.Sum256(out)
	digest := hex.EncodeToString(sum[:])
	return contracts.Exported{
		Artifact: contracts.Artifact{Ref: "exp-" + digest[:16], Bytes: int64(len(out)), SHA256: digest},
		Content:  out,
	}, nil
}

// writeCSVLine writes one CSV record with minimal RFC 4180 quoting and LF.
func writeCSVLine(buf *bytes.Buffer, fields []string) {
	// A single empty field would otherwise serialize as a blank line, which
	// encoding/csv skips on read. Quote it so a missing value survives a round
	// trip (for example exporting only temp_c for S3, S4, S5 with S4 empty).
	if len(fields) == 1 && fields[0] == "" {
		buf.WriteString("\"\"\n")
		return
	}
	for i, field := range fields {
		if i > 0 {
			buf.WriteByte(',')
		}
		if strings.ContainsAny(field, ",\"\r\n") {
			buf.WriteByte('"')
			buf.WriteString(strings.ReplaceAll(field, "\"", "\"\""))
			buf.WriteByte('"')
		} else {
			buf.WriteString(field)
		}
	}
	buf.WriteByte('\n')
}

func hasDuplicate(items []string) bool {
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if seen[item] {
			return true
		}
		seen[item] = true
	}
	return false
}
