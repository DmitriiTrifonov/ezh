package buffer

import (
	"fmt"
	"io"
	"strings"
)

// Snapshot is an immutable view of a Buffer at one version. It is cheap to
// copy and safe for concurrent use.
type Snapshot struct {
	st      store
	root    *node
	version uint64
}

// Version of the buffer this snapshot was taken at.
func (s Snapshot) Version() uint64 { return s.version }

// Len is the document length in bytes.
func (s Snapshot) Len() int { return size(s.root) }

// LineCount is the number of lines: newlines + 1 (an empty document and a
// document ending in '\n' both have a last, empty line).
func (s Snapshot) LineCount() int { return lines(s.root) + 1 }

// Pieces is the number of pieces, a measure of fragmentation.
func (s Snapshot) Pieces() int { return count(s.root) }

// Bytes returns a copy of the whole document.
func (s Snapshot) Bytes() []byte { return s.Slice(0, s.Len()) }

// String returns the whole document.
func (s Snapshot) String() string {
	var sb strings.Builder
	sb.Grow(s.Len())
	s.Chunks(0, s.Len(), func(_ int, d []byte) bool {
		sb.Write(d)
		return true
	})
	return sb.String()
}

// Slice returns a copy of bytes [start, end), clamped to the document.
func (s Snapshot) Slice(start, end int) []byte {
	start, end = max(start, 0), min(end, s.Len())
	if start >= end {
		return []byte{}
	}
	out := make([]byte, 0, end-start)
	s.Chunks(start, end, func(_ int, d []byte) bool {
		out = append(out, d...)
		return true
	})
	return out
}

// Chunks calls fn for consecutive runs of bytes covering [start, end), with
// the document offset of each run. The runs alias internal storage and must
// not be modified. A run may end in the middle of a UTF-8 sequence.
func (s Snapshot) Chunks(start, end int, fn func(off int, data []byte) bool) {
	s.st.walkRange(s.root, 0, start, end, func(off int, d []byte, _ Author) bool {
		return fn(off, d)
	})
}

// Authors calls fn for runs of bytes in [start, end) together with who wrote
// them. Adjacent runs may share an author.
func (s Snapshot) Authors(start, end int, fn func(off, length int, a Author) bool) {
	s.st.walkRange(s.root, 0, start, end, func(off int, d []byte, a Author) bool {
		return fn(off, len(d), a)
	})
}

// WriteTo writes the document to w (used for saving).
func (s Snapshot) WriteTo(w io.Writer) (int64, error) {
	var total int64
	var err error
	s.Chunks(0, s.Len(), func(_ int, d []byte) bool {
		var n int
		n, err = w.Write(d)
		total += int64(n)
		return err == nil
	})
	return total, err
}

// LineStart returns the byte offset of the first byte of line.
func (s Snapshot) LineStart(line int) (int, error) {
	if line < 0 || line >= s.LineCount() {
		return 0, fmt.Errorf("%w: line %d of %d", ErrRange, line, s.LineCount())
	}
	return s.st.lineStart(s.root, line), nil
}

// LineEnd returns the offset of the '\n' ending line, or Len() for the last
// line.
func (s Snapshot) LineEnd(line int) (int, error) {
	if line < 0 || line >= s.LineCount() {
		return 0, fmt.Errorf("%w: line %d of %d", ErrRange, line, s.LineCount())
	}
	if line == s.LineCount()-1 {
		return s.Len(), nil
	}
	return s.st.lineStart(s.root, line+1) - 1, nil
}

// Line returns a copy of line without its terminating '\n'.
func (s Snapshot) Line(line int) ([]byte, error) {
	start, err := s.LineStart(line)
	if err != nil {
		return nil, err
	}
	end, _ := s.LineEnd(line)
	return s.Slice(start, end), nil
}

// Position converts a byte offset to a 0-based line and byte column.
func (s Snapshot) Position(off int) (line, col int, err error) {
	if off < 0 || off > s.Len() {
		return 0, 0, fmt.Errorf("%w: offset %d of %d", ErrRange, off, s.Len())
	}
	line = s.st.newlinesBefore(s.root, off)
	return line, off - s.st.lineStart(s.root, line), nil
}

// Offset converts a line and byte column to an offset. The column is
// clamped to the line's length.
func (s Snapshot) Offset(line, col int) (int, error) {
	start, err := s.LineStart(line)
	if err != nil {
		return 0, err
	}
	end, _ := s.LineEnd(line)
	return start + min(max(col, 0), end-start), nil
}
