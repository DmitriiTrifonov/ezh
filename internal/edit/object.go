package edit

// Text objects return a half-open byte range [start, end) around pos.

// WordObject is iw/aw (iW/aW when big). Inner selects the run of same-class
// characters under pos; around adds trailing blanks, or leading blanks when
// there are none after the word.
func WordObject(s Text, pos int, big, inner bool) (start, end int, ok bool) {
	if s.Len() == 0 {
		return 0, 0, false
	}
	c := classAt(s, pos, big)
	if c == clsNewline || c == clsEOF {
		return pos, pos, false
	}
	start, end = runAround(s, pos, c, big)
	if inner {
		return start, end, true
	}
	if c == clsSpace {
		// aw on blanks: the blanks plus the following word.
		if n := classAt(s, end, big); n == clsWord || n == clsPunct {
			_, end = runAround(s, end, n, big)
		}
		return start, end, true
	}
	if classAt(s, end, big) == clsSpace {
		_, end = runAround(s, end, clsSpace, big)
	} else if start > 0 && classAt(s, Prev(s, start), big) == clsSpace {
		start, _ = runAround(s, Prev(s, start), clsSpace, big)
	}
	return start, end, true
}

func runAround(s Text, pos int, c class, big bool) (int, int) {
	start, end := pos, pos
	for start > 0 && classAt(s, Prev(s, start), big) == c {
		start = Prev(s, start)
	}
	for classAt(s, end, big) == c {
		end = Next(s, end)
	}
	return start, end
}

// QuoteObject is i"/a" for quote character q on the current line. It uses
// the quote pair containing pos, or the first pair after pos.
func QuoteObject(s Text, pos int, q rune, inner bool) (start, end int, ok bool) {
	var quotes []int
	for p, e := LineStart(s, pos), LineEnd(s, pos); p < e; p = Next(s, p) {
		if r, _ := RuneAt(s, p); r == q {
			if prev, _ := RuneBefore(s, p); prev == '\\' {
				continue
			}
			quotes = append(quotes, p)
		}
	}
	for i := 0; i+1 < len(quotes); i += 2 {
		open, closing := quotes[i], quotes[i+1]
		if pos <= closing {
			if inner {
				return open + 1, closing, true
			}
			return open, closing + 1, true
		}
	}
	return pos, pos, false
}

// PairObject is i(/a( and friends: the innermost open/close pair enclosing
// pos (pos may be on either bracket).
func PairObject(s Text, pos int, open, closing rune, inner bool) (start, end int, ok bool) {
	o := -1
	if r, _ := RuneAt(s, pos); r == open {
		o = pos
	} else {
		depth := 0
		if r == closing {
			depth = -1 // the closing bracket under pos is ours
		}
		for p := pos; p > 0; {
			p = Prev(s, p)
			switch r, _ := RuneAt(s, p); r {
			case closing:
				depth++
			case open:
				if depth == 0 {
					o = p
				} else {
					depth--
				}
			}
			if o >= 0 {
				break
			}
		}
	}
	if o < 0 {
		return pos, pos, false
	}
	depth := 0
	for p := Next(s, o); p < s.Len(); p = Next(s, p) {
		switch r, _ := RuneAt(s, p); r {
		case open:
			depth++
		case closing:
			if depth == 0 {
				if inner {
					return o + 1, p, true
				}
				return o, p + 1, true
			}
			depth--
		}
	}
	return pos, pos, false
}

// Object dispatches a text object by its vim key (w W " ' ` ( ) b [ ] { } B < >).
func Object(s Text, pos int, key rune, inner bool) (int, int, bool) {
	switch key {
	case 'w':
		return WordObject(s, pos, false, inner)
	case 'W':
		return WordObject(s, pos, true, inner)
	case '"', '\'', '`':
		return QuoteObject(s, pos, key, inner)
	case '(', ')', 'b':
		return PairObject(s, pos, '(', ')', inner)
	case '[', ']':
		return PairObject(s, pos, '[', ']', inner)
	case '{', '}', 'B':
		return PairObject(s, pos, '{', '}', inner)
	case '<', '>':
		return PairObject(s, pos, '<', '>', inner)
	}
	return pos, pos, false
}
