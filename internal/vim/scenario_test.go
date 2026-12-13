package vim

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/DmitriiTrifonov/ezh/internal/buffer"
	"github.com/DmitriiTrifonov/ezh/internal/edit"
)

// Notation for text with selections:
//
//	|      a collapsed cursor on the following character (or an insertion
//	       point / end of text)
//	«...»  a forward selection: anchor on the first character, head on the last
//	»...«  a backward selection: head on the first character, anchor on the last
//
// A one-character selection is the same thing as a cursor and prints as |.
func parseNotation(t *testing.T, in string) (string, []edit.Range) {
	t.Helper()
	var text []byte
	var sels []edit.Range
	open, openPos := rune(0), 0
	lastStart := func() int {
		_, n := utf8.DecodeLastRune(text)
		return len(text) - n
	}
	for _, r := range in {
		switch {
		case r == '|':
			sels = append(sels, edit.Cursor(len(text)))
		case r == '«' && open == 0:
			open, openPos = '«', len(text)
		case r == '»' && open == '«':
			sels = append(sels, edit.Range{Anchor: openPos, Head: lastStart(), Goal: -1})
			open = 0
		case r == '»' && open == 0:
			open, openPos = '»', len(text)
		case r == '«' && open == '»':
			sels = append(sels, edit.Range{Anchor: lastStart(), Head: openPos, Goal: -1})
			open = 0
		default:
			text = utf8.AppendRune(text, r)
		}
	}
	if open != 0 {
		t.Fatalf("unclosed selection in %q", in)
	}
	if len(sels) == 0 {
		t.Fatalf("no cursor in %q", in)
	}
	return string(text), sels
}

func formatNotation(text string, sels []edit.Range) string {
	type mark struct {
		pos   int
		order int // closing marks first, then cursors, then opening marks
		s     string
	}
	next := func(p int) int {
		if p >= len(text) {
			return p
		}
		_, n := utf8.DecodeRuneInString(text[p:])
		return p + n
	}
	var marks []mark
	for _, r := range sels {
		switch {
		case r.Collapsed():
			marks = append(marks, mark{r.Head, 1, "|"})
		case r.Head > r.Anchor:
			marks = append(marks, mark{r.Anchor, 2, "«"}, mark{next(r.Head), 0, "»"})
		default:
			marks = append(marks, mark{r.Head, 2, "»"}, mark{next(r.Anchor), 0, "«"})
		}
	}
	slices.SortStableFunc(marks, func(a, b mark) int {
		if a.pos != b.pos {
			return a.pos - b.pos
		}
		return a.order - b.order
	})
	var b strings.Builder
	prev := 0
	for _, m := range marks {
		b.WriteString(text[prev:m.pos])
		b.WriteString(m.s)
		prev = m.pos
	}
	b.WriteString(text[prev:])
	return b.String()
}

type scenario struct {
	name    string
	in      string
	vim     string // keys for the vim keymap; empty: not applicable
	sel     string // keys for the select keymap; empty: not applicable
	want    string
	wantSel string // expected result for select when it differs from want
}

var scenarios = []scenario{
	{name: "delete word", in: "foo |bar baz", vim: "dw", sel: "wd", want: "foo |baz"},
	{name: "delete last word keeps newline", in: "foo |bar\nbaz", vim: "dw", sel: "wd", want: "foo| \nbaz"},
	{name: "delete to word end", in: "|foo bar", vim: "de", sel: "ed", want: "| bar"},
	{name: "delete WORD", in: "|foo.bar baz", vim: "dW", sel: "Wd", want: "|baz"},
	{name: "delete word back", in: "foo ba|r", vim: "db", sel: "bd", want: "foo |r", wantSel: "foo| "},
	{name: "delete unicode word", in: "|жук bar", vim: "dw", sel: "wd", want: "|bar"},
	{name: "count", in: "|a b c d", vim: "2dw", sel: "2wd", want: "|c d"},
	{name: "change inner word", in: "foo b|ar baz", vim: "ciwqux<Esc>", sel: "miwcqux<Esc>", want: "foo qu|x baz"},
	{name: "delete till", in: "|foo(bar)", vim: "dt(", sel: "t(d", want: "|(bar)"},
	{name: "delete inside parens", in: "foo(b|ar, baz)", vim: "di(", sel: "mi(d", want: "foo(|)"},
	{name: "delete around quotes", in: `say "hi |there" now`, vim: `da"`, sel: `ma"d`, want: "say | now"},
	{name: "delete line", in: "one\n|two\nthree", vim: "dd", sel: "xd", want: "one\n|three"},
	{name: "delete last line", in: "one\n|two", vim: "dd", sel: "xd", want: "|one"},
	{name: "delete to end of file", in: "a\n|b\nc\n", vim: "dG", want: "|a\n"},
	{name: "linewise visual", in: "a\n|b\nc\nd", vim: "Vjd", sel: "xxd", want: "a\n|d"},
	{name: "change line keeps indent", in: "one\n  |two\nthree", vim: "ccX<Esc>", sel: "xcX<Esc>", want: "one\n  |X\nthree", wantSel: "one\n|X\nthree"},
	{name: "yank line paste", in: "|one\ntwo", vim: "yyp", sel: "xyp", want: "one\n|one\ntwo"},
	{name: "yank char paste", in: "|ab", vim: "ylp", sel: "yp", want: "a|ab"},
	{name: "delete char", in: "a|bc", vim: "x", sel: "d", want: "a|c"},
	{name: "delete chars at line end", in: "ab|c", vim: "2x", want: "a|b"},
	{name: "replace chars", in: "|abc", vim: "2rx", sel: "vlrx<Esc>", want: "x|xc", wantSel: "«xx»c"},
	{name: "undo", in: "foo |bar", vim: "dwu", sel: "wdu", want: "foo |bar", wantSel: "foo «bar»"},
	{name: "redo", in: "foo |bar", vim: "dwu<C-r>", sel: "wduU", want: "foo| "},
	{name: "append and repeat", in: "|a\nb", vim: "Ax<Esc>j.", sel: "Ax<Esc>j.", want: "ax\nb|x"},
	{name: "open line", in: "|a\nb", vim: "ox<Esc>", sel: "ox<Esc>", want: "a\n|x\nb"},
	{name: "open line above", in: "a\n|b", vim: "Ox<Esc>", sel: "Ox<Esc>", want: "a\n|x\nb"},
	{name: "backspace", in: "ab|c", vim: "i<BS><BS>X<Esc>", sel: "i<BS><BS>X<Esc>", want: "|Xc"},
	{name: "arrows in insert", in: "|ab\ncd", vim: "a<Right>X<Down><BS><Esc>", sel: "a<Right>X<Down><BS><Esc>", want: "abX\n|c"},
	{name: "insert into empty", in: "|", vim: "ihello<Esc>", sel: "ihello<Esc>", want: "hell|o"},
	{name: "sticky column", in: "abc|d\nx\nabcd", vim: "jj", sel: "jj", want: "abcd\nx\nabc|d"},
	{name: "multi-cursor insert", in: "|ab\ncd", sel: "CIx<Esc>", want: "|xab\n|xcd"},
	{name: "select word", in: "|foo bar", sel: "w", want: "«foo »bar"},
	{name: "select next word", in: "|foo bar baz", sel: "ww", want: "foo «bar »baz"},
	{name: "extend", in: "|foo bar", sel: "vee<Esc>", want: "«foo bar»"},
	{name: "open line keeps indent", in: "\t|foo", vim: "obar<Esc>", sel: "obar<Esc>", want: "\tfoo\n\tba|r"},
	{name: "open line above keeps indent", in: "  a\n  |b", vim: "Ox<Esc>", sel: "Ox<Esc>", want: "  a\n  |x\n  b"},
	{name: "enter after brace indents", in: "f() {|}", vim: "i<CR>x<Esc>", sel: "i<CR>x<Esc>", want: "f() {\n\t|x\n}"},
	{name: "enter keeps indent", in: "  ab|c", vim: "i<CR><Esc>", sel: "i<CR><Esc>", want: "  ab\n | c"}, // <Esc> steps left, as in vim
	{name: "ctrl-j inserts newline", in: "ab|c", vim: "i<C-j>x<Esc>", sel: "i<C-j>x<Esc>", want: "ab\n|xc"},
	{name: "empty opened line loses indent", in: "\t|a\nb", vim: "o<Esc>", sel: "o<Esc>", want: "\ta\n|\nb"},
	{name: "indent line", in: "|a\nb", vim: ">>", sel: ">", want: "\t|a\nb"},
	{name: "unindent line", in: "\t\t|a", vim: "<<", sel: "<", want: "\t|a"},
	{name: "unindent spaces", in: "      |a", vim: "<<", sel: "<", want: "  |a"},
	{name: "indent with motion", in: "|a\nb\nc", vim: ">j", sel: "xx>", want: "\t|a\n\tb\nc", wantSel: "\t«a\n\tb\n»c"},
	{name: "indent skips empty lines", in: "|a\n\nb", vim: ">2j", want: "\t|a\n\n\tb"},
	{name: "join", in: "|a\n  b", vim: "J", sel: "J", want: "a| b"},
	{name: "join before paren", in: "|f(\n  )", vim: "J", sel: "J", want: "f(|)"},
	{name: "join count", in: "|a\nb\nc\nd", vim: "3J", want: "a b| c\nd"},
	{name: "toggle case", in: "|abc", vim: "~~", sel: "vl~<Esc>", want: "AB|c", wantSel: "«AB»c"},
	{name: "toggle case visual", in: "|abc", vim: "vl~", want: "|ABc"},
	{name: "repeat find", in: "|a,b,c,d", vim: "f,;", want: "a,b|,c,d"},
	{name: "repeat find reverse", in: "|a,b,c,d", vim: "f,;,", want: "a|,b,c,d"},
	{name: "repeat till", in: "|a,b,c", vim: "t,;", want: "a,|b,c"},
	{name: "star", in: "|foo bar foo", vim: "*", sel: "*n", want: "foo bar |foo", wantSel: "foo bar «foo»"},
	{name: "star wraps", in: "|foo bar foo", vim: "*n", want: "|foo bar foo"},
	{name: "hash", in: "|foo bar foo", vim: "#", want: "foo bar |foo"},
	{name: "delete to match", in: "|foo x foo", vim: "*Ndn", want: "|foo"},
	{name: "add match as selection", in: "|foo x foo", sel: "*nvn<Esc>", want: "«foo» x «foo»"},
	{name: "visual select word", in: "f|oo bar", vim: "viw", want: "«foo» bar"},
	{name: "visual then normal", in: "f|oo bar", vim: "viw<Esc>", want: "fo|o bar"},
}

func TestScenarios(t *testing.T) {
	for _, sc := range scenarios {
		for _, km := range []string{"vim", "select"} {
			keys, want := sc.vim, sc.want
			if km == "select" {
				keys = sc.sel
				if sc.wantSel != "" {
					want = sc.wantSel
				}
			}
			if keys == "" {
				continue
			}
			t.Run(km+"/"+sc.name, func(t *testing.T) {
				text, sels := parseNotation(t, sc.in)
				ed := edit.New(buffer.New([]byte(text)), 1)
				ed.SetSels(sels)
				k, err := New(km, ed)
				if err != nil {
					t.Fatal(err)
				}
				FeedString(k, keys)
				got := formatNotation(ed.Text().String(), ed.Sels())
				if got != want {
					t.Errorf("%q + %q\n got %q\nwant %q", sc.in, keys, got, want)
				}
				if sc.name != "visual select word" && k.Mode() != Normal {
					t.Errorf("ended in %s mode", k.Mode())
				}
			})
		}
	}
}

func TestKeys(t *testing.T) {
	got := Keys("d2w<Esc>ciwж<C-r><A-;><x")
	want := []string{"d", "2", "w", "<Esc>", "c", "i", "w", "ж", "<C-r>", "<A-;>", "<", "x"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestNotationRoundTrip(t *testing.T) {
	for _, s := range []string{"ab|c", "«ab»c", "a»bc«", "|a\n|b", "abc|", "«ab»|c"} {
		text, sels := parseNotation(t, s)
		if got := formatNotation(text, sels); got != s {
			t.Errorf("%q -> %q", s, got)
		}
	}
}
