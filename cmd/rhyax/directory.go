package main

import (
	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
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
	ChatEpoch   string `json:"chatEpoch,omitempty"`
	ChatVersion uint64 `json:"chatVersion,omitempty"`
	NodeVersion uint64 `json:"nodeVersion,omitempty"`
	ReadCount   uint64 `json:"readCount,omitempty"`
	Incoming    uint64 `json:"incoming,omitempty"`
	c.VisiblePeer
	Subject    string         `json:"subject"`
	ObservedAt int64          `json:"observedAt,omitempty"`
	Connected  bool           `json:"connected"`
	Tier       string         `json:"tier"`
	Shares     []bridge.Share `json:"shares,omitempty"`
}
type localNetwork struct {
	WAN       any             `json:"wan,omitempty"`
	Transfers []transferView  `json:"transfers,omitempty"`
	Mirrors   []localPeer     `json:"mirrors,omitempty"`
	Peers     []localPeer     `json:"peers"`
	Stats     networkCounters `json:"stats"`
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
