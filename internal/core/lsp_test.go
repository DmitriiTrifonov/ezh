package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

func TestDiagnosticsRenderInGutterAndStatus(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	c.SetDiagnostics(c.doc.Path, []Diagnostic{{
		Path: c.doc.Path, Line: 0, Col: 0, EndLine: 0, EndCol: 7,
		Severity: 1, Source: "test", Message: "broken",
	}})
	lines, _ := rows(c)
	if !strings.Contains(strings.Join(lines, "\n"), "E1") {
		t.Fatalf("status has no diagnostic count: %q", lines)
	}
	var g ui.Grid
	c.Render(&g)
	if got := g.At(3, 0).Ch; got != '●' {
		t.Fatalf("gutter marker = %q, want ●", got)
	}
	if got := g.At(3, 0).Style.Fg; got != c.theme.DiagnosticError.Fg {
		t.Fatalf("marker color %v, want %v", got, c.theme.DiagnosticError.Fg)
	}
}

func TestCompletionRequestAndAccept(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, "A")
	c.Key("<C-Space>")
	req, ok := c.TakeLSPRequest()
	if !ok || req.Kind != LSPComplete || req.Path != c.doc.Path {
		t.Fatalf("request %+v, %v", req, ok)
	}
	if req.Offset != head(c) {
		t.Fatalf("offset %d, head %d", req.Offset, head(c))
	}
	c.ShowCompletion(req.Generation, req.Version, req.Offset, []CompletionItem{{
		Label: "Println", Text: "Println", Start: req.Offset, End: req.Offset,
	}})
	if !c.lsp.completion.active {
		t.Fatal("completion popup did not open")
	}
	c.Key("<Tab>")
	if got := text(c); !strings.HasSuffix(got, "Println\n") {
		t.Fatalf("text after completion %q", got)
	}
	if c.lsp.completion.active {
		t.Fatal("completion is still open")
	}
	if c.km.Mode() != vim.Insert {
		t.Fatalf("completion left insert mode: %v", c.km.Mode())
	}
}

func TestCompletionIgnoresStaleText(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, "A")
	c.Key("<C-Space>")
	req, ok := c.TakeLSPRequest()
	if !ok {
		t.Fatal("no completion request")
	}
	c.ShowCompletion(req.Generation, req.Version, req.Offset, []CompletionItem{{
		Label: "Println", Text: "Println", Start: req.Offset, End: req.Offset,
	}})
	c.doc.ed.InsertText("!")
	c.Key("<Tab>")
	if msg, isErr := c.Message(); !isErr || !strings.Contains(msg, "stale") {
		t.Fatalf("message %q, error=%v", msg, isErr)
	}
	if strings.Contains(text(c), "Println") {
		t.Fatal("stale completion was applied")
	}
}

func TestLocationsPaletteReveals(t *testing.T) {
	c, _ := newCore(t, "one\n")
	other := filepath.Join(filepath.Dir(c.doc.Path), "other.go")
	if err := os.WriteFile(other, []byte("first\nsecond\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.ShowLocations("References", []LocationChoice{{Path: other, Line: 2, Col: 1, Label: "other.go:2:1"}})
	if c.palette.kind != paletteLocations {
		t.Fatalf("palette kind %v", c.palette.kind)
	}
	keys(c, "<CR>")
	if c.doc.Path != other {
		t.Fatalf("opened %q, want %q", c.doc.Path, other)
	}
	if line := edit.LineOf(c.text(), head(c)); line != 1 {
		t.Fatalf("cursor on line %d, want 1", line)
	}
}

func TestCodeActionRequestAndApply(t *testing.T) {
	c, _ := newCore(t, "one\n")
	keys(c, " c")
	req, ok := c.TakeLSPRequest()
	if !ok || req.Kind != LSPCodeAction {
		t.Fatalf("request %+v, %v", req, ok)
	}
	c.ShowCodeActions([]CodeActionChoice{{Title: "Fix it", Kind: "quickfix", ID: 0}})
	if c.palette.kind != paletteCodeActions {
		t.Fatalf("palette kind %v", c.palette.kind)
	}
	keys(c, "<CR>")
	apply, ok := c.TakeLSPRequest()
	if !ok || apply.Kind != LSPApplyAction || apply.ActionIndex != 0 {
		t.Fatalf("apply request %+v, %v", apply, ok)
	}
}

func TestRenameAndHoverRequests(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, ":rename run<CR>")
	req, ok := c.TakeLSPRequest()
	if !ok || req.Kind != LSPRename || req.NewName != "run" {
		t.Fatalf("rename request %+v, %v", req, ok)
	}
	c.Key("K")
	hover, ok := c.TakeLSPRequest()
	if !ok || hover.Kind != LSPHover {
		t.Fatalf("hover request %+v, %v", hover, ok)
	}
	c.ShowHover("func main()")
	if !c.lsp.hover.active {
		t.Fatal("hover popup did not open")
	}
	if lines, _ := rows(c); !strings.Contains(strings.Join(lines, "\n"), "Hover") {
		t.Fatal("hover popup is not rendered")
	}
	c.Key("<Esc>")
	if c.lsp.hover.active {
		t.Fatal("Escape did not close hover")
	}
}

func TestDefinitionAndFormatRequests(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, " d")
	def, ok := c.TakeLSPRequest()
	if !ok || def.Kind != LSPDefinition {
		t.Fatalf("definition request %+v, %v", def, ok)
	}
	keys(c, " f")
	format, ok := c.TakeLSPRequest()
	if !ok || format.Kind != LSPFormat {
		t.Fatalf("format request %+v, %v", format, ok)
	}
}

func TestDiagnosticsForProblemsPalette(t *testing.T) {
	c, _ := newCore(t, "one\ntwo\n")
	c.SetDiagnostics(c.doc.Path, []Diagnostic{{
		Path: c.doc.Path, Line: 1, Col: 0, EndLine: 1, EndCol: 3,
		Severity: 2, Message: "careful",
	}})
	c.openProblems()
	if c.palette.kind != paletteProblems || len(c.palette.items) != 1 {
		t.Fatalf("problems palette %v, %d items", c.palette.kind, len(c.palette.items))
	}
	if !strings.Contains(c.palette.items[0].label, "careful") {
		t.Fatalf("problem label %q", c.palette.items[0].label)
	}
	keys(c, "<CR>")
	if line := edit.LineOf(c.text(), head(c)); line != 1 {
		t.Fatalf("revealed line %d, want 1", line)
	}
}

func TestDiagnosticsRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	c.SetDiagnostics(c.doc.Path, []Diagnostic{{
		Path: c.doc.Path, Line: 0, Col: 0, EndLine: 0, EndCol: 7,
		Severity: 1, Message: "broken",
	}})
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("%v allocations per frame with diagnostics", n)
	}
}

func TestDiagnosticsClear(t *testing.T) {
	c, _ := newCore(t, "one\n")
	c.SetDiagnostics(c.doc.Path, []Diagnostic{{Path: c.doc.Path, Line: 0, Severity: 1, Message: "x"}})
	c.SetLSPStatus("gopls ready")
	lines, _ := rows(c)
	if !strings.Contains(strings.Join(lines, "\n"), "gopls ready") {
		t.Fatalf("LSP status is not rendered: %q", lines)
	}
	c.SetDiagnostics(c.doc.Path, nil)
	c.lsp.spansPath = ""
	lines, _ = rows(c)
	if strings.Contains(strings.Join(lines, "\n"), "E1") {
		t.Fatal("diagnostic count stayed after clearing")
	}
}
