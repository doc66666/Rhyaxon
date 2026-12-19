// Package learning implements role 1's local learning sources, retrieval and
// share drafts for Rhyaxon's v1 contracts. It depends only on the Go standard
// library and internal/contracts.
//
// Scope (v1 first slice):
//   - L1: import local Markdown, plain text and CSV sources into a collection;
//     record provenance, content digest, version state and sampling interval.
//   - L2: Index, Search, ResolveCitation and Remove with a replaceable local
//     term-frequency baseline; no external embedding or retrieval service.
//   - Provider: expose learning.search as a read-only contracts.Provider.
//   - Draft: Export only the selected rows and columns of a pinned immutable
//     revision and return deterministic CSV bytes plus an opaque artifact.
//
// Security boundaries: only files the user explicitly indexes are stored;
// visibility and version filtering happen before ranking; source paths and
// local-only columns never appear in citations or exported bytes; access and
// content digests are checked again on every invocation and citation lookup.
// The learning module never approves sharing, schedules peers or hands local
// context to a model.
package learning
