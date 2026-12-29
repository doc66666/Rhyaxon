package main

import (
	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"time"
)

type planLifetime struct{}

const maxHints = 6

type networkCounters struct {
	Introductions  int   `json:"introductions"`
	FindQueries    int   `json:"findQueries"`
	RelayedQueries int   `json:"relayedQueries"`
	JoinedQueries  int   `json:"joinedQueries"`
	Dials          int   `json:"dials"`
	Reused         int   `json:"reused"`
	Evictions      int   `json:"evictions"`
	ConnectedPeak  int   `json:"peak"`
	DirectChecks   int   `json:"directChecks"`
	DirectoryBytes int64 `json:"directoryBytes"`
	WorkBytes      int64 `json:"workBytes"`
	FileBytes      int64 `json:"fileBytes"`
}
type localPeer struct {
	LastHelper     string        `json:"lastHelper,omitempty"`
	ViaAt          int64         `json:"viaAt,omitempty"`
	Sample         any           `json:"sample,omitempty"`
	measuredCost   time.Duration // local only, not part of peer identity
	directoryStale bool          // private hint for targeted renewal at submission
	ownerEpoch     string        // same-owner pairing at the time of this snapshot
	DirectFamily   string        `json:"directFamily,omitempty"`
	PunchAttempts  uint64        `json:"punchAttempts,omitempty"`
	PunchTimeouts  uint64        `json:"punchTimeouts,omitempty"`
	DisplayName    string        `json:"displayName,omitempty"`
	Legacy         bool          `json:"legacy,omitempty"`
	MapID          string        `json:"mapId,omitempty"`
	ChatEpoch      string        `json:"chatEpoch,omitempty"`
	ChatVersion    uint64        `json:"chatVersion,omitempty"`
	NodeVersion    uint64        `json:"nodeVersion,omitempty"`
	ReadCount      uint64        `json:"readCount,omitempty"`
	Incoming       uint64        `json:"incoming,omitempty"`
	c.VisiblePeer
	Subject    string         `json:"subject"`
	ObservedAt int64          `json:"observedAt,omitempty"`
	Connected  bool           `json:"connected"`
	Tier       string         `json:"tier"`
	Shares     []bridge.Share `json:"shares,omitempty"`
}
type localNetwork struct {
	Topology  []mapRow        `json:"topology,omitempty"`
	WAN       any             `json:"wan,omitempty"`
	Transfers []transferView  `json:"transfers,omitempty"`
	Mirrors   []localPeer     `json:"mirrors,omitempty"`
	Peers     []localPeer     `json:"peers"`
	Stats     networkCounters `json:"stats"`
}

// Display-only. Map identifiers are not node addresses or grant recipients.
type mapEdge struct {
	To    string `json:"to"`
	Route string `json:"route"`
}
type mapRow struct {
	Rev   uint64    `json:"rev,omitempty"`
	ID    string    `json:"id"`
	Name  string    `json:"name,omitempty"`
	Links []mapEdge `json:"links,omitempty"`
	Age   int64     `json:"age,omitempty"`
	Hops  int       `json:"hops,omitempty"`
}
type searchSpec struct {
	Tags      []string `json:"tags"`
	Kind      string   `json:"kind"`
	Limit     int      `json:"limit,omitempty"`
	localOnly bool
	automatic bool
}
type discoveryHint struct {
	Node    string `json:"node"`
	Status  string `json:"status"`
	Expires int64  `json:"expires"`
}
type discoveryResult struct {
	Hints  []discoveryHint `json:"hints"`
	Status string          `json:"status"`
}
