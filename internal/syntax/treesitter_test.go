//go:build cgo && !notreesitter

package syntax

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/tree-sitter/tree-sitter-go/bindings/go"
)

func TestDynamicTreeSitterDocument(t *testing.T) {
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("C compiler is not available")
	}
	command := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/tree-sitter/tree-sitter-go")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("locate Go grammar: %v: %s", err, output)
	}
	source := strings.TrimSpace(string(output))
	dir := t.TempDir()
	library := GrammarLibrary(dir, "go")
	compile := exec.Command("cc", "-O0", "-fPIC", "-shared", "-I", filepath.Join(source, "src"), "-o", library, filepath.Join(source, "src", "parser.c"))
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile dynamic grammar: %v: %s", err, output)
	}
	query, err := os.ReadFile(filepath.Join(source, "queries", "highlights.scm"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(GrammarQuery(dir, "go"), query, 0o600); err != nil {
		t.Fatal(err)
	}
	previous := grammarDir()
	SetGrammarDir(dir)
	defer SetGrammarDir(previous)
	if _, err := loadDynamicGrammar("go"); err != nil {
		t.Fatal(err)
	}

	text := []byte("package main\n/* first\nsecond */\nfunc main() {\n\ts := `raw\ntext`\n\tprintln(s)\n}\n")
	doc := NewDocument("main.go", 1, text)
	if !doc.UsingTreeSitter() {
		t.Fatal("dynamic grammar was not loaded")
	}
	defer doc.Close()
	assertLineKind(t, doc, 1, "/* first", Comment, "/* first")
	assertLineKind(t, doc, 2, "second */", Comment, "second */")
	assertLineKind(t, doc, 4, "\ts := `raw", String, "`raw")
	assertLineKind(t, doc, 5, "text`", String, "text`")
	assertLineKind(t, doc, 3, "func main() {", Keyword, "func")
	assertLineKind(t, doc, 3, "func main() {", Function, "main")

	updated := []byte("package main\n// fresh\nfunc main() {}\n")
	doc.Update(2, updated)
	assertLineKind(t, doc, 1, "// fresh", Comment, "// fresh")

	// The background path: request a version, parse it elsewhere, then apply.
	if !doc.RequestUpdate(3) {
		t.Fatal("RequestUpdate did not request a parse")
	}
	async := []byte("package main\nfunc main() {}\n")
	lines, ok := Parse("main.go", async)
	if !ok {
		t.Fatal("Parse failed")
	}
	doc.Apply(3, lines)
	assertLineKind(t, doc, 1, "func main() {}", Keyword, "func")
	// A response for a version that is no longer pending is dropped.
	if !doc.RequestUpdate(4) {
		t.Fatal("RequestUpdate did not request the next parse")
	}
	doc.Apply(3, lines)
	assertLineKind(t, doc, 1, "func main() {}", Keyword, "func")

	// The incremental parser reuses its own tree across edits.
	asyncText := []byte("package main\n// fresh\nfunc main() {}\n")
	asyncDoc := NewDocument("main.go", 1, asyncText)
	if !asyncDoc.UsingTreeSitter() {
		t.Fatal("no async parser")
	}
	defer asyncDoc.Close()
	changed := []byte("package main\n\n// changed\nfunc main() {}\n")
	asyncLines, ok := asyncDoc.Rebuild(changed)
	if !ok {
		t.Fatal("Rebuild failed")
	}
	if !hasSpan(asyncLines[2], "// changed", Comment, "// changed") {
		t.Fatalf("incremental spans = %#v", asyncLines)
	}
	asyncDoc.RequestUpdate(2)
	asyncDoc.Apply(2, asyncLines)
	assertLineKind(t, asyncDoc, 2, "// changed", Comment, "// changed")

	line := []byte("package main")
	doc.Line(0, line)
	if n := testing.AllocsPerRun(100, func() { doc.Line(0, line) }); n != 0 {
		t.Fatalf("cached tree-sitter line allocated %.2f times", n)
	}
}

func TestTreeSitterFallsBackToRegex(t *testing.T) {
	previous := grammarDir()
	SetGrammarDir(t.TempDir())
	defer SetGrammarDir(previous)
	doc := NewDocument("main.go", 1, []byte("package main // comment\n"))
	if doc.UsingTreeSitter() {
		t.Fatal("missing grammar unexpectedly loaded")
	}
	assertLineKind(t, doc, 0, "package main // comment", Keyword, "package")
	assertLineKind(t, doc, 0, "package main // comment", Comment, "// comment")

	ldDoc := NewDocument("memory.ld", 1, []byte("MEMORY { FLASH (rx) : ORIGIN = 0x0, LENGTH = 64K }\n"))
	if ldDoc.UsingTreeSitter() {
		t.Fatal("missing linkerscript grammar unexpectedly loaded")
	}
	assertLineKind(t, ldDoc, 0, "MEMORY { FLASH (rx) : ORIGIN = 0x0, LENGTH = 64K }", Keyword, "MEMORY")
	assertLineKind(t, ldDoc, 0, "MEMORY { FLASH (rx) : ORIGIN = 0x0, LENGTH = 64K }", Number, "64K")
}

func TestCompileLuaPattern(t *testing.T) {
	cases := []struct {
		pattern string
		match   []string
		noMatch []string
	}{
		{
			pattern: `^[%u_][%u%d_]+$`,
			match:   []string{"FLASH", "RAM_0", "_STACK_SIZE"},
			noMatch: []string{".text", "Reset_Handler", "foo", "A"},
		},
		{
			pattern: `^%.`,
			match:   []string{".text", ".rodata.str1.1"},
			noMatch: []string{"text", "crt0.o"},
		},
		{
			pattern: `^foo%-bar%d+$`,
			match:   []string{"foo-bar42"},
			noMatch: []string{"foo_bar42", "foobar42"},
		},
	}
	for _, tc := range cases {
		re, err := compileLuaPattern(tc.pattern)
		if err != nil {
			t.Fatalf("compileLuaPattern(%q): %v", tc.pattern, err)
		}
		for _, s := range tc.match {
			if !re.MatchString(s) {
				t.Errorf("%q did not match %q", tc.pattern, s)
			}
		}
		for _, s := range tc.noMatch {
			if re.MatchString(s) {
				t.Errorf("%q unexpectedly matched %q", tc.pattern, s)
			}
		}
	}
}

func TestCaptureKind(t *testing.T) {
	for name, want := range map[string]Kind{
		"preproc":          Keyword,
		"field.builtin":    Keyword,
		"label":            Type,
		"variable.builtin": Constant,
	} {
		got, ok := captureKind(name)
		if !ok || got != want {
			t.Errorf("captureKind(%q) = (%v, %v), want (%v, true)", name, got, ok, want)
		}
	}
	if _, ok := captureKind("variable"); ok {
		t.Error("plain variable should not be highlighted")
	}
}

func assertLineKind(t *testing.T, doc *Document, row int, line string, kind Kind, want string) {
	t.Helper()
	for _, span := range doc.Line(row, []byte(line)) {
		if span.Kind == kind && line[span.Start:span.End] == want {
			return
		}
	}
	t.Errorf("line %d %q has no %v span %q: %#v", row, line, kind, want, doc.Line(row, []byte(line)))
}

func hasSpan(spans []Span, line string, kind Kind, want string) bool {
	for _, span := range spans {
		if span.Kind == kind && span.Start >= 0 && span.End <= len(line) && line[span.Start:span.End] == want {
			return true
		}
	}
	return false
}
