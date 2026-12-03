package vim

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/buffer"
	"github.com/DmitriiTrifonov/ezh/internal/edit"
)

// TestRandomKeys feeds random key sequences to both keymaps. A panic in the
// editing core would take down a whole session, so nothing may panic and
// selections must always stay inside the text. Failures are minimized to a
// short reproducer.
func TestRandomKeys(t *testing.T) {
	pool := strings.Fields(`h j k l w W b B e E 0 ^ $ g G f t F T r x X D C s S Y
		i a I A o O p P u U . v V d c y m % ; C 2 3 " ( ) " ' { } a b z ж
		<Esc> <Esc> <Esc> <CR> <BS> <Del> <C-r> <A-;> <Space> <Left> <Down> <Up> <Home> <End>
		n N * # , > < J ~ { }`)
	texts := []string{"", "x", "\n", "foo bar\n\nbaz(qux, \"q\")\n", "жук  ёж\tend", "a\nb\nc"}

	for _, km := range []string{"vim", "select"} {
		for seed := range uint64(2000) {
			r := rand.New(rand.NewPCG(seed, 7))
			text := texts[r.IntN(len(texts))]
			keys := make([]string, 200)
			for i := range keys {
				keys[i] = pool[r.IntN(len(pool))]
			}
			if err := runKeys(km, text, keys); err != nil {
				keys = minimize(km, text, keys)
				t.Fatalf("%s seed %d: %v\nminimal reproducer: text %q keys %q\n%s",
					km, seed, runKeys(km, text, keys), text, keys, trace(km, text, keys))
			}
		}
	}
}

// runKeys reports the first panic or broken selection invariant.
func runKeys(km, text string, keys []string) (err error) {
	ed := edit.New(buffer.New([]byte(text)), 1)
	re, _ := edit.CompileSearch(`b|\n|$`) // a search with empty matches too
	ed.Registers().SetSearch(re, true)
	k, _ := New(km, ed)
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	for i, key := range keys {
		k.Feed(key)
		if err := checkSels(ed, k.Mode()); err != nil {
			return fmt.Errorf("after key %d %q: %w", i, key, err)
		}
	}
	return nil
}

// minimize drops keys one at a time while the failure persists.
func minimize(km, text string, keys []string) []string {
	for changed := true; changed; {
		changed = false
		for i := 0; i < len(keys); i++ {
			try := append(append([]string{}, keys[:i]...), keys[i+1:]...)
			if runKeys(km, text, try) != nil {
				keys, changed = try, true
				i--
			}
		}
	}
	return keys
}

func trace(km, text string, keys []string) string {
	var b strings.Builder
	ed := edit.New(buffer.New([]byte(text)), 1)
	k, _ := New(km, ed)
	func() {
		defer func() { _ = recover() }()
		for _, key := range keys {
			k.Feed(key)
			fmt.Fprintf(&b, "  %-6s %-6s %q\n", key, k.Mode(), formatNotation(ed.Text().String(), ed.Sels()))
		}
	}()
	return b.String()
}

func checkSels(ed *edit.Editor, mode Mode) error {
	s := ed.Text()
	sels := ed.Sels()
	if len(sels) == 0 {
		return fmt.Errorf("no selections")
	}
	for i, r := range sels {
		if r.Anchor < 0 || r.Head < 0 || r.Anchor > s.Len() || r.Head > s.Len() {
			return fmt.Errorf("selection %d %+v outside text of %d bytes", i, r, s.Len())
		}
		if i > 0 && r.Lo() <= sels[i-1].Hi() {
			return fmt.Errorf("selections %d and %d overlap or are unsorted: %+v", i-1, i, sels)
		}
		if mode == Normal && r.Head == s.Len() && s.Len() > 0 {
			return fmt.Errorf("normal-mode cursor past the end: %+v", r)
		}
	}
	return nil
}
