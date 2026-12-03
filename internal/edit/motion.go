package edit

// Motions return the target offset of moving from pos. They follow vim's
// definitions; keymaps decide whether a motion moves, extends or feeds an
// operator.

// NextWordStart is vim's w (W when big): the start of the next word. Empty
// lines count as words. It returns the end of text when there is no next
// word.
func NextWordStart(s Text, pos int, big bool) int {
	p := pos
	if c := classAt(s, p, big); c == clsWord || c == clsPunct {
		for classAt(s, p, big) == c {
			p = Next(s, p)
		}
	}
	for {
		switch classAt(s, p, big) {
		case clsSpace:
			p = Next(s, p)
			continue
		case clsNewline:
			p = Next(s, p)
			if classAt(s, p, big) == clsNewline {
				return p // empty line
			}
			continue
		}
		return p
	}
}

// WordEnd is vim's e (E when big): the last character of the current or
// next word, moving at least one character.
func WordEnd(s Text, pos int, big bool) int {
	return WordEndFrom(s, Next(s, pos), big)
}

// WordEndFrom skips blanks starting at p itself and returns the last
// character of the word found there.
func WordEndFrom(s Text, p int, big bool) int {
	for {
		c := classAt(s, p, big)
		if c == clsEOF {
			return ClampNormal(s, p)
		}
		if c != clsSpace && c != clsNewline {
			break
		}
		p = Next(s, p)
	}
	c := classAt(s, p, big)
	for {
		q := Next(s, p)
		if q == p || classAt(s, q, big) != c {
			return p
		}
		p = q
	}
}

// PrevWordStart is vim's b (B when big).
func PrevWordStart(s Text, pos int, big bool) int {
	if pos <= 0 {
		return 0
	}
	p := Prev(s, pos)
	for p > 0 {
		switch classAt(s, p, big) {
		case clsSpace:
			p = Prev(s, p)
			continue
		case clsNewline:
			if r, _ := RuneBefore(s, p); r == '\n' {
				return p // empty line
			}
			p = Prev(s, p)
			continue
		}
		break
	}
	c := classAt(s, p, big)
	for p > 0 {
		q := Prev(s, p)
		if classAt(s, q, big) != c {
			break
		}
		p = q
	}
	return p
}

// FindChar is vim's f/t (forward) and F/T (backward) on the current line.
// till stops one character short of the match. ok is false when there are
// fewer than count matches.
func FindChar(s Text, pos int, ch rune, count int, forward, till bool) (int, bool) {
	start, end := LineStart(s, pos), LineEnd(s, pos)
	p := pos
	for i := 0; i < count; i++ {
		for {
			if forward {
				p = Next(s, p)
				if p >= end {
					return pos, false
				}
			} else {
				if p <= start {
					return pos, false
				}
				p = Prev(s, p)
			}
			if r, _ := RuneAt(s, p); r == ch {
				break
			}
		}
	}
	if till {
		if forward {
			p = Prev(s, p)
		} else {
			p = Next(s, p)
		}
	}
	return p, true
}

// Vertical moves count lines down (negative: up) keeping the rune column
// goal (pass -1 to use pos's column). It returns the target and the goal to
// keep for the next vertical move.
func Vertical(s Text, pos, count, goal int) (int, int) {
	if goal < 0 {
		goal = Column(s, pos)
	}
	line := min(max(LineOf(s, pos)+count, 0), LastLine(s))
	return AtColumn(s, line, goal), goal
}

// GotoLine returns the first non-blank of line (0-based, clamped).
func GotoLine(s Text, line int) int {
	line = min(max(line, 0), LastLine(s))
	start, _ := s.LineStart(line)
	return FirstNonBlank(s, start)
}
