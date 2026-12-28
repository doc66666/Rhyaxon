package learning

import (
	"strings"
	"unicode"
)

// synonymReplacer keeps a small, documented normalisation table for common
// colloquial terms. Course material uses formal wording such as "告警", while
// students often type "报警" or "警报". Both the query and the indexed text
// pass through the same normalisation, so it never favours one side.
var synonymReplacer = strings.NewReplacer(
	"报警", "告警",
	"警报", "告警",
)

func normalizeText(s string) string {
	return synonymReplacer.Replace(strings.ToLower(s))
}

// tokenize is the replaceable retrieval baseline's term extractor. Terms are:
//   - ASCII alphanumeric runs, keeping numbers such as "30.0", course-style ids
//     such as "g2" and standalone units such as "°c" and "%";
//   - CJK character bigrams; a one-character CJK run contributes that character.
//
// It returns term frequencies. No dictionary, network call or external service
// is used. A vector retriever can replace the ranking step later without
// changing the provider or the frontend.
func tokenize(text string) map[string]int {
	s := normalizeText(text)
	counts := make(map[string]int)
	var ascii strings.Builder
	var han []rune

	flushASCII := func() {
		if ascii.Len() == 0 {
			return
		}
		tok := strings.Trim(ascii.String(), ".")
		ascii.Reset()
		if tok != "" {
			counts[tok]++
		}
	}
	flushHan := func() {
		if len(han) == 0 {
			return
		}
		if len(han) == 1 {
			counts[string(han)]++
		} else {
			for i := 0; i+1 < len(han); i++ {
				counts[string(han[i:i+2])]++
			}
		}
		han = han[:0]
	}

	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case unicode.Is(unicode.Han, r):
			flushASCII()
			han = append(han, r)
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			flushHan()
			ascii.WriteRune(r)
		case r == '.' && ascii.Len() > 0 && i+1 < len(runes) && runes[i+1] >= '0' && runes[i+1] <= '9':
			ascii.WriteRune(r)
		case r == '°':
			flushHan()
			flushASCII()
			if i+1 < len(runes) && unicode.IsLetter(runes[i+1]) {
				counts["°"+string(unicode.ToLower(runes[i+1]))]++
				i++
			} else {
				counts["°"]++
			}
		case r == '%':
			flushHan()
			flushASCII()
			counts["%"]++
		default:
			flushHan()
			flushASCII()
		}
	}
	flushHan()
	flushASCII()
	return counts
}

// matchScore is the local term-frequency score. A document term is capped at 3
// so one repeated word cannot dominate a section. Scores are integers, making
// ranking and tie-breaking deterministic.
func matchScore(query, doc map[string]int) int {
	score := 0
	for term, qn := range query {
		dn := doc[term]
		if dn == 0 {
			continue
		}
		if dn > 3 {
			dn = 3
		}
		score += qn * dn
	}
	return score
}

func sectionTokens(sec Section) map[string]int {
	return tokenize(sec.Heading + "\n" + sec.Text)
}
