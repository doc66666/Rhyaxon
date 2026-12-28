package learning

import (
	_ "embed"
	"strconv"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Only this reviewed resource is loaded. No file supplied by a model or peer
// is interpreted as a skill. Exercise values mirror docs/plan/lab, omitting
// private_note even in the initial table.
//
//go:embed lab07/SKILL.md
var labSkill string

func ReviewSkill07() string { return labSkill }
func Sample07() c.Reading {
	temp := 29.9
	return c.Reading{Device: "probe-07", Source: "simulated", SampleID: "S3", ElapsedSeconds: 20, Value: &temp, Unit: "°C", Quality: "valid", Revision: 2}
}
func NewLab07(task string, table *Table, now time.Time) (*Experiment, error) {
	if table == nil || len(table.Rows) != 6 {
		return nil, c.ErrInvalid
	}
	rows := make([]c.Reading, 0, 6)
	for _, record := range table.Rows {
		if len(record.Values) < 3 {
			return nil, c.ErrInvalid
		}
		seconds, err := strconv.ParseInt(record.Values[1], 10, 64)
		if err != nil {
			return nil, err
		}
		row := c.Reading{Source: "readings.csv", SampleID: record.ID, ElapsedSeconds: seconds, Unit: "°C", Quality: "valid", Revision: 1}
		if record.Values[2] == "" {
			row.Quality = "missing"
		} else {
			temp, err := strconv.ParseFloat(record.Values[2], 64)
			if err != nil {
				return nil, err
			}
			row.Value = &temp
		}
		rows = append(rows, row)
	}
	rule, err := LabRule("G2")
	if err != nil {
		return nil, err
	}
	return NewExperiment(task, rule, "readings.csv@1", rows, now)
}
