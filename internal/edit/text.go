// Package edit is the keymap-independent editing core: selections, motions,
// text objects, registers, operators and undo history.
//
// Both keymaps (vim and select, see package vim) are thin translators from
// keys to calls into this package (docs/ARCHITECTURE.md, section 5).
//
// Selections use the inclusive character model of Kakoune/Helix: a Range
// covers the characters from Lo to Hi including the character starting at
// Hi, so a collapsed Range is a one-character block cursor. In insert mode a
// collapsed Range is an insertion point between characters instead.
// Positions are byte offsets at rune starts; columns count runes.
package edit

import (
	"unicode"
	"unicode/utf8"

	"github.com/DmitriiTrifonov/ezh/internal/buffer"
)

// Text is the read-only view motions and text objects work on.
type Text = buffer.Snapshot

// RuneAt decodes the rune starting at off; size is 0 at the end of text.
func RuneAt(s Text, off int) (r rune, size int) {
	if off < 0 || off >= s.Len() {
		return 0, 0
	}
	var b [utf8.UTFMax]byte
	n := 0
	s.Chunks(off, min(off+utf8.UTFMax, s.Len()), func(_ int, d []byte) bool {
		n += copy(b[n:], d)
		return true
	})
	return utf8.DecodeRune(b[:n])
}

// RuneBefore decodes the rune ending at off; size is 0 at the start.
func RuneBefore(s Text, off int) (r rune, size int) {
	if off <= 0 || off > s.Len() {
		return 0, 0
	}
	lo := max(0, off-utf8.UTFMax)
	var b [utf8.UTFMax]byte
	n := 0
	s.Chunks(lo, off, func(_ int, d []byte) bool {
		n += copy(b[n:], d)
		return true
	})
	return utf8.DecodeLastRune(b[:n])
}

// Next returns the offset after the rune at off (off itself at the end).
func Next(s Text, off int) int {
	_, n := RuneAt(s, off)
	return off + n
}

// Prev returns the offset of the rune before off (0 at the start).
func Prev(s Text, off int) int {
	_, n := RuneBefore(s, off)
	return off - n
}

// LineOf returns the 0-based line containing off.
func LineOf(s Text, off int) int {
	line, _, _ := s.Position(min(max(off, 0), s.Len()))
	return line
}

// LineStart returns the offset of the first byte of the line containing off.
func LineStart(s Text, off int) int {
	start, _ := s.LineStart(LineOf(s, off))
	return start
}

// LineEnd returns the offset of the '\n' ending the line containing off, or
// the end of text on the last line.
func LineEnd(s Text, off int) int {
	end, _ := s.LineEnd(LineOf(s, off))
	return end
}

// LastLine is the last line a cursor may be on: a trailing newline does not
// start a line of its own, as in vim.
func LastLine(s Text) int {
	last := s.LineCount() - 1
	if last > 0 {
		if r, _ := RuneBefore(s, s.Len()); r == '\n' {
			last--
		}
	}
	return last
}

// Column counts runes between the line start and off.
func Column(s Text, off int) int {
	return utf8.RuneCount(s.Slice(LineStart(s, off), off))
}

// AtColumn returns the offset of rune column col on line, clamped to the
// line end.
func AtColumn(s Text, line, col int) int {
	p, _ := s.LineStart(line)
	end, _ := s.LineEnd(line)
	for ; col > 0 && p < end; col-- {
		p = Next(s, p)
	}
	return p
}

// FirstNonBlank returns the first non-space, non-tab offset on the line
// containing off (the line end if the line is blank).
func FirstNonBlank(s Text, off int) int {
	p, end := LineStart(s, off), LineEnd(s, off)
	for p < end {
		if r, _ := RuneAt(s, p); r != ' ' && r != '\t' {
			break
		}
		p = Next(s, p)
	}
	return p
}

// LastChar returns the offset of the last character before the line end, or
// the line start for an empty line.
func LastChar(s Text, off int) int {
	start, end := LineStart(s, off), LineEnd(s, off)
	if end > start {
		return Prev(s, end)
	}
	return start
}

// ClampNormal moves a block cursor onto a character: not past the end of
// text and not onto the '\n' of a non-empty line.
func ClampNormal(s Text, p int) int {
	p = min(max(p, 0), s.Len())
	if p == s.Len() && p > 0 {
		p = Prev(s, p)
	}
	if r, _ := RuneAt(s, p); r == '\n' && p > LineStart(s, p) {
		p = Prev(s, p)
	}
	return p
}

type class int

const (
	clsEOF class = iota
	clsNewline
	clsSpace
	clsWord
	clsPunct
)

func classOf(r rune, size int, big bool) class {
	switch {
	case size == 0:
		return clsEOF
	case r == '\n':
		return clsNewline
	case unicode.IsSpace(r):
		return clsSpace
	case big, r == '_', unicode.IsLetter(r), unicode.IsDigit(r):
		return clsWord
	default:
		return clsPunct
	}
}

func classAt(s Text, off int, big bool) class {
	r, n := RuneAt(s, off)
	return classOf(r, n, big)
}
