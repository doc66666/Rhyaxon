package learning

import (
	"sort"
	"strings"
)

// MemoryAliasVersion identifies the base vocabulary shipped with the local
// memory ranker. Bump it together with the samples whenever entries change.
// P1 owns this versioned base table and its comparison samples
// (testdata/memory_samples.json and testdata/memory_relevance.json). It contains
// general Chinese learning/device wording normalisation only; per-question
// phrases and project-specific aliases (confirmed by P4 with the user per
// project/material version and added to MemoryCandidate.Tags by the host) must
// not be baked into this table. Aliases affect relevance only; they never grant
// or change authorization.
const MemoryAliasVersion = 2

// memoryAliasTable is the version-2 base vocabulary: warning wording plus
// general learning/device synonyms. Entries normalise colloquial or alternate
// terminology to canonical wording without encoding test questions.
var memoryAliasTable = map[string]string{
	"报警": "告警",
	"警报": "告警",
	"漏报": "缺测",
	"漏测": "缺测",
	"更正": "修正",
	"修改": "修正",
	"掉网": "断线",
	"断网": "断线",
	"掉线": "断线",
	"火车": "高铁",
}

// MemoryAliases returns a copy of the base vocabulary so callers cannot mutate
// the ranker's table.
func MemoryAliases() map[string]string {
	out := make(map[string]string, len(memoryAliasTable))
	for k, v := range memoryAliasTable {
		out[k] = v
	}
	return out
}

// expandMemoryAliases applies the base table deterministically: longest keys
// first, then lexical order. This keeps overlapping entries independent of Go
// map iteration order. The table is fixed per MemoryAliasVersion.
func expandMemoryAliases(s string) string {
	if s == "" {
		return s
	}
	keys := make([]string, 0, len(memoryAliasTable))
	for k := range memoryAliasTable {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		li, lj := len([]rune(keys[i])), len([]rune(keys[j]))
		if li != lj {
			return li > lj
		}
		return keys[i] < keys[j]
	})
	for _, k := range keys {
		s = strings.ReplaceAll(s, k, memoryAliasTable[k])
	}
	return s
}
