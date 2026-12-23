package learning

import (
	"strings"
	"testing"
)

func TestExcerptIncludesOnlyRequestedAdjacentFacts(t *testing.T) {
	s := Section{Text: "每套夜班应急包需 6 节电池。  电池现有库存 21 节。旧账待核。"}
	for _, q := range []string{"夜班应急包电池库存", "现有库存电池应急包"} {
		if got := excerptFor(s, tokenize(q)); !strings.Contains(got, "6") || !strings.Contains(got, "21") || strings.Contains(got, "旧账") || !strings.Contains(s.Text, got) {
			t.Fatal(q, got)
		}
	}
	if got := excerptFor(s, tokenize("夜班应急包")); strings.Contains(got, "库存") {
		t.Fatal(got)
	}
	s.Text = "每套夜班应急包需 6 节电池。" + strings.Repeat("备", maxExcerptRunes) + "电池库存 21 节。"
	if got := excerptFor(s, tokenize("夜班应急包电池库存")); len([]rune(got)) > maxExcerptRunes {
		t.Fatal("limit exceeded")
	}
}
