// Package buffer implements the text buffer: a piece table whose pieces live
// in a persistent (immutable, path-copying) AVL tree.
//
// Design (docs/ARCHITECTURE.md, sections 5 and 13):
//
//   - Text is stored in two byte slices: the original file (read-only) and an
//     append-only add buffer. A piece points into one of them.
//   - Pieces are kept in order in a balanced tree. Every node caches the byte
//     length and newline count of its subtree, so offset and line lookups and
//     edits are O(log n).
//   - The tree is never mutated: an edit builds new nodes along one path and
//     shares the rest. A Snapshot is therefore just a root pointer plus the
//     buffer slices, taken in O(1) and safe to read from any goroutine while
//     the owner keeps editing. This is what lets LSP sync, tree-sitter,
//     search and agents work on a consistent view off the core goroutine.
//   - Every piece records its Author, so the UI can show which lines an agent
//     wrote and agent edits can be reviewed or undone separately.
//   - Every Apply bumps the buffer Version. ApplyAt rejects edits computed
//     against an older version (ErrStale), which is how agent edits avoid
//     overwriting text the human changed in the meantime.
//
// Offsets are byte offsets into UTF-8 text; lines are 0-based and separated
// by '\n' only (a preceding '\r' stays part of the line's content). Callers
// are responsible for not splitting a UTF-8 sequence with an edit.
//
// A Buffer is not safe for concurrent use: it belongs to the core goroutine.
// Snapshots are immutable and safe for concurrent use.
package buffer
