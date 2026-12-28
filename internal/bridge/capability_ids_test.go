package bridge

import (
	"slices"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestCapabilityIDsAndScopes(t *testing.T) {
	ids := CapabilityCatalog()
	for _, term := range vocabulary {
		if ids[term.ID] != term.Label || CapabilityID(term.ID) != term.ID || CapabilityID(term.Label) != term.ID {
			t.Fatal("ambiguous ID", term.ID)
		}
		for _, alias := range term.aliases {
			if CapabilityID(alias) != term.ID {
				t.Fatal("alias collision", alias)
			}
			if _, err := Labels([]string{alias, term.ID}); err != nil {
				t.Fatal("unsearchable", alias)
			}
		}
	}
	if !HasLabels([]string{"来料检验", "silver"}, []string{"IQC", "值班质检", "silver"}) || HasLabels([]string{"来料检验"}, []string{"进货检验", "silver"}) || HasLabels([]string{"运费核对"}, []string{"运费附表"}) || HasLabels([]string{"不做来料检验"}, []string{"值班质检"}) {
		t.Fatal("alias boundaries")
	}
	r := c.Resources{Node: "a/b", Subject: "a", Fingerprint: "pin", Online: true, Slots: 1, Expires: time.Now().Add(time.Minute), Tags: []string{"来料检验"}, Tools: []string{"go"}, CapabilityIDs: []string{"sensor.temperature"}}
	if HasCapabilities(r, []string{"测温"}) {
		t.Fatal("trusted raw claimed ID")
	}
	r.Material = "入库规程.r8"
	if !slices.Equal(CapabilityIDs(r), []string{"document.lookup", "quality.incoming", "warehouse.intake.rules"}) {
		t.Fatal(CapabilityIDs(r))
	}
	matches := func(n c.Needs) bool {
		v, err := Match([]c.Resources{r}, n, time.Now())
		return err == nil && len(v) == 1
	}
	if !matches(c.Needs{Tags: []string{"值班质检", "仓储验收手册"}}) || matches(c.Needs{Material: "入库规程.r7"}) || matches(c.Needs{Tools: []string{"quality.incoming"}}) || matches(c.Needs{Sample: "lab07.S5"}) {
		t.Fatal("aliases changed concrete requirements")
	}
}
