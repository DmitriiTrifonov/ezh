package edit

import (
	"slices"
	"strings"
	"unicode"

	"github.com/DmitriiTrifonov/ezh/internal/buffer"
)

// SetIndent sets one level of indentation ("\t" or spaces) and the display
// width of a tab, used to unindent lines indented with spaces.
func (e *Editor) SetIndent(unit string, tabWidth int) {
	if unit == "" {
		unit = "\t"
	}
	e.indent, e.indentWidth = unit, max(tabWidth, 1)
}

// IndentUnit returns one level of indentation.
func (e *Editor) IndentUnit() string { return e.indent }

// leading returns the indentation of the line containing off.
func leading(s Text, off int) string {
	start := LineStart(s, off)
	return string(s.Slice(start, FirstNonBlank(s, off)))
}

var pairs = map[rune]rune{'{': '}', '(': ')', '[': ']'}

// InsertNewline breaks the line at every insertion point keeping its
// indentation (insert mode <CR>, o, O). After an opening bracket it indents
// one more level; between a pair of brackets it puts the closing one on a
// line of its own.
func (e *Editor) InsertNewline() {
	s := e.Text()
	spans := make([]Span, len(e.sels))
	texts := make([]string, len(e.sels))
	offs := make([]int, len(e.sels))
	for i, r := range e.sels {
		p := r.Head
		ind := leading(s, p)
		if start := LineStart(s, p); p-start < len(ind) {
			ind = ind[:p-start] // breaking inside the indentation
		}
		before := rune(0)
		for q := p; q > LineStart(s, p); {
			q = Prev(s, q)
			if c, _ := RuneAt(s, q); c != ' ' && c != '\t' {
				before = c
				break
			}
		}
		after, _ := RuneAt(s, p)
		t := "\n" + ind
		if closer, ok := pairs[before]; ok {
			t += e.indent
			if after == closer {
				offs[i] = len(t)
				t += "\n" + ind
			}
		}
		if offs[i] == 0 {
			offs[i] = len(t)
		}
		spans[i] = Span{Start: p, End: p}
		texts[i] = t
	}
	pos := e.replace(spans, texts)
	sels := make([]Range, len(pos))
	for i, p := range pos {
		sels[i] = Cursor(p + offs[i])
	}
	e.SetSels(sels)
}

// ClearBlankIndent removes the indentation left on lines that stayed empty,
// for every insertion point at the end of a whitespace-only line (leaving
// insert mode after o, like vim's autoindent).
func (e *Editor) ClearBlankIndent() {
	s := e.Text()
	var edits []buffer.Edit
	for _, r := range e.sels {
		start, end := LineStart(s, r.Head), LineEnd(s, r.Head)
		if r.Head == end && end > start && FirstNonBlank(s, start) == end {
			edits = append(edits, buffer.Edit{Start: start, End: end})
		}
	}
	if len(edits) > 0 {
		_ = e.applyKeep(e.author, edits)
	}
}

// lines returns the sorted, distinct line numbers spans touch.
func lines(s Text, spans []Span) []int {
	var out []int
	for _, sp := range spans {
		last := sp.End
		if last > sp.Start {
			last = Prev(s, last)
		}
		for l := LineOf(s, sp.Start); l <= LineOf(s, last); l++ {
			out = append(out, l)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Indent shifts the lines spans touch one level right (dir > 0) or left.
// Empty lines are not indented. Selections move with the text.
func (e *Editor) Indent(spans []Span, dir int) {
	s := e.Text()
	var edits []buffer.Edit
	for _, l := range lines(s, spans) {
		start, _ := s.LineStart(l)
		end, _ := s.LineEnd(l)
		if dir > 0 {
			if end > start {
				edits = append(edits, buffer.Edit{Start: start, End: start, Text: []byte(e.indent)})
			}
			continue
		}
		n := 0
		if c, _ := RuneAt(s, start); c == '\t' {
			n = 1
		} else {
			limit := e.indentWidth
			if e.indent != "\t" {
				limit = len(e.indent)
			}
			for n < limit && start+n < end {
				if c, _ := RuneAt(s, start+n); c != ' ' {
					break
				}
				n++
			}
		}
		if n > 0 {
			edits = append(edits, buffer.Edit{Start: start, End: start + n})
		}
	}
	if len(edits) > 0 {
		_ = e.applyKeep(e.author, edits)
	}
}

// JoinLines joins the line of every selection with the next one (or all
// lines a selection covers, or count lines in all), like vim's J: the
// newline and the next line's indentation become one space, or nothing
// when the next line is empty or starts with ')'. Each selection becomes a
// cursor on the last join.
func (e *Editor) JoinLines(count int) {
	s := e.Text()
	last := LastLine(s)
	var spans []Span
	var texts []string
	var owner []int // selection of each join
	done := map[int]bool{}
	for i, r := range e.sels {
		first := LineOf(s, r.Lo())
		end := max(LineOf(s, r.Hi()), first+max(count-1, 1))
		for l := first; l < min(end, last+1) && l < last; l++ {
			if done[l] {
				continue
			}
			done[l] = true
			nl, _ := s.LineEnd(l)
			next := nl + 1
			fnb := FirstNonBlank(s, next)
			sep := " "
			prev, _ := RuneBefore(s, nl)
			nc, _ := RuneAt(s, fnb)
			if fnb == LineEnd(s, next) || nc == ')' || prev == ' ' || prev == '\t' || nl == LineStart(s, nl) {
				sep = ""
			}
			spans = append(spans, Span{Start: nl, End: fnb})
			texts = append(texts, sep)
			owner = append(owner, i)
		}
	}
	if len(spans) == 0 {
		return
	}
	shift := func(p int) int { // where p goes after the joins
		delta := 0
		for j, sp := range spans {
			switch {
			case p < sp.Start:
				return p + delta
			case p < sp.End:
				return sp.Start + delta
			}
			delta += len(texts[j]) - (sp.End - sp.Start)
		}
		return p + delta
	}
	moved := make([]Range, len(e.sels))
	for i, r := range e.sels {
		moved[i] = Range{Anchor: shift(r.Anchor), Head: shift(r.Head), Goal: -1}
	}
	pos := e.replace(spans, texts)
	cur := map[int]int{}
	for j, p := range pos {
		cur[owner[j]] = p
	}
	s = e.Text()
	sels := make([]Range, 0, len(e.sels))
	for i, r := range moved {
		if p, ok := cur[i]; ok {
			r = Cursor(p)
		}
		r.Anchor, r.Head = ClampNormal(s, r.Anchor), ClampNormal(s, r.Head)
		sels = append(sels, r)
	}
	e.SetSels(sels)
}

// MapText replaces the text of every span by fn of it (case changes).
// Selections move with the text.
func (e *Editor) MapText(spans []Span, fn func(string) string) {
	s := e.Text()
	var edits []buffer.Edit
	for _, sp := range normalizeSpans(spans) {
		old := string(s.Slice(sp.Start, sp.End))
		if t := fn(old); t != old {
			edits = append(edits, buffer.Edit{Start: sp.Start, End: sp.End, Text: []byte(t)})
		}
	}
	if len(edits) == 0 {
		return
	}
	for _, ed := range edits {
		if len(ed.Text) != ed.End-ed.Start {
			_ = e.applyKeep(e.author, edits)
			return
		}
	}
	// Same lengths: selections stay exactly where they are.
	e.change(func() {
		if _, err := e.buf.Apply(e.author, edits...); err != nil {
			panic("edit: invalid edit: " + err.Error())
		}
	})
}

// OpenAbove opens a line above every selection's first line with the same
// indentation and puts an insertion point on it (vim O).
func (e *Editor) OpenAbove() {
	s := e.Text()
	spans := make([]Span, len(e.sels))
	texts := make([]string, len(e.sels))
	for i, r := range e.sels {
		start := LineStart(s, r.Lo())
		spans[i] = Span{Start: start, End: start}
		texts[i] = leading(s, start) + "\n"
	}
	spans, texts = dedupeSpans(spans, texts)
	pos := e.replace(spans, texts)
	sels := make([]Range, len(pos))
	for i, p := range pos {
		sels[i] = Cursor(p + len(texts[i]) - 1)
	}
	e.SetSels(sels)
}

// dedupeSpans drops repeated empty spans at the same place (two cursors on
// one line open one line).
func dedupeSpans(spans []Span, texts []string) ([]Span, []string) {
	outS, outT := spans[:0:0], texts[:0:0]
	for i, sp := range spans {
		if n := len(outS); n > 0 && outS[n-1] == sp {
			continue
		}
		outS, outT = append(outS, sp), append(outT, texts[i])
	}
	return outS, outT
}

// ToggleCase swaps upper and lower case.
func ToggleCase(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsUpper(r) {
			return unicode.ToLower(r)
		}
		return unicode.ToUpper(r)
	}, s)
}
