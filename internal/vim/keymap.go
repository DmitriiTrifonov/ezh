// Package vim implements the two keymaps of ezh on top of the shared
// selection-based core in package edit (docs/ARCHITECTURE.md, section 5):
//
//   - "vim":    action, then object (dw, ci"), the default;
//   - "select": selection, then action (wd, mi"d), in the style of Helix and
//     Kakoune.
//
// Keys are strings: a single character ("d", "ж") or a name in angle
// brackets ("<Esc>", "<CR>", "<BS>", "<C-r>", "<A-;>", "<Space>").
package vim

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
)

// Mode is shown in the status line.
type Mode int

const (
	Normal Mode = iota
	Insert
	Visual     // vim: charwise visual; select: extend mode
	VisualLine // vim only
)

func (m Mode) String() string {
	return [...]string{"NORMAL", "INSERT", "VISUAL", "V-LINE"}[m]
}

// Keymap turns keys into editing operations.
type Keymap interface {
	Name() string
	Mode() Mode
	Feed(key string)
	// Pending reports a half-typed command (d, 2, "a, f …): the next key
	// belongs to it.
	Pending() bool
	// EnterSelection is called after something other than keys (the mouse)
	// set non-collapsed selections: vim enters Visual mode, select keeps
	// them as they are.
	EnterSelection()
}

// New returns the keymap called name ("vim" or "select") driving ed.
func New(name string, ed *edit.Editor) (Keymap, error) {
	switch name {
	case "vim":
		return &Vim{common: common{ed: ed}}, nil
	case "select":
		return &Select{common: common{ed: ed}}, nil
	}
	return nil, fmt.Errorf("vim: unknown keymap %q (want vim or select)", name)
}

// Keys splits notation like "d2w<Esc>" into keys.
func Keys(s string) []string {
	var keys []string
	for len(s) > 0 {
		if s[0] == '<' {
			if end := strings.IndexByte(s, '>'); end > 1 && end < 12 && isKeyName(s[1:end]) {
				keys = append(keys, s[:end+1])
				s = s[end+1:]
				continue
			}
		}
		_, n := utf8.DecodeRuneInString(s)
		keys = append(keys, s[:n])
		s = s[n:]
	}
	return keys
}

func isKeyName(n string) bool {
	if n == "" || !(n[0] >= 'A' && n[0] <= 'Z' || n[0] >= 'a' && n[0] <= 'z') {
		return false
	}
	return !strings.ContainsAny(n, " <>")
}

// FeedString feeds keys written in notation.
func FeedString(k Keymap, s string) {
	for _, key := range Keys(s) {
		k.Feed(key)
	}
}

// keyRune is the character a key types, or 0 for a non-character key.
func keyRune(k string) rune {
	switch k {
	case "<Space>":
		return ' '
	case "<Tab>":
		return '\t'
	case "<lt>":
		return '<'
	}
	if r, n := utf8.DecodeRuneInString(k); n == len(k) && n > 0 && r != utf8.RuneError {
		return r
	}
	return 0
}

var arrows = map[string]string{"<Left>": "h", "<Down>": "j", "<Up>": "k", "<Right>": "l"}

// digits reads a count starting at keys[i]; a leading 0 is not a count.
func digits(keys []string, i int) (int, int) {
	n := 0
	for i < len(keys) && len(keys[i]) == 1 && keys[i][0] >= '0' && keys[i][0] <= '9' {
		if n == 0 && keys[i] == "0" {
			break
		}
		n = n*10 + int(keys[i][0]-'0')
		i++
	}
	return n, i
}

type status int

const (
	done status = iota
	more
	bad
)

// common is what both keymaps share: the editor, insert mode and the
// recording behind "." (repeat last change).
type common struct {
	ed       *edit.Editor
	mode     Mode
	pending  []string
	inChange bool // a change spans several commands (insert session)

	lastFind struct { // the last f/t/F/T, for ; and ,
		key string
		arg rune
	}

	rec       []string // keys of the change in progress
	last      []string // keys of the last complete change
	replaying bool
}

func (c *common) Mode() Mode { return c.mode }

func (c *common) Pending() bool { return len(c.pending) > 0 }

// record must be called with every key before it is handled.
func (c *common) record(key string) {
	if c.replaying {
		return
	}
	if c.mode == Normal && len(c.pending) == 0 && !c.inChange {
		c.rec = c.rec[:0]
	}
	c.rec = append(c.rec, key)
}

// finish ends a command; changed commands become the "." target.
func (c *common) finish(changed bool) {
	if changed && !c.replaying {
		c.last = slices.Clone(c.rec)
	}
	c.inChange = false
}

func (c *common) repeat(feed func(string)) {
	if len(c.last) == 0 || c.replaying {
		return
	}
	keys := slices.Clone(c.last)
	c.replaying = true
	for _, k := range keys {
		feed(k)
	}
	c.replaying = false
}

// startInsert opens an undo group and enters insert mode. how is one of
// i a I A o O.
func (c *common) startInsert(how string) {
	ed := c.ed
	ed.Begin()
	c.inChange = true
	c.mode = Insert
	switch how {
	case "i":
		ed.Map(func(s edit.Text, r edit.Range) edit.Range { return edit.Cursor(r.Lo()) })
	case "a":
		ed.Map(func(s edit.Text, r edit.Range) edit.Range {
			if ch, _ := edit.RuneAt(s, r.Hi()); ch == '\n' && r.Collapsed() {
				return edit.Cursor(r.Hi())
			}
			return edit.Cursor(edit.Next(s, r.Hi()))
		})
	case "I":
		ed.Map(func(s edit.Text, r edit.Range) edit.Range { return edit.Cursor(edit.FirstNonBlank(s, r.Lo())) })
	case "A":
		ed.Map(func(s edit.Text, r edit.Range) edit.Range { return edit.Cursor(edit.LineEnd(s, r.Hi())) })
	case "o":
		ed.Map(func(s edit.Text, r edit.Range) edit.Range { return edit.Cursor(edit.LineEnd(s, r.Hi())) })
		ed.InsertNewline()
	case "O":
		ed.OpenAbove()
	}
}

// insertKey handles a key in insert mode.
func (c *common) insertKey(key string) {
	ed := c.ed
	switch key {
	case "<Esc>":
		ed.ClearBlankIndent()
		ed.Map(func(s edit.Text, r edit.Range) edit.Range {
			if r.Head > edit.LineStart(s, r.Head) {
				return edit.Cursor(edit.Prev(s, r.Head))
			}
			return r
		})
		ed.ClampNormal()
		ed.End()
		c.mode = Normal
		c.finish(true)
	case "<BS>":
		ed.Backspace()
	case "<Del>":
		ed.DeleteForward()
	case "<CR>", "<C-j>":
		ed.InsertNewline()
	case "<Left>", "<Right>", "<Up>", "<Down>", "<Home>", "<End>":
		ed.Map(func(s edit.Text, r edit.Range) edit.Range {
			p, goal := r.Head, -1
			switch key {
			case "<Left>":
				if p > edit.LineStart(s, p) {
					p = edit.Prev(s, p)
				}
			case "<Right>":
				if p < edit.LineEnd(s, p) {
					p = edit.Next(s, p)
				}
			case "<Up>", "<Down>":
				n := 1
				if key == "<Up>" {
					n = -1
				}
				p, goal = edit.Vertical(s, p, n, r.Goal)
			case "<Home>":
				p = edit.LineStart(s, p)
			case "<End>":
				p = edit.LineEnd(s, p)
			}
			nr := edit.Cursor(p)
			nr.Goal = goal
			return nr
		})
	default:
		if r := keyRune(key); r != 0 {
			ed.InsertText(string(r))
		}
	}
}

// motion is a cursor motion shared by both keymaps.
type motion struct {
	kind kind
	arg  bool // takes a character argument (f, t, F, T)
	// fn returns the target and the goal column (-1 unless vertical).
	// count is 0 when none was typed. op is true in operator-pending mode.
	fn func(s edit.Text, r edit.Range, count int, arg rune, op bool) (pos, goal int, ok bool)
	// sfn is used instead of fn by motions that need the editor's shared
	// state (n and N read the last search).
	sfn func(ed *edit.Editor, s edit.Text, r edit.Range, count int) (pos, goal int, ok bool)
}

func (m motion) run(ed *edit.Editor, s edit.Text, r edit.Range, count int, arg rune, op bool) (int, int, bool) {
	if m.sfn != nil {
		return m.sfn(ed, s, r, count)
	}
	return m.fn(s, r, count, arg, op)
}

func (m motion) valid() bool { return m.fn != nil || m.sfn != nil }

// searchMotion is n (forward: the direction of the last search) or N.
func searchMotion(same bool) motion {
	return motion{kind: exclusive, sfn: func(ed *edit.Editor, s edit.Text, r edit.Range, count int) (int, int, bool) {
		re, fw := ed.Registers().Search()
		if re == nil {
			return r.Head, -1, false
		}
		p := r.Head
		for range n1(count) {
			start, _, _, ok := edit.SearchFrom(s, re, p, fw == same)
			if !ok {
				return r.Head, -1, false
			}
			p = start
		}
		return p, -1, true
	}}
}

// wordUnder returns the word at pos, or "" when pos is not on a word.
func wordUnder(s edit.Text, pos int) string {
	start, end, ok := edit.Object(s, pos, 'w', true)
	if !ok || end <= start {
		return ""
	}
	w := string(s.Slice(start, end))
	if r, _ := utf8.DecodeRuneInString(w); !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_') {
		return ""
	}
	return w
}

// findRepeat maps ; and , to the last f/t/F/T; skip says the search must
// start one character further (repeating t stops before the same char).
func (c *common) findRepeat(key string) (string, rune, bool) {
	k := c.lastFind.key
	if k == "" {
		return "", 0, false
	}
	if key == "," {
		k = map[string]string{"f": "F", "F": "f", "t": "T", "T": "t"}[k]
	}
	return k, c.lastFind.arg, true
}

type kind int

const (
	exclusive kind = iota
	inclusive
	linewise
)

func n1(count int) int { return max(count, 1) }

func repeatN(count int, p int, f func(int) int) int {
	for range n1(count) {
		p = f(p)
	}
	return p
}

var motions = map[string]motion{
	"h": {kind: exclusive, arg: false, fn: func(s edit.Text, r edit.Range, count int, _ rune, _ bool) (int, int, bool) {
		start := edit.LineStart(s, r.Head)
		return repeatN(count, r.Head, func(p int) int {
			if p > start {
				return edit.Prev(s, p)
			}
			return p
		}), -1, true
	}},
	"l": {kind: exclusive, arg: false, fn: func(s edit.Text, r edit.Range, count int, _ rune, op bool) (int, int, bool) {
		limit := edit.LastChar(s, r.Head)
		if op {
			limit = edit.LineEnd(s, r.Head) // dl / x on the last character
		}
		return repeatN(count, r.Head, func(p int) int {
			if p < limit {
				return edit.Next(s, p)
			}
			return p
		}), -1, true
	}},
	"j": {kind: linewise, arg: false, fn: func(s edit.Text, r edit.Range, count int, _ rune, _ bool) (int, int, bool) {
		p, goal := edit.Vertical(s, r.Head, n1(count), r.Goal)
		return p, goal, edit.LineOf(s, p) != edit.LineOf(s, r.Head)
	}},
	"k": {kind: linewise, arg: false, fn: func(s edit.Text, r edit.Range, count int, _ rune, _ bool) (int, int, bool) {
		p, goal := edit.Vertical(s, r.Head, -n1(count), r.Goal)
		return p, goal, edit.LineOf(s, p) != edit.LineOf(s, r.Head)
	}},
	"w":  wordMotion(exclusive, func(s edit.Text, p int) int { return edit.NextWordStart(s, p, false) }),
	"W":  wordMotion(exclusive, func(s edit.Text, p int) int { return edit.NextWordStart(s, p, true) }),
	"b":  wordMotion(exclusive, func(s edit.Text, p int) int { return edit.PrevWordStart(s, p, false) }),
	"B":  wordMotion(exclusive, func(s edit.Text, p int) int { return edit.PrevWordStart(s, p, true) }),
	"e":  wordMotion(inclusive, func(s edit.Text, p int) int { return edit.WordEnd(s, p, false) }),
	"E":  wordMotion(inclusive, func(s edit.Text, p int) int { return edit.WordEnd(s, p, true) }),
	"0":  lineMotion(exclusive, edit.LineStart),
	"gh": lineMotion(exclusive, edit.LineStart),
	"^":  lineMotion(exclusive, edit.FirstNonBlank),
	"gs": lineMotion(exclusive, edit.FirstNonBlank),
	"gl": lineMotion(inclusive, edit.LastChar),
	"$": {kind: inclusive, arg: false, fn: func(s edit.Text, r edit.Range, count int, _ rune, _ bool) (int, int, bool) {
		p := r.Head
		if count > 1 {
			p, _ = edit.Vertical(s, p, count-1, -1)
		}
		return edit.LastChar(s, p), -1, true
	}},
	"gg": {kind: linewise, arg: false, fn: func(s edit.Text, _ edit.Range, count int, _ rune, _ bool) (int, int, bool) {
		return edit.GotoLine(s, count-1), -1, true
	}},
	"G": {kind: linewise, arg: false, fn: func(s edit.Text, _ edit.Range, count int, _ rune, _ bool) (int, int, bool) {
		if count == 0 {
			return edit.GotoLine(s, edit.LastLine(s)), -1, true
		}
		return edit.GotoLine(s, count-1), -1, true
	}},
	"ge": {kind: linewise, arg: false, fn: func(s edit.Text, _ edit.Range, _ int, _ rune, _ bool) (int, int, bool) {
		return edit.GotoLine(s, edit.LastLine(s)), -1, true
	}},
	"n": searchMotion(true),
	"N": searchMotion(false),
	"f": findMotion(inclusive, true, false),
	"t": findMotion(inclusive, true, true),
	"F": findMotion(exclusive, false, false),
	"T": findMotion(exclusive, false, true),
}

func wordMotion(k kind, f func(edit.Text, int) int) motion {
	return motion{kind: k, arg: false, fn: func(s edit.Text, r edit.Range, count int, _ rune, _ bool) (int, int, bool) {
		return repeatN(count, r.Head, func(p int) int { return f(s, p) }), -1, true
	}}
}

func lineMotion(k kind, f func(edit.Text, int) int) motion {
	return motion{kind: k, arg: false, fn: func(s edit.Text, r edit.Range, _ int, _ rune, _ bool) (int, int, bool) {
		return f(s, r.Head), -1, true
	}}
}

func findMotion(k kind, forward, till bool) motion {
	return motion{kind: k, arg: true, fn: func(s edit.Text, r edit.Range, count int, arg rune, _ bool) (int, int, bool) {
		p, ok := edit.FindChar(s, r.Head, arg, n1(count), forward, till)
		return p, -1, ok
	}}
}

// motionSpan is the text between from and to for an operator.
func motionSpan(s edit.Text, from, to int, k kind) edit.Span {
	lo, hi := min(from, to), max(from, to)
	switch k {
	case linewise:
		return edit.LineSpan(s, lo, hi)
	case inclusive:
		if ch, _ := edit.RuneAt(s, hi); ch != '\n' {
			hi = edit.Next(s, hi)
		}
	}
	return edit.Span{Start: lo, End: hi}
}
