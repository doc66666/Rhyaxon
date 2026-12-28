package learning

import (
	"strings"
	"testing"
)

func TestMatchedPassagePricing(t *testing.T) {
	line := "运费附表 F7：放行货物合并装车。每车最多 17 箱，车费每辆 85 元，另按实发箱数每箱收 1.50 元装卸费。"
	text := line + "\n历史备注，不应转发。"
	short := excerptFor(Section{Text: text}, tokenize("运费附表 F7"))
	if strings.Contains(short, "85") || matchedPassage(text, short) != line {
		t.Fatal(short, matchedPassage(text, short))
	}
	for _, s := range []string{text + short, strings.Repeat("长", maxExcerptRunes) + text} {
		if matchedPassage(s, short) != short {
			t.Fatal("expanded ambiguous or oversized excerpt")
		}
	}
}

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
