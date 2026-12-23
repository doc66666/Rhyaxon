// Package mesh implements role 2's first independently testable network slice.
//
// The package deliberately owns only transport and directory concerns:
// device identities, short-lived pairing invitations, a pinned trust store,
// mutually authenticated TLS connections, versioned request frames and the
// filtered mesh.peers capability. It does not interpret task receipts or keep
// a second task ledger. Accept/Lookup/Cancel are delegated to the injected
// contracts.Executor, which remains the authority for grants, task scope and
// idempotency.
//
// Scope of this slice:
//   - real Ed25519 identities and Ed25519 signatures over pairing records;
//   - real TLS 1.3 with client and server certificates bound to pinned keys;
//     ephemeral certificates renew before expiry under a lock while the
//     long-term device key and trust pins stay unchanged;
//   - one-shot authenticated RPC connections with bounded resend using the
//     same immutable Request;
//   - a separate persistent multiplexed TLS session (ALPN
//     "rhyaxon-mesh-mux/v1") with priority scheduling, per-stream windows/ACKs,
//     reset/cancel, task_events and artifact/resume streams used with
//     bridge.Inbox.StageStream in tests;
//   - explicit offline/direct observations for mesh.peers.
//
// Role 2 also includes an early N2 slice: signed monotonic address updates,
// optional IPv4 multicast LAN beacons that only refresh already pinned peers,
// local peer revocation with persisted tombstones and active mux closure, and
// reconnect to a restarted peer's announced address.
//
// For host connection pools, Node.Snapshot and Node.Subscribe expose local
// non-dialing state and lifecycle/address/revocation notifications; Session
// State/Reserve/CloseIfIdle let the host atomically retire an idle session
// without racing a just-started or in-flight stream.
//
// Not implemented here: mDNS-compatible advertisements, libp2p, NAT traversal,
// relays/Lighthouses, QUIC, offline store-and-forward queues, WebRTC/ICE media
// capture/transport, Android or host UI wiring. Those belong to later role 2
// milestones. No local Rhyax HTTP endpoint is opened or proxied by this package.
package mesh
