package vim

import (
	"bytes"
	"regexp"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
)

// Select is the Helix/Kakoune-style keymap: motions select, actions act on
// the selection. Visual mode is "extend": motions move only the head.
type Select struct {
	common
	lineSel bool // the selections were made by x and are whole lines
}

func (k *Select) Name() string { return "select" }

func (k *Select) EnterSelection() {
	k.pending = nil
	k.lineSel = false
}

type selCmd struct {
	reg   rune
	count int
	key   string
	arg   rune
	inner bool // mi / ma
}

func (k *Select) Feed(key string) {
	k.record(key)
	if k.mode == Insert {
		k.insertKey(key)
		return
	}
	if a, ok := arrows[key]; ok {
		key = a
	}
	k.pending = append(k.pending, key)
	c, st := k.parse(k.pending)
	switch st {
	case more:
		return
	case bad:
		k.pending = nil
		return
	}
	k.pending = nil
	k.exec(c)
}

var selectActions = map[string]bool{
	"x": true, "%": true, ";": true, "<A-;>": true, "C": true,
	"d": true, "c": true, "y": true, "p": true, "P": true,
	"i": true, "a": true, "I": true, "A": true, "o": true, "O": true,
	"u": true, "U": true, ".": true, "v": true, "<Esc>": true,
	"n": true, "N": true, "*": true, "J": true, "~": true, ">": true, "<": true,
}

func (k *Select) parse(keys []string) (selCmd, status) {
	var c selCmd
	i := 0
	finish := func(n int) (selCmd, status) {
		if n == len(keys) {
			return c, done
		}
		return c, bad
	}
	argAt := func(j int) status {
		if j >= len(keys) {
			return more
		}
		if c.arg = keyRune(keys[j]); c.arg == 0 {
			return bad
		}
		return done
	}
	if keys[0] == `"` {
		if len(keys) < 2 {
			return c, more
		}
		if c.reg = keyRune(keys[1]); c.reg == 0 {
			return c, bad
		}
		i = 2
	}
	c.count, i = digits(keys, i)
	if i >= len(keys) {
		return c, more
	}
	switch c.key = keys[i]; c.key {
	case "g":
		if i+1 >= len(keys) {
			return c, more
		}
		c.key = "g" + keys[i+1]
		if _, ok := motions[c.key]; !ok {
			return c, bad
		}
		return finish(i + 2)
	case "m":
		if i+1 >= len(keys) {
			return c, more
		}
		if keys[i+1] != "i" && keys[i+1] != "a" {
			return c, bad
		}
		c.inner = keys[i+1] == "i"
		if st := argAt(i + 2); st != done {
			return c, st
		}
		return finish(i + 3)
	case "f", "t", "F", "T", "r":
		if st := argAt(i + 1); st != done {
			return c, st
		}
		return finish(i + 2)
	}
	switch c.key {
	case "h", "j", "k", "l", "w", "W", "e", "E", "b", "B":
		return finish(i + 1)
	}
	if selectActions[c.key] {
		return finish(i + 1)
	}
	return c, bad
}

func (k *Select) exec(c selCmd) {
	ed := k.ed
	extend := k.mode == Visual
	switch c.key {
	case "h", "j", "k", "l", "gg", "ge", "gh", "gl", "gs":
		k.lineSel = false
		m := motions[c.key]
		ed.Map(func(s edit.Text, r edit.Range) edit.Range {
			pos, goal, ok := m.fn(s, r, c.count, 0, false)
			if !ok {
				return r
			}
			pos = edit.ClampNormal(s, pos)
			if extend {
				r.Head, r.Goal = pos, goal
				return r
			}
			nr := edit.Cursor(pos)
			nr.Goal = goal
			return nr
		})
	case "w", "W", "e", "E", "b", "B":
		k.lineSel = false
		ed.Map(func(s edit.Text, r edit.Range) edit.Range { return wordSelect(s, r, c.key, c.count, extend) })
	case "f", "t", "F", "T":
		k.lineSel = false
		m := motions[c.key]
		ed.Map(func(s edit.Text, r edit.Range) edit.Range {
			pos, _, ok := m.fn(s, r, c.count, c.arg, false)
			if !ok {
				return r
			}
			if extend {
				r.Head = pos
				return r
			}
			return edit.Range{Anchor: r.Head, Head: pos, Goal: -1}
		})
	case "m":
		k.lineSel = false
		ed.Map(func(s edit.Text, r edit.Range) edit.Range {
			start, end, ok := edit.Object(s, r.Head, c.arg, c.inner)
			if !ok || end <= start {
				return r
			}
			return edit.Range{Anchor: start, Head: edit.Prev(s, end), Goal: -1}
		})
	case "x":
		k.lineSel = true
		ed.Map(func(s edit.Text, r edit.Range) edit.Range {
			for range n1(c.count) {
				r = lineSelect(s, r)
			}
			return r
		})
	case "%":
		k.lineSel = false
		s := ed.Text()
		ed.SetSels([]edit.Range{{Anchor: 0, Head: edit.ClampNormal(s, s.Len()), Goal: -1}})
	case ";":
		ed.Map(func(_ edit.Text, r edit.Range) edit.Range { return edit.Cursor(r.Head) })
	case "<A-;>":
		ed.Map(func(_ edit.Text, r edit.Range) edit.Range {
			r.Anchor, r.Head = r.Head, r.Anchor
			return r
		})
	case "C":
		k.copyDown()
	case "d", "c", "y":
		k.act(c)
	case "r":
		ed.Begin()
		ed.ReplaceChars(k.spans(), c.arg)
		ed.End()
		k.finish(true)
	case "p", "P":
		ed.Begin()
		ed.Paste(c.reg, c.key == "p", c.count)
		ed.ClampNormal()
		ed.End()
		k.lineSel = false
		k.finish(true)
	case "i", "a", "I", "A", "o", "O":
		k.lineSel = false
		k.startInsert(c.key)
	case "u":
		for range n1(c.count) {
			ed.Undo()
		}
		ed.ClampNormal()
	case "U":
		for range n1(c.count) {
			ed.Redo()
		}
		ed.ClampNormal()
	case ".":
		k.repeat(k.Feed)
	case "n", "N":
		k.searchSelect(c.key == "n", c.count, extend)
	case "*":
		s := ed.Text()
		sels := ed.Sels()
		r := sels[len(sels)-1]
		pat := ""
		if r.Collapsed() {
			if w := wordUnder(s, r.Head); w != "" {
				pat = edit.WordPattern(w)
			}
		} else {
			sp := edit.SelSpan(s, r)
			pat = regexp.QuoteMeta(string(s.Slice(sp.Start, sp.End)))
		}
		if re, err := edit.CompileSearch(pat); err == nil && pat != "" {
			ed.Registers().SetSearch(re, true)
		}
	case "J":
		ed.Begin()
		ed.JoinLines(1)
		ed.End()
		k.lineSel = false
		k.finish(true)
	case "~":
		ed.Begin()
		ed.MapText(k.spans(), edit.ToggleCase)
		k.clampEnd()
		ed.End()
		k.finish(true)
	case ">", "<":
		dir := 1
		if c.key == "<" {
			dir = -1
		}
		ed.Begin()
		for range n1(c.count) {
			ed.Indent(k.spans(), dir)
		}
		k.clampEnd()
		ed.End()
		k.finish(true)
	case "v":
		if k.mode == Visual {
			k.mode = Normal
		} else {
			k.mode = Visual
		}
	case "<Esc>":
		k.mode = Normal
	}
}

// spans are the selections as operator spans; x-made selections are
// linewise.
func (k *Select) spans() []edit.Span {
	s := k.ed.Text()
	var out []edit.Span
	for _, r := range k.ed.Sels() {
		sp := edit.SelSpan(s, r)
		sp.Linewise = k.lineSel
		out = append(out, sp)
	}
	return out
}

func (k *Select) act(c selCmd) {
	ed := k.ed
	spans := k.spans()
	k.lineSel = false
	switch c.key {
	case "y":
		ed.Yank(spans, c.reg)
		k.finish(false)
	case "d":
		ed.Begin()
		ed.Delete(spans, c.reg)
		ed.ClampNormal()
		ed.End()
		k.mode = Normal
		k.finish(true)
	case "c":
		ed.Begin()
		ed.Yank(spans, c.reg)
		s := ed.Text()
		for i, sp := range spans {
			if sp.Linewise {
				if r, _ := edit.RuneBefore(s, sp.End); r == '\n' && sp.End > sp.Start {
					spans[i].End--
				}
				spans[i].Linewise = false
			}
		}
		ed.Delete(spans, edit.BlackHole)
		k.mode = Insert
		k.inChange = true
	}
}

// wordSelect implements w/e/b and their WORD forms: select from the cursor
// over the next (or previous) word; with extend only the head moves.
func wordSelect(s edit.Text, r edit.Range, key string, count int, extend bool) edit.Range {
	big := key == "W" || key == "E" || key == "B"
	forward := key != "b" && key != "B"

	from := r.Head
	// Continue past the current head when the selection already covers a
	// word in this direction, or when extending.
	if !r.Collapsed() || extend {
		if forward && (extend || r.Head >= r.Anchor) {
			from = edit.Next(s, r.Head)
		} else if !forward && (extend || r.Head <= r.Anchor) {
			from = edit.Prev(s, r.Head)
		}
	}
	if from >= s.Len() && forward {
		return r
	}

	head := from
	for i := range n1(count) {
		p := head
		if i > 0 {
			if forward {
				p = edit.Next(s, head)
			} else {
				p = edit.Prev(s, head)
			}
		}
		switch key {
		case "w", "W":
			t := edit.NextWordStart(s, p, big)
			// Do not run over the end of the line.
			if j := bytes.IndexByte(s.Slice(p, t), '\n'); j > 0 {
				t = p + j
			}
			head = max(edit.Prev(s, t), p)
		case "e", "E":
			head = edit.WordEndFrom(s, p, big)
		default:
			head = edit.PrevWordStart(s, edit.Next(s, p), big)
		}
	}
	head = edit.ClampNormal(s, head)
	if extend {
		r.Head, r.Goal = head, -1
		return r
	}
	return edit.Range{Anchor: edit.ClampNormal(s, from), Head: head, Goal: -1}
}

// lineSelect selects the line(s) under r, or extends a whole-line selection
// by one line.
func lineSelect(s edit.Text, r edit.Range) edit.Range {
	lineEndIncl := func(p int) int {
		if end := edit.LineEnd(s, p); end < s.Len() {
			return end // include the '\n'
		}
		return edit.ClampNormal(s, s.Len())
	}
	lo, hi := r.Lo(), r.Hi()
	full := lo == edit.LineStart(s, lo) && hi == lineEndIncl(hi)
	if full {
		if next := edit.Next(s, hi); next < s.Len() {
			hi = lineEndIncl(next)
		}
	} else {
		lo, hi = edit.LineStart(s, lo), lineEndIncl(hi)
	}
	return edit.Range{Anchor: lo, Head: hi, Goal: -1}
}

// copyDown adds a selection on the line below the last one, at the same
// columns (Helix C).
func (k *Select) copyDown() {
	s := k.ed.Text()
	sels := k.ed.Sels()
	last := sels[len(sels)-1]
	line := edit.LineOf(s, last.Hi()) + 1
	if line > edit.LastLine(s) {
		return
	}
	a := edit.ClampNormal(s, edit.AtColumn(s, line, edit.Column(s, last.Anchor)))
	h := edit.ClampNormal(s, edit.AtColumn(s, line, edit.Column(s, last.Head)))
	k.ed.SetSels(append(sels, edit.Range{Anchor: a, Head: h, Goal: -1}))
}

// searchSelect selects the next (or previous) match of the last search;
// in extend mode the match is added as one more selection.
func (k *Select) searchSelect(next bool, count int, extend bool) {
	ed := k.ed
	re, fw := ed.Registers().Search()
	if re == nil {
		return
	}
	s := ed.Text()
	sels := ed.Sels()
	r := sels[len(sels)-1]
	forward := fw == next
	p := r.Hi()
	if !forward {
		p = r.Lo()
	}
	var start, end int
	for range n1(count) {
		var ok bool
		start, end, _, ok = edit.SearchFrom(s, re, p, forward)
		if !ok {
			return
		}
		p = start
	}
	m := edit.Range{Anchor: start, Head: max(edit.Prev(s, end), start), Goal: -1}
	if end == start {
		m = edit.Cursor(edit.ClampNormal(s, start))
	}
	k.lineSel = false
	if extend {
		ed.SetSels(append(sels, m))
		return
	}
	ed.SetSels([]edit.Range{m})
}

// clampEnd keeps selection ends off the end of text without moving them off
// a newline (whole-line selections end on one).
func (k *Select) clampEnd() {
	k.ed.Map(func(s edit.Text, r edit.Range) edit.Range {
		if n := s.Len(); n > 0 {
			r.Anchor, r.Head = min(r.Anchor, edit.Prev(s, n)), min(r.Head, edit.Prev(s, n))
		}
		return r
	})
}
