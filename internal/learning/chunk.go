package learning

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/contracts"
)

var headingPattern = regexp.MustCompile(`^(\d+(?:\.\d+)*)\s+(.+)$`)

// parseGuide splits Markdown into level-2 heading sections. Content before the
// first heading (title and preamble) is not citable. A document without any
// heading becomes one section located at "1".
//
// Repeated numeric headings get a stable suffix ("2.1", "2.1#2", ...) so every
// section has a unique locator and citations resolve to the section that
// actually matched; unique numbers remain unchanged. Headings with no body
// text are skipped so every returned citation carries resolvable evidence.
func parseGuide(data []byte) []Section {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	var sections []Section
	var cur *Section
	var body []string
	seen := map[string]int{}
	sawHeading := false

	flush := func() {
		if cur == nil {
			return
		}
		cur.Text = strings.TrimSpace(strings.Join(body, "\n"))
		if cur.Text != "" {
			cur.Order = len(sections)
			sections = append(sections, *cur)
		}
		cur = nil
		body = nil
	}

	for _, line := range lines {
		if strings.HasPrefix(line, "## ") {
			flush()
			sawHeading = true
			raw := strings.TrimSpace(strings.TrimPrefix(line, "## "))
			location, heading := parseHeading(raw, len(seen)+1)
			seen[location]++
			if seen[location] > 1 {
				location = fmt.Sprintf("%s#%d", location, seen[location])
			}
			cur = &Section{Location: location, Heading: heading}
			continue
		}
		if cur != nil {
			body = append(body, line)
		}
	}
	flush()

	if len(sections) == 0 {
		if sawHeading {
			return nil
		}
		body := strings.TrimSpace(text)
		if body == "" {
			return nil
		}
		return []Section{{Location: "1", Heading: "", Text: body, Order: 0}}
	}
	return sections
}

// parseHeading extracts the short locator from a heading such as "2.1 触发条件".
func parseHeading(raw string, order int) (location, heading string) {
	if m := headingPattern.FindStringSubmatch(raw); m != nil {
		return m[1], strings.TrimSpace(m[2])
	}
	return fmt.Sprintf("s%d", order), raw
}

// splitSentences returns sentence substrings that always remain substrings of
// the original section text. Decimal points are not sentence boundaries.
func splitSentences(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var out []string
	var b strings.Builder
	flush := func() {
		s := strings.TrimSpace(b.String())
		b.Reset()
		if s != "" {
			out = append(out, s)
		}
	}
	for _, r := range text {
		b.WriteRune(r)
		switch r {
		case '。', '！', '？', '!', '?', '；', ';', '\n':
			flush()
		}
	}
	flush()
	return out
}

// parseTable parses a UTF-8 CSV file. The header must be unique and non-empty,
// every row must match its width, and row IDs (the first column, trimmed) must
// be unique. Values are kept verbatim.
func parseTable(data []byte) (*Table, error) {
	reader := csv.NewReader(bytes.NewReader(data))
	reader.FieldsPerRecord = -1
	header, err := reader.Read()
	if err != nil || len(header) == 0 {
		return nil, contracts.ErrInvalid
	}
	header[0] = strings.TrimPrefix(header[0], "\ufeff")
	colIndex := make(map[string]int, len(header))
	for i, name := range header {
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, contracts.ErrInvalid
		}
		if _, dup := colIndex[name]; dup {
			return nil, contracts.ErrInvalid
		}
		header[i] = name
		colIndex[name] = i
	}

	var rows []Row
	idIndex := make(map[string]int)
	for n := 1; ; n++ {
		rec, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil || len(rec) != len(header) {
			return nil, contracts.ErrInvalid
		}
		id := strings.TrimSpace(rec[0])
		if id == "" {
			id = fmt.Sprintf("row-%d", n)
		}
		if _, dup := idIndex[id]; dup {
			return nil, contracts.ErrInvalid
		}
		idIndex[id] = len(rows)
		rows = append(rows, Row{ID: id, Values: append([]string(nil), rec...)})
	}
	if len(rows) == 0 {
		return nil, contracts.ErrInvalid
	}
	return &Table{Columns: header, Rows: rows, IDColumn: header[0], idIndex: idIndex, colIndex: colIndex}, nil
}
