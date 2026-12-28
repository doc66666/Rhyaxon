// Package contracttest provides offline fixtures for *_test.go files only.
// It performs no real authentication, storage, retrieval or device access.
package contracttest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

type Lab struct {
	FixtureOnly     bool
	SchemaVersion   int
	Clock           time.Time
	Catalog         []c.Capability
	Query           c.SearchQuery
	ExpectedSources []string
	Request         c.Request
	Cases           []struct {
		ID     string
		Steps  []string
		Expect struct {
			Status           c.Status
			Writes, Receipts int
		}
	}

	Owner        c.Principal `json:"-"`
	Reading      c.Reading   `json:"-"`
	SearchResult c.Result    `json:"-"`
	Approved     []byte      `json:"-"`
	Dir          string      `json:"-"`
}

// Capability returns a synthetic descriptor by name.
func (l Lab) Capability(name string) c.Capability {
	for _, item := range l.Catalog {
		if item.Name == name {
			return item
		}
	}
	panic("unknown fixture capability: " + name)
}

// Load reads the same checked-in files from any package under this module.
// Each test receives independent data, including the request's artifact.
func Load(t testing.TB) Lab {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
		next := filepath.Dir(root)
		if next == root {
			t.Fatal("run this test inside the Rhyaxon module")
		}
		root = next
	}
	dir := filepath.Join(root, "docs", "plan", "lab")
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	var l Lab
	if err := json.Unmarshal(read("exchange.json"), &l); err != nil {
		t.Fatal(err)
	}
	if !l.FixtureOnly || l.SchemaVersion != c.Version || l.Request.Artifact == nil {
		t.Fatal("invalid v1 fixture")
	}
	if err := json.Unmarshal(read("sensor.json"), &l.Reading); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(read("search-result.json"), &l.SearchResult); err != nil {
		t.Fatal(err)
	}
	l.Dir = dir
	l.Approved = read("approved.csv")
	l.Owner = c.Principal{Subject: "A", Node: "A/workstation", TaskID: "T07", Audience: "owner"}
	return l
}
