package buffer

import (
	"errors"
	"fmt"
	"unicode/utf8"
)

// chunkSize bounds the pieces a loaded file is cut into, so that splitting a
// piece (which counts newlines in it) never scans more than this many bytes.
const chunkSize = 64 << 10

var (
	// ErrStale means the edits were computed against an older version.
	ErrStale = errors.New("buffer: stale version")
	// ErrRange means an edit lies outside the document.
	ErrRange = errors.New("buffer: edit out of range")
	// ErrOrder means edits are unsorted or overlap.
	ErrOrder = errors.New("buffer: edits unsorted or overlapping")
)

// Edit replaces bytes [Start, End) with Text. Start == End inserts;
// empty Text deletes.
type Edit struct {
	Start, End int
	Text       []byte
}

// Buffer is a mutable document owned by a single goroutine.
type Buffer struct {
	st      store
	root    *node
	version uint64
}

// New creates a buffer holding content. The buffer takes ownership of
// content: the caller must not modify it afterwards.
func New(content []byte) *Buffer {
	b := &Buffer{st: store{orig: content}}
	var ps []piece
	for start := 0; start < len(content); {
		end := chunkEnd(content, start)
		ps = append(ps, piece{
			src:    srcOrig,
			author: AuthorFile,
			start:  start,
			length: end - start,
			lines:  countNL(content[start:end]),
		})
		start = end
	}
	b.root = build(ps)
	return b
}

// chunkEnd picks where the chunk starting at start ends: after the last
// newline within chunkSize if there is one, otherwise on a rune boundary.
func chunkEnd(data []byte, start int) int {
	end := start + chunkSize
	if end >= len(data) {
		return len(data)
	}
	for i := end - 1; i > start+chunkSize/2; i-- {
		if data[i] == '\n' {
			return i + 1
		}
	}
	for end > start+1 && !utf8.RuneStart(data[end]) {
		end--
	}
	return end
}

func countNL(b []byte) int {
	n := 0
	for _, c := range b {
		if c == '\n' {
			n++
		}
	}
	return n
}

// Version is incremented by every Apply that changes the buffer.
func (b *Buffer) Version() uint64 { return b.version }

// Len is the document length in bytes.
func (b *Buffer) Len() int { return size(b.root) }

// Snapshot returns an immutable view of the current state in O(1).
func (b *Buffer) Snapshot() Snapshot {
	return Snapshot{st: b.st, root: b.root, version: b.version}
}

// Apply applies edits atomically and returns the new version. Offsets in all
// edits refer to the document before any of them is applied; edits must be
// sorted by Start and must not overlap (several inserts at one offset are
// allowed and keep their order). Either all edits apply or none do.
func (b *Buffer) Apply(author Author, edits ...Edit) (uint64, error) {
	if err := b.validate(edits); err != nil {
		return b.version, err
	}
	changed := false
	for i := len(edits) - 1; i >= 0; i-- {
		e := edits[i]
		if e.Start == e.End && len(e.Text) == 0 {
			continue
		}
		b.replace(e.Start, e.End, e.Text, author)
		changed = true
	}
	if changed {
		b.version++
	}
	return b.version, nil
}

// ApplyAt is Apply guarded by an expected version: it fails with ErrStale if
// the buffer changed since the caller read version.
func (b *Buffer) ApplyAt(version uint64, author Author, edits ...Edit) (uint64, error) {
	if version != b.version {
		return b.version, fmt.Errorf("%w: have %d, edits based on %d", ErrStale, b.version, version)
	}
	return b.Apply(author, edits...)
}

// Restore makes the buffer's content equal to a snapshot taken from this
// same buffer earlier (undo/redo). Text added since stays in the add buffer,
// so restoring is O(1). It counts as a change and bumps the version.
func (b *Buffer) Restore(s Snapshot) {
	if len(s.st.add) > len(b.st.add) || len(s.st.orig) != len(b.st.orig) {
		panic("buffer: Restore with a snapshot of another buffer")
	}
	b.root = s.root
	b.version++
}

// Insert is a convenience for a single insertion.
func (b *Buffer) Insert(off int, text []byte, author Author) error {
	_, err := b.Apply(author, Edit{Start: off, End: off, Text: text})
	return err
}

// Delete is a convenience for a single deletion of [start, end).
func (b *Buffer) Delete(start, end int, author Author) error {
	_, err := b.Apply(author, Edit{Start: start, End: end})
	return err
}

func (b *Buffer) validate(edits []Edit) error {
	n := b.Len()
	prevEnd := 0
	for i, e := range edits {
		if e.Start < 0 || e.Start > e.End || e.End > n {
			return fmt.Errorf("%w: edit %d [%d,%d) in document of %d bytes", ErrRange, i, e.Start, e.End, n)
		}
		if e.Start < prevEnd {
			return fmt.Errorf("%w: edit %d starts at %d before previous end %d", ErrOrder, i, e.Start, prevEnd)
		}
		prevEnd = e.End
	}
	return nil
}

// replace swaps [start, end) for text. Typing is coalesced: text appended
// right after the previous insertion by the same author extends that piece
// instead of adding a new one.
func (b *Buffer) replace(start, end int, text []byte, author Author) {
	l, r := b.st.split(b.root, start)
	if end > start {
		_, r = b.st.split(r, end-start)
	}
	if len(text) == 0 {
		b.root = join2(l, r)
		return
	}

	at := len(b.st.add)
	b.st.add = append(b.st.add, text...)
	np := piece{src: srcAdd, author: author, start: at, length: len(text), lines: countNL(text)}

	if l != nil {
		l2, last := splitLast(l)
		if last.src == srcAdd && last.author == author && last.start+last.length == at {
			last.length += np.length
			last.lines += np.lines
			b.root = join(l2, last, r)
			return
		}
	}
	b.root = join(l, np, r)
}
