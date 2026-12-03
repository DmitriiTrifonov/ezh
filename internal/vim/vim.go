package vim

import (
	"bytes"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
)

// Vim is the default keymap: operator, then motion or text object.
type Vim struct {
	common
}

func (v *Vim) Name() string { return "vim" }

func (v *Vim) EnterSelection() {
	v.pending = nil
	for _, r := range v.ed.Sels() {
		if !r.Collapsed() {
			v.mode = Visual
			return
		}
	}
}

type vimCmd struct {
	reg    rune
	count  int
	op     string // d c y
	key    string // motion or action
	arg    rune   // f/t/r argument or text object key
	obj    bool   // text object
	inner  bool
	double bool // dd cc yy
	repeat bool // ; or , repeating the last f/t/F/T
}

func (v *Vim) Feed(key string) {
	v.record(key)
	if v.mode == Insert {
		v.insertKey(key)
		return
	}
	if a, ok := arrows[key]; ok {
		key = a
	}
	v.pending = append(v.pending, key)
	c, st := v.parse(v.pending)
	switch st {
	case more:
		return
	case bad:
		v.pending = nil
		return
	}
	v.pending = nil
	v.exec(c)
}

var vimActions = map[string]bool{
	"x": true, "X": true, "D": true, "C": true, "s": true, "S": true, "Y": true,
	"i": true, "a": true, "I": true, "A": true, "o": true, "O": true,
	"p": true, "P": true, "u": true, "<C-r>": true, ".": true, "r": true,
	"v": true, "V": true, "<Esc>": true, "J": true, "~": true, "*": true, "#": true,
}

var visualActions = map[string]bool{
	"<Esc>": true, "v": true, "V": true, "o": true, "x": true, "r": true, "J": true, "~": true,
}

func (v *Vim) parse(keys []string) (vimCmd, status) {
	var c vimCmd
	i := 0
	finish := func(n int) (vimCmd, status) {
		if n == len(keys) {
			return c, done
		}
		return c, bad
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
	visual := v.mode == Visual || v.mode == VisualLine
	k := keys[i]
	if k == "d" || k == "c" || k == "y" || k == ">" || k == "<" {
		c.op = k
		i++
		if visual {
			return finish(i)
		}
		n, j := digits(keys, i)
		if n > 0 {
			c.count = n1(c.count) * n
		}
		i = j
		if i >= len(keys) {
			return c, more
		}
		k = keys[i]
		if k == c.op {
			c.double = true
			return finish(i + 1)
		}
	}
	if (c.op != "" || visual) && (k == "i" || k == "a") {
		if i+1 >= len(keys) {
			return c, more
		}
		c.obj, c.inner, c.arg = true, k == "i", keyRune(keys[i+1])
		return finish(i + 2)
	}
	if k == "g" {
		if i+1 >= len(keys) {
			return c, more
		}
		i++
		k = "g" + keys[i]
	}
	if k == ";" || k == "," {
		key, arg, ok := v.findRepeat(k)
		if !ok {
			return c, bad
		}
		c.key, c.arg, c.repeat = key, arg, true
		return finish(i + 1)
	}
	if m, ok := motions[k]; ok && k != "gh" && k != "gs" && k != "gl" {
		c.key = k
		if m.arg {
			if i+1 >= len(keys) {
				return c, more
			}
			i++
			if c.arg = keyRune(keys[i]); c.arg == 0 {
				return c, bad
			}
		}
		return finish(i + 1)
	}
	if c.op != "" {
		return c, bad
	}
	if (visual && visualActions[k]) || (!visual && vimActions[k]) {
		c.key = k
		if k == "r" {
			if i+1 >= len(keys) {
				return c, more
			}
			i++
			if c.arg = keyRune(keys[i]); c.arg == 0 {
				return c, bad
			}
		}
		return finish(i + 1)
	}
	return c, bad
}

func (v *Vim) exec(c vimCmd) {
	visual := v.mode == Visual || v.mode == VisualLine
	switch {
	case visual && c.op != "":
		v.visualOp(c)
	case c.op != "":
		v.operator(c)
	case c.obj: // visual: select the object
		v.ed.Map(func(s edit.Text, r edit.Range) edit.Range {
			start, end, ok := edit.Object(s, r.Head, c.arg, c.inner)
			if !ok || end <= start {
				return r
			}
			return edit.Range{Anchor: start, Head: edit.Prev(s, end), Goal: -1}
		})
	case motions[c.key].valid():
		v.move(c)
	default:
		v.action(c)
	}
}

// target runs the motion of c from r.
func (v *Vim) target(c vimCmd, key string, s edit.Text, r edit.Range, op bool) (int, int, bool) {
	m := motions[key]
	if m.arg && !c.repeat {
		v.lastFind.key, v.lastFind.arg = key, c.arg
	}
	if c.repeat && (key == "t" || key == "T") {
		// Repeating t from just before the character would find it again.
		if key == "t" {
			r.Head = edit.Next(s, r.Head)
		} else {
			r.Head = edit.Prev(s, r.Head)
		}
	}
	return m.run(v.ed, s, r, c.count, c.arg, op)
}

func (v *Vim) move(c vimCmd) {
	visual := v.mode != Normal
	v.ed.Map(func(s edit.Text, r edit.Range) edit.Range {
		pos, goal, ok := v.target(c, c.key, s, r, false)
		if !ok {
			return r
		}
		pos = edit.ClampNormal(s, pos)
		if visual {
			r.Head, r.Goal = pos, goal
			return r
		}
		nr := edit.Cursor(pos)
		nr.Goal = goal
		return nr
	})
}

// operator runs d/c/y with a motion, a text object or doubled (dd).
func (v *Vim) operator(c vimCmd) {
	s := v.ed.Text()
	var spans []edit.Span
	for _, r := range v.ed.Sels() {
		switch {
		case c.double:
			last := min(edit.LineOf(s, r.Head)+n1(c.count)-1, edit.LastLine(s))
			end, _ := s.LineStart(last)
			spans = append(spans, edit.LineSpan(s, r.Head, end))
		case c.obj:
			if start, end, ok := edit.Object(s, r.Head, c.arg, c.inner); ok && end > start {
				spans = append(spans, edit.Span{Start: start, End: end})
			}
		default:
			key := c.key
			// cw on a word behaves like ce, as in vim.
			if c.op == "c" && (key == "w" || key == "W") {
				if ch, n := edit.RuneAt(s, r.Head); n > 0 && ch != ' ' && ch != '\t' && ch != '\n' {
					if c.key == "W" {
						key = "E"
					} else {
						key = "e"
					}
				}
			}
			m := motions[key]
			pos, _, ok := v.target(c, key, s, r, true)
			if !ok {
				continue
			}
			sp := motionSpan(s, r.Head, pos, m.kind)
			// dw at the end of a line stops before the newline.
			if key == "w" || key == "W" {
				if i := bytes.IndexByte(s.Slice(sp.Start, sp.End), '\n'); i > 0 {
					sp.End = sp.Start + i
				}
			}
			spans = append(spans, sp)
		}
	}
	if len(spans) == 0 {
		return
	}
	v.apply(c.op, c.reg, spans)
}

func (v *Vim) visualOp(c vimCmd) {
	s := v.ed.Text()
	var spans []edit.Span
	for _, r := range v.ed.Sels() {
		if v.mode == VisualLine {
			spans = append(spans, edit.LineSpan(s, r.Lo(), r.Hi()))
		} else {
			spans = append(spans, edit.SelSpan(s, r))
		}
	}
	v.mode = Normal
	v.apply(c.op, c.reg, spans)
}

func (v *Vim) apply(op string, reg rune, spans []edit.Span) {
	ed := v.ed
	switch op {
	case "d":
		ed.Begin()
		ed.Delete(spans, reg)
		ed.ClampNormal()
		ed.End()
		v.finish(true)
	case "y":
		ed.Yank(spans, reg)
		s := ed.Text()
		sels := ed.Sels()
		for i, sp := range spans {
			if i < len(sels) && (!sp.Linewise || sels[i].Lo() < sp.Start || sels[i].Hi() >= sp.End) {
				sels[i] = edit.Cursor(edit.ClampNormal(s, sp.Start))
			} else if i < len(sels) {
				sels[i] = edit.Cursor(sels[i].Head)
			}
		}
		ed.SetSels(sels)
		v.mode = Normal
		v.finish(false)
	case ">", "<":
		ed.Begin()
		dir := 1
		if op == "<" {
			dir = -1
		}
		ed.Indent(spans, dir)
		s := ed.Text()
		first := spans[0].Start
		for _, sp := range spans {
			first = min(first, sp.Start)
		}
		ed.SetSels([]edit.Range{edit.Cursor(edit.ClampNormal(s, edit.FirstNonBlank(s, edit.LineStart(s, min(first, s.Len())))))})
		ed.End()
		v.mode = Normal
		v.finish(true)
	case "c":
		ed.Begin()
		ed.Yank(spans, reg)
		s := ed.Text()
		for i, sp := range spans {
			if sp.Linewise { // cc keeps the (now empty) line and its indentation
				if r, _ := edit.RuneBefore(s, sp.End); r == '\n' && sp.End > sp.Start {
					spans[i].End--
				}
				spans[i].Start = min(edit.FirstNonBlank(s, sp.Start), spans[i].End)
				spans[i].Linewise = false
			}
		}
		ed.Delete(spans, '_')
		v.mode = Insert
		v.inChange = true
	}
}

func (v *Vim) action(c vimCmd) {
	ed := v.ed
	visual := v.mode != Normal
	if visual && c.key == "o" { // swap the ends of the selection
		ed.Map(func(_ edit.Text, r edit.Range) edit.Range {
			r.Anchor, r.Head = r.Head, r.Anchor
			return r
		})
		return
	}
	switch c.key {
	case "x":
		if visual {
			v.visualOp(vimCmd{op: "d", reg: c.reg})
			return
		}
		v.operator(vimCmd{op: "d", key: "l", count: c.count, reg: c.reg})
	case "X":
		v.operator(vimCmd{op: "d", key: "h", count: c.count, reg: c.reg})
	case "D":
		v.operator(vimCmd{op: "d", key: "$", count: c.count, reg: c.reg})
	case "C":
		v.operator(vimCmd{op: "c", key: "$", count: c.count, reg: c.reg})
	case "s":
		v.operator(vimCmd{op: "c", key: "l", count: c.count, reg: c.reg})
	case "S":
		v.operator(vimCmd{op: "c", double: true, count: c.count, reg: c.reg})
	case "Y":
		v.operator(vimCmd{op: "y", double: true, count: c.count, reg: c.reg})
	case "i", "a", "I", "A", "o", "O":
		v.startInsert(c.key)
	case "p", "P":
		ed.Begin()
		ed.Paste(c.reg, c.key == "p", c.count)
		ed.ClampNormal()
		ed.End()
		v.finish(true)
	case "u":
		for range n1(c.count) {
			ed.Undo()
		}
		ed.ClampNormal()
	case "<C-r>":
		for range n1(c.count) {
			ed.Redo()
		}
		ed.ClampNormal()
	case ".":
		v.repeat(v.Feed)
	case "r":
		v.replace(c)
	case "J":
		ed.Begin()
		ed.JoinLines(n1(c.count))
		ed.End()
		v.mode = Normal
		v.finish(true)
	case "~":
		v.toggleCase(c)
	case "*", "#":
		s := ed.Text()
		w := wordUnder(s, v.primaryHead())
		if w == "" {
			return
		}
		re, err := edit.CompileSearch(edit.WordPattern(w))
		if err != nil {
			return
		}
		ed.Registers().SetSearch(re, c.key == "*")
		v.move(vimCmd{key: "n", count: c.count})
	case "v", "V":
		want := Visual
		if c.key == "V" {
			want = VisualLine
		}
		if v.mode == want {
			v.exitVisual()
		} else {
			v.mode = want
		}
	case "<Esc>":
		if visual {
			v.exitVisual()
		}
	}
}

func (v *Vim) exitVisual() {
	v.ed.Map(func(_ edit.Text, r edit.Range) edit.Range { return edit.Cursor(r.Head) })
	v.mode = Normal
}

func (v *Vim) replace(c vimCmd) {
	ed := v.ed
	s := ed.Text()
	var spans []edit.Span
	for _, r := range ed.Sels() {
		if v.mode != Normal {
			spans = append(spans, edit.SelSpan(s, r))
			continue
		}
		end, lineEnd := r.Head, edit.LineEnd(s, r.Head)
		for range n1(c.count) {
			if end >= lineEnd {
				return // not enough characters: vim does nothing
			}
			end = edit.Next(s, end)
		}
		spans = append(spans, edit.Span{Start: r.Head, End: end})
	}
	ed.Begin()
	ed.ReplaceChars(spans, c.arg)
	ed.Map(func(_ edit.Text, r edit.Range) edit.Range {
		if v.mode != Normal {
			return edit.Cursor(r.Lo())
		}
		return edit.Cursor(r.Head)
	})
	ed.End()
	v.mode = Normal
	v.finish(true)
}

func (v *Vim) primaryHead() int {
	sels := v.ed.Sels()
	return sels[len(sels)-1].Head
}

// toggleCase is ~: on count characters from the cursor (moving past them),
// or on the selection in visual mode.
func (v *Vim) toggleCase(c vimCmd) {
	ed := v.ed
	s := ed.Text()
	var spans []edit.Span
	for _, r := range ed.Sels() {
		if v.mode != Normal {
			sp := edit.SelSpan(s, r)
			if v.mode == VisualLine {
				sp = edit.LineSpan(s, r.Lo(), r.Hi())
			}
			spans = append(spans, sp)
			continue
		}
		end, lineEnd := r.Head, edit.LineEnd(s, r.Head)
		for i := 0; i < n1(c.count) && end < lineEnd; i++ {
			end = edit.Next(s, end)
		}
		spans = append(spans, edit.Span{Start: r.Head, End: end})
	}
	ed.Begin()
	ed.MapText(spans, edit.ToggleCase)
	s = ed.Text()
	ed.Map(func(_ edit.Text, r edit.Range) edit.Range {
		if v.mode != Normal {
			return edit.Cursor(r.Lo())
		}
		p := r.Head
		for i := 0; i < n1(c.count) && p < edit.LastChar(s, p); i++ {
			p = edit.Next(s, p)
		}
		return edit.Cursor(edit.ClampNormal(s, p))
	})
	ed.End()
	v.mode = Normal
	v.finish(true)
}
