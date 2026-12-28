// Package memorysync is role 2's review draft for carrying signed Synapse
// memory metadata over an already authenticated mesh peer session.
//
// Status: EXPERIMENTAL MESSAGE DRAFT, not wired into Node, Transport,
// contracts.Catalog, mesh.peers, task receipts, or any runtime. Nothing in
// this package opens a socket, broadcasts memory, indexes content, selects a
// retriever, writes preferences, or treats labels as authorization.
//
// Scope:
//   - a source device signs a minimal index record (title/tags, scope,
//     version, digest, expiry) without sending the body or embeddings;
//   - the source signs a complete, monotonically versioned revocation
//     watermark snapshot; receivers persist it and refuse rollback/equivocation;
//   - reconnect exchanges revocations before index entries, and entries whose
//     state is older than the receiver's revocation epoch are refused;
//   - on-demand origin fetch has a signed request context and a source-signed
//     response bound to requester, scope, version and digest.
//
// Host policy (role 4) remains authoritative for which scopes/memories a
// principal may see or load, lifecycle, deletion of derived copies and the
// decision to internalize an experience. Role 2 only frames and authenticates
// these records. See README.md and testdata/*.json for the reviewed samples.
package memorysync
