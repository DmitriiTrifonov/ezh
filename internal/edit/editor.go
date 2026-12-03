package edit

import (
	"slices"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/buffer"
)

// Range is a selection. See the package comment for the inclusive model.
type Range struct {
	Anchor, Head int
	Goal         int // sticky rune column for vertical moves; -1 when unset
}

// Cursor is a collapsed range at pos.
func Cursor(pos int) Range { return Range{Anchor: pos, Head: pos, Goal: -1} }

func (r Range) Lo() int         { return min(r.Anchor, r.Head) }
func (r Range) Hi() int         { return max(r.Anchor, r.Head) }
func (r Range) Collapsed() bool { return r.Anchor == r.Head }

// Span is a half-open byte range an operator acts on.
type Span struct {
	Start, End int
	Linewise   bool
}

// Register holds yanked text: one value per selection.
type Register struct {
	Values   []string
	Linewise bool
}

// DefaultRegister is the unnamed register; BlackHole discards.
const (
	DefaultRegister = '"'
	BlackHole       = '_'
)

type state struct {
	snap buffer.Snapshot
	sels []Range
}

// Editor applies editing operations to one buffer on behalf of one author.
// Like the buffer, it belongs to the core goroutine.
type Editor struct {
	buf    *buffer.Buffer
	author buffer.Author
	sels   []Range
	regs   *Registers

	undo, redo  []state
	indent      string // one level of indentation: "\t" or spaces
	indentWidth int    // display width of a tab, for unindenting spaces

	open   bool  // an undo group is open
	dirty  bool  // the open group changed the buffer
	before state // state when the open group began
}

// New creates an editor with one cursor at the start of buf.
func New(buf *buffer.Buffer, author buffer.Author) *Editor {
	return &Editor{buf: buf, author: author, sels: []Range{Cursor(0)}, regs: NewRegisters(), indent: "\t", indentWidth: 4}
}

// Text returns the current snapshot.
func (e *Editor) Text() Text { return e.buf.Snapshot() }

// Sels returns a copy of the selections, sorted by position.
func (e *Editor) Sels() []Range { return slices.Clone(e.sels) }

// AppendSels appends the selections to dst (no allocation when dst has
// room): the render path uses it every frame.
func (e *Editor) AppendSels(dst []Range) []Range { return append(dst, e.sels...) }

// SetSels replaces the selections; they are sorted and overlapping ones are
// merged. An empty list leaves the selections unchanged.
func (e *Editor) SetSels(sels []Range) {
	if len(sels) == 0 {
		return
	}
	sels = slices.Clone(sels)
	slices.SortFunc(sels, func(a, b Range) int { return a.Lo() - b.Lo() })
	out := sels[:1]
	for _, r := range sels[1:] {
		last := &out[len(out)-1]
		if r.Lo() <= last.Hi() {
			lo, hi := last.Lo(), max(last.Hi(), r.Hi())
			*last = Range{Anchor: lo, Head: hi, Goal: -1}
			continue
		}
		out = append(out, r)
	}
	e.sels = out
}

// Map replaces every selection by fn's result.
func (e *Editor) Map(fn func(s Text, r Range) Range) {
	s := e.Text()
	out := make([]Range, len(e.sels))
	for i, r := range e.sels {
		out[i] = fn(s, r)
	}
	e.SetSels(out)
}

// ClampNormal puts every selection end on a character (normal mode).
func (e *Editor) ClampNormal() {
	e.Map(func(s Text, r Range) Range {
		r.Anchor, r.Head = ClampNormal(s, r.Anchor), ClampNormal(s, r.Head)
		return r
	})
}

// SelSpan is the text covered by a selection in normal mode.
func SelSpan(s Text, r Range) Span {
	return Span{Start: r.Lo(), End: Next(s, r.Hi())}
}

// LineSpan covers whole lines from the line of lo to the line of hi,
// including the final newline when there is one.
func LineSpan(s Text, lo, hi int) Span {
	start := LineStart(s, lo)
	end := LineEnd(s, hi)
	if end < s.Len() {
		end++
	}
	return Span{Start: start, End: end, Linewise: true}
}

// Register returns the content of register name.
func (e *Editor) Register(name rune) Register {
	r, _ := e.regs.Get(name)
	return r
}

// SetRegister stores a register value (also used for the system clipboard
// bridge later).
func (e *Editor) SetRegister(name rune, r Register) { e.regs.Set(name, r) }

// Registers returns the register set; SetRegisters shares one between the
// editors of a session so yank in one buffer pastes in another.
func (e *Editor) Registers() *Registers     { return e.regs }
func (e *Editor) SetRegisters(r *Registers) { e.regs = r }

// Yank copies spans into register name.
func (e *Editor) Yank(spans []Span, name rune) {
	if name == BlackHole {
		return
	}
	s := e.Text()
	reg := Register{}
	for _, sp := range spans {
		v := string(s.Slice(sp.Start, sp.End))
		if sp.Linewise {
			reg.Linewise = true
			if !strings.HasSuffix(v, "\n") {
				v += "\n"
			}
		}
		reg.Values = append(reg.Values, v)
	}
	if name == 0 {
		name = DefaultRegister
	}
	e.regs.Set(name, reg)
	if name != DefaultRegister && e.regs.name(name) != e.regs.name(DefaultRegister) {
		e.regs.Set(DefaultRegister, reg)
	}
}

// Delete yanks spans into register name and removes them. Each selection
// collapses to its span's start; after a linewise delete it goes to the
// first non-blank of the line that took the deleted lines' place.
func (e *Editor) Delete(spans []Span, name rune) {
	e.Yank(spans, name)
	s := e.Text()
	spans = normalizeSpans(spans)
	for i, sp := range spans {
		// Deleting the last lines of a file without a trailing newline also
		// removes the newline before them, so no empty line is left behind.
		if sp.Linewise && sp.End == s.Len() && sp.Start > 0 {
			if r, _ := RuneBefore(s, sp.End); r != '\n' {
				spans[i].Start = Prev(s, sp.Start)
			}
		}
	}
	spans = normalizeSpans(spans) // eating a newline may join neighbours
	pos := e.replace(spans, nil)
	s = e.Text()
	sels := make([]Range, len(pos))
	for i, p := range pos {
		if spans[i].Linewise {
			p = FirstNonBlank(s, p)
		}
		sels[i] = Cursor(p)
	}
	e.SetSels(sels)
}

// Paste inserts register name count times after (or before) every
// selection. Linewise text goes below (or above) the line. The cursor lands
// on the last pasted character, or the first non-blank of the first pasted
// line for linewise text.
func (e *Editor) Paste(name rune, after bool, count int) {
	if name == 0 {
		name = DefaultRegister
	}
	reg, ok := e.regs.Get(name)
	if !ok {
		return
	}
	count = max(count, 1)
	s := e.Text()
	spans := make([]Span, len(e.sels))
	texts := make([]string, len(e.sels))
	for i, r := range e.sels {
		v := strings.Join(reg.Values, "\n")
		if len(reg.Values) == len(e.sels) {
			v = reg.Values[i]
		}
		v = strings.Repeat(v, count)
		var at int
		switch {
		case reg.Linewise && after:
			at = LineEnd(s, r.Hi())
			if at < s.Len() {
				at++
			} else {
				v = "\n" + strings.TrimSuffix(v, "\n")
			}
		case reg.Linewise:
			at = LineStart(s, r.Lo())
		case after:
			at = r.Hi()
			if c, _ := RuneAt(s, at); c != '\n' {
				at = Next(s, at)
			}
		default:
			at = r.Lo()
		}
		spans[i] = Span{Start: at, End: at}
		texts[i] = v
	}
	pos := e.replace(spans, texts)
	s = e.Text()
	sels := make([]Range, len(pos))
	for i, p := range pos {
		switch {
		case reg.Linewise:
			first := p
			if strings.HasPrefix(texts[i], "\n") {
				first++
			}
			sels[i] = Cursor(FirstNonBlank(s, first))
		default:
			sels[i] = Cursor(Prev(s, p+len(texts[i])))
		}
	}
	e.SetSels(sels)
}

// ReplaceChars replaces every character in spans, except newlines, with ch.
// Selections stay as they are (byte lengths may change, so they are
// re-clamped).
func (e *Editor) ReplaceChars(spans []Span, ch rune) {
	s := e.Text()
	spans = normalizeSpans(spans)
	texts := make([]string, len(spans))
	for i, sp := range spans {
		var b strings.Builder
		for _, r := range string(s.Slice(sp.Start, sp.End)) {
			if r == '\n' {
				b.WriteRune(r)
			} else {
				b.WriteRune(ch)
			}
		}
		texts[i] = b.String()
	}
	pos := e.replace(spans, texts)
	s = e.Text()
	sels := make([]Range, len(pos))
	for i, p := range pos {
		sels[i] = Range{Anchor: p, Head: Prev(s, p+len(texts[i])), Goal: -1}
	}
	e.SetSels(sels)
}

// InsertText inserts text at every insertion point (insert mode) and moves
// the points after it.
func (e *Editor) InsertText(text string) {
	spans := make([]Span, len(e.sels))
	texts := make([]string, len(e.sels))
	for i, r := range e.sels {
		spans[i] = Span{Start: r.Head, End: r.Head}
		texts[i] = text
	}
	pos := e.replace(spans, texts)
	sels := make([]Range, len(pos))
	for i, p := range pos {
		sels[i] = Cursor(p + len(text))
	}
	e.SetSels(sels)
}

// Backspace deletes the character before every insertion point.
func (e *Editor) Backspace() {
	s := e.Text()
	var spans []Span
	for _, r := range e.sels {
		if r.Head > 0 {
			spans = append(spans, Span{Start: Prev(s, r.Head), End: r.Head})
		}
	}
	e.deleteAtPoints(spans)
}

// DeleteForward deletes the character after every insertion point.
func (e *Editor) DeleteForward() {
	s := e.Text()
	var spans []Span
	for _, r := range e.sels {
		if r.Head < s.Len() {
			spans = append(spans, Span{Start: r.Head, End: Next(s, r.Head)})
		}
	}
	e.deleteAtPoints(spans)
}

func (e *Editor) deleteAtPoints(spans []Span) {
	if len(spans) == 0 {
		return
	}
	pos := e.replace(normalizeSpans(spans), nil)
	sels := make([]Range, len(pos))
	for i, p := range pos {
		sels[i] = Cursor(p)
	}
	e.SetSels(sels)
}

// ApplyExternal applies edits that did not come from this editor's keys
// (the file changed on disk, later an agent) as one undo step. edits must be
// sorted and non-overlapping, as for buffer.Apply. Selections keep their
// place: a position after an edit shifts with it, a position inside a
// replaced region moves to the region's start.
func (e *Editor) ApplyExternal(author buffer.Author, edits ...buffer.Edit) error {
	if len(edits) == 0 {
		return nil
	}
	e.End()
	e.Begin()
	if err := e.applyKeep(author, edits); err != nil {
		e.open = false // nothing changed: no undo step
		return err
	}
	e.End()
	return nil
}

// applyKeep applies edits and carries the selections through them (see
// ApplyExternal). It belongs to the open undo group, if any.
func (e *Editor) applyKeep(author buffer.Author, edits []buffer.Edit) error {
	mapPos := func(p int) int {
		delta := 0
		for _, ed := range edits {
			switch {
			case p < ed.Start:
				return p + delta
			case p < ed.End:
				return ed.Start + delta
			}
			delta += len(ed.Text) - (ed.End - ed.Start)
		}
		return p + delta
	}
	var err error
	e.change(func() { _, err = e.buf.Apply(author, edits...) })
	if err != nil {
		return err
	}
	sels := make([]Range, len(e.sels))
	for i, r := range e.sels {
		sels[i] = Range{Anchor: mapPos(r.Anchor), Head: mapPos(r.Head), Goal: -1}
	}
	e.SetSels(sels)
	return nil
}

// replace swaps every span for the matching text (nil texts: delete) in one
// atomic buffer edit and returns where each span starts afterwards. spans
// must be sorted and non-overlapping.
func (e *Editor) replace(spans []Span, texts []string) []int {
	edits := make([]buffer.Edit, len(spans))
	pos := make([]int, len(spans))
	delta := 0
	for i, sp := range spans {
		var t []byte
		if texts != nil {
			t = []byte(texts[i])
		}
		edits[i] = buffer.Edit{Start: sp.Start, End: sp.End, Text: t}
		pos[i] = sp.Start + delta
		delta += len(t) - (sp.End - sp.Start)
	}
	e.change(func() {
		if _, err := e.buf.Apply(e.author, edits...); err != nil {
			panic("edit: invalid edit: " + err.Error()) // spans come from our own selections
		}
	})
	return pos
}

func normalizeSpans(spans []Span) []Span {
	spans = slices.Clone(spans)
	slices.SortFunc(spans, func(a, b Span) int { return a.Start - b.Start })
	out := spans[:0]
	for _, sp := range spans {
		if n := len(out); n > 0 && sp.Start < out[n-1].End {
			out[n-1].End = max(out[n-1].End, sp.End)
			out[n-1].Linewise = out[n-1].Linewise || sp.Linewise
			continue
		}
		out = append(out, sp)
	}
	return out
}

// Begin opens an undo group: everything until End undoes as one step.
// Nested calls are ignored.
func (e *Editor) Begin() {
	if e.open {
		return
	}
	e.open, e.dirty = true, false
	e.before = state{snap: e.buf.Snapshot(), sels: e.Sels()}
}

// End closes the undo group opened by Begin.
func (e *Editor) End() {
	if e.open && e.dirty {
		e.undo = append(e.undo, e.before)
		e.redo = nil
	}
	e.open, e.dirty = false, false
}

func (e *Editor) change(fn func()) {
	auto := !e.open
	if auto {
		e.Begin()
	}
	fn()
	e.dirty = true
	if auto {
		e.End()
	}
}

// Undo reverts the last undo group; it reports false when there is none.
func (e *Editor) Undo() bool {
	e.End()
	if len(e.undo) == 0 {
		return false
	}
	st := e.undo[len(e.undo)-1]
	e.undo = e.undo[:len(e.undo)-1]
	e.redo = append(e.redo, state{snap: e.buf.Snapshot(), sels: e.Sels()})
	e.restore(st)
	return true
}

// Redo re-applies the last undone group.
func (e *Editor) Redo() bool {
	e.End()
	if len(e.redo) == 0 {
		return false
	}
	st := e.redo[len(e.redo)-1]
	e.redo = e.redo[:len(e.redo)-1]
	e.undo = append(e.undo, state{snap: e.buf.Snapshot(), sels: e.Sels()})
	e.restore(st)
	return true
}

func (e *Editor) restore(st state) {
	e.buf.Restore(st.snap)
	e.sels = slices.Clone(st.sels)
}
