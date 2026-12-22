package learning_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	l "github.com/doc66666/Rhyaxon/internal/learning"
)

func TestBlockingEvaluationJSON(t *testing.T) {
	rule, _ := l.LabRule("G2")
	for _, quality := range []string{"valid", "missing", "suspect"} {
		for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
			original := math.Float64bits(v)
			ev, err := l.Evaluate(rule, []c.Reading{{SampleID: "A", Value: &v, Unit: "°C", Revision: 1, Source: "readings.csv", Quality: quality}})
			if err != nil || len(ev.Rows) != 1 || ev.Rows[0].Reading.Value != nil || math.Float64bits(v) != original {
				t.Fatal(err, ev)
			}
			if (quality == "missing" && ev.Rows[0].State != l.RowMissing) || (quality != "missing" && len(ev.Blocking) != 1) {
				t.Fatal(quality, ev)
			}
			if _, err := json.Marshal(ev); err != nil {
				t.Error(err)
			}
		}
	}
	bad := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := l.Evaluate(rule, []c.Reading{{SampleID: "a", Revision: 1, SampledAt: &bad}}); err == nil {
		t.Fatal("non-serializable timestamp")
	}
}
