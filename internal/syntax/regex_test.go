package syntax

import (
	"fmt"
	"strings"
	"testing"
)

func show(line string, spans []Span) string {
	names := map[Kind]string{Comment: "c", String: "s", Number: "n", Keyword: "k", Type: "t", Constant: "C", Function: "f"}
	var b strings.Builder
	for _, sp := range spans {
		fmt.Fprintf(&b, "%s:%q ", names[sp.Kind], line[sp.Start:sp.End])
	}
	return strings.TrimSpace(b.String())
}

func TestGo(t *testing.T) {
	g := ForPath("x/main.go")
	for line, want := range map[string]string{
		`func main() { return 42 }`:   `k:"func" f:"main" k:"return" n:"42"`,
		`s := "a // not a comment"`:   `s:"\"a // not a comment\""`,
		`x := nil // real comment`:    `C:"nil" c:"// real comment"`,
		`var r rune = '\''`:           `k:"var" t:"rune" s:"'\\''"`,
		"q := `raw` + \"unterminated": "s:\"`raw`\" s:\"\\\"unterminated\"",
		`/* a */ x /* b`:              `c:"/* a */" c:"/* b"`,
		`format(0x1F, 1.5e3)`:         `f:"format" n:"0x1F" n:"1.5e3"`,
	} {
		if got := show(line, g.Line([]byte(line))); got != want {
			t.Errorf("%s\n got %s\nwant %s", line, got, want)
		}
	}
}

func TestForPath(t *testing.T) {
	for path, want := range map[string]string{
		"a.go": "go", "Makefile": "script", "x.RS": "c-like", "README.md": "markdown", "init.lua": "lua",
	} {
		if l := ForPath(path); l == nil || l.Name != want {
			t.Errorf("%s: %v", path, l)
		}
	}
	if ForPath("notes.txt") != nil {
		t.Error("txt highlighted")
	}
	if ForPath("notes.txt").Line([]byte("x")) != nil {
		t.Error("nil lang returned spans")
	}
}

func TestCacheNoAlloc(t *testing.T) {
	g := ForPath("a.go")
	line := []byte("func f() {}")
	g.Line(line)
	if n := testing.AllocsPerRun(100, func() { g.Line(line) }); n != 0 {
		t.Errorf("%v allocs per cached line", n)
	}
}
