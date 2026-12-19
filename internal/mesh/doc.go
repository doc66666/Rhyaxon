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
//   - a fresh authenticated connection per RPC, with bounded resend on
//     transport failure using the same immutable Request;
//   - explicit offline/direct observations for mesh.peers.
//
// Not implemented here: mDNS, discovery, NAT traversal, relays/Lighthouses,
// QUIC, long-lived multiplexed streams, offline store-and-forward queues,
// Android or media. Those belong to later role 2 milestones. No local Rhyax
// HTTP endpoint is opened or proxied by this package.
package mesh
