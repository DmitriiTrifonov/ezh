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
	if !c.problemsOpen() || len(c.problems.items) != 1 {
		t.Fatalf("problems tile %v, %d items", c.problemsOpen(), len(c.problems.items))
	}
	if !strings.Contains(c.problems.items[0].label, "careful") {
		t.Fatalf("problem label %q", c.problems.items[0].label)
	}
	keys(c, "<CR>")
	if line := edit.LineOf(c.text(), head(c)); line != 1 {
		t.Fatalf("revealed line %d, want 1", line)
	}
}

func TestTileCommandOpensAndClosesProblems(t *testing.T) {
	c, _ := newCore(t, "one\n")
	c.SetDiagnostics(c.doc.Path, []Diagnostic{{
		Path: c.doc.Path, Line: 0, Col: 0, EndLine: 0, EndCol: 1,
		Severity: 1, Message: "broken",
	}})
	keys(c, ":tile problems<CR>")
	if !c.problemsOpen() || !c.problemsFocused() {
		t.Fatal(":tile problems did not open the problems tile")
	}
	c.FocusEditor()
	keys(c, ":tile close problems<CR>")
	if c.problemsOpen() {
		t.Fatal(":tile close problems did not close the tile")
	}
}

func TestProblemsCollapsedChipReopens(t *testing.T) {
	c, _ := newCore(t, "one\n")
	c.SetDiagnostics(c.doc.Path, []Diagnostic{{
		Path: c.doc.Path, Line: 0, Col: 0, EndLine: 0, EndCol: 1,
		Severity: 1, Message: "broken",
	}})
	c.openProblems()
	c.FocusEditor()
	c.collapseTerminal(problemsPanelID)
	var g ui.Grid
	c.Render(&g)
	if len(c.collapsedHits) != 1 || c.collapsedHits[0].id != problemsPanelID {
		t.Fatalf("collapsed hits = %#v", c.collapsedHits)
	}
	hit := c.collapsedHits[0]
	c.Mouse(Mouse{X: hit.start, Y: c.h - 2, Action: Press})
	if !c.problemsOpen() || !c.problemsFocused() {
		t.Fatal("clicking the collapsed problems chip did not reopen it")
	}
}

func TestProblemsRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "one\n")
	c.SetDiagnostics(c.doc.Path, []Diagnostic{{
		Path: c.doc.Path, Line: 0, Col: 0, EndLine: 0, EndCol: 1,
		Severity: 1, Message: "broken",
	}})
	c.openProblems()
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("%v allocations per problems frame", n)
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

func TestSignatureHelpRequestAndShow(t *testing.T) {
	c, _ := newCore(t, "one\n")
	keys(c, "ofoo(")
	req, ok := c.TakeLSPRequest()
	if !ok || req.Kind != LSPSignature {
		t.Fatalf("signature request = %+v, ok=%v", req, ok)
	}
	off := c.primary().Head
	c.ShowSignature(req.Generation, req.Version, off, []Signature{{
		Label: "foo(a int, b string)", Parameters: []string{"a int", "b string"},
	}}, 0, 1)
	if !c.lsp.signature.active || c.lsp.signature.param != 1 {
		t.Fatalf("signature state = %+v", c.lsp.signature)
	}
	// A stale response must not replace the active signature.
	c.ShowSignature(req.Generation, req.Version, off-1, []Signature{{Label: "stale"}}, 0, 0)
	if !c.lsp.signature.active || c.lsp.signature.signatures[0].Label != "foo(a int, b string)" {
		t.Fatal("a stale signature response replaced the active one")
	}
	keys(c, ")")
	if c.lsp.signature.active {
		t.Fatal(") did not close signature help")
	}
}

func TestSignatureRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "one\n")
	keys(c, "ofoo(")
	req, _ := c.TakeLSPRequest()
	c.ShowSignature(req.Generation, req.Version, c.primary().Head, []Signature{{
		Label: "foo(a int, b string)", Parameters: []string{"a int", "b string"},
	}}, 0, 0)
	var g ui.Grid
	c.Render(&g) // warm up the reused buffers
	if n := testing.AllocsPerRun(20, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("%v allocations per signature frame", n)
	}
}

func TestInlayHintsShiftDisplayAndHits(t *testing.T) {
	c, _ := newCore(t, "x 1\n")
	s := c.text()
	c.ShowInlayHints(c.doc.Path, c.doc.buf.Version(), []InlayHint{{Offset: 1, Label: "H"}})
	if len(c.lsp.hints) != 1 {
		t.Fatalf("hints = %#v", c.lsp.hints)
	}
	if got := c.displayCol(s, 1); got != 1 {
		t.Fatalf("displayCol before the hint = %d", got)
	}
	if got := c.displayCol(s, 2); got != 3 {
		t.Fatalf("displayCol after the hint = %d", got)
	}
	gw := c.gutterWidth(s)
	if off, ok := c.hit(gw+1, c.tabRows()); !ok || off != 1 {
		t.Fatalf("hit on the hint = %d, %v", off, ok)
	}
	if off, ok := c.hit(gw+3, c.tabRows()); !ok || off != 2 {
		t.Fatalf("hit after the hint = %d, %v", off, ok)
	}
	lines, _ := rows(c)
	if !strings.Contains(lines[0], "xH 1") {
		t.Fatalf("render = %q", lines[0])
	}
}

func TestInlayHintsIgnoreStaleVersion(t *testing.T) {
	c, _ := newCore(t, "x\n")
	c.ShowInlayHints(c.doc.Path, c.doc.buf.Version(), []InlayHint{{Offset: 0, Label: "H"}})
	if len(c.lsp.hints) != 1 {
		t.Fatal("hint was not stored")
	}
	keys(c, "A!") // editing bumps the version
	if hints := c.lineHints(0, 1); hints != nil {
		t.Fatalf("stale hints were used: %#v", hints)
	}
}

func TestInlayHintsRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "x := 1\n")
	c.ShowInlayHints(c.doc.Path, c.doc.buf.Version(), []InlayHint{{
		Offset: 1, Label: ": int", PaddingLeft: true, PaddingRight: true,
	}})
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(20, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("%v allocations with inlay hints", n)
	}
}

func TestSymbolsPalette(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, ":symbols<CR>")
	req, ok := c.TakeLSPRequest()
	if !ok || req.Kind != LSPDocumentSymbols {
		t.Fatalf("symbols request = %+v, ok=%v", req, ok)
	}
	c.ShowSymbols("Symbols", []SymbolChoice{
		{Name: "main", Kind: "function", Path: c.doc.Path, Line: 1, Col: 6},
	})
	if c.palette.kind != paletteLocations || len(c.palette.items) != 1 {
		t.Fatalf("palette = %v, %d items", c.palette.kind, len(c.palette.items))
	}
	if !strings.Contains(c.palette.items[0].label, "main") {
		t.Fatalf("label = %q", c.palette.items[0].label)
	}
	if c.palette.title != " Symbols " {
		t.Fatalf("title = %q", c.palette.title)
	}
	keys(c, "<CR>")
	if line := edit.LineOf(c.text(), head(c)); line != 0 {
		t.Fatalf("symbol jump line = %d", line)
	}
}

func TestWorkspaceSymbolsCommand(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, ":symbols Println<CR>")
	req, ok := c.TakeLSPRequest()
	if !ok || req.Kind != LSPWorkspaceSymbols || req.Query != "Println" {
		t.Fatalf("workspace symbols request = %+v, ok=%v", req, ok)
	}
}

func TestCallsCommand(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, ":calls<CR>")
	req, ok := c.TakeLSPRequest()
	if !ok || req.Kind != LSPCallers || req.Query != "" {
		t.Fatalf("calls request = %+v, ok=%v", req, ok)
	}
	keys(c, ":calls out<CR>")
	req, ok = c.TakeLSPRequest()
	if !ok || req.Kind != LSPCallers || req.Query != "out" {
		t.Fatalf("outgoing calls request = %+v, ok=%v", req, ok)
	}
}

func TestSemanticTokensRender(t *testing.T) {
	c, _ := newCore(t, "func main() {}\n")
	c.ShowSemanticTokens(c.doc.Path, c.doc.buf.Version(), []SemanticToken{
		{Line: 0, Start: 0, Length: 4, Kind: 4},
		{Line: 0, Start: 5, Length: 4, Kind: 7},
	})
	if !c.semanticActive() {
		t.Fatal("semantic tokens are not active")
	}
	s := c.text()
	c.loadLine(s, 0)
	starts, ends, kinds := c.lineSemantic(0, len(c.line))
	if len(starts) != 2 || starts[0] != 0 || ends[0] != 4 || kinds[0] != 4 || starts[1] != 5 || ends[1] != 9 {
		t.Fatalf("line semantic = %v %v %v", starts, ends, kinds)
	}
	// A stale version hides them until the server answers again.
	keys(c, "A!")
	if c.semanticActive() {
		t.Fatal("stale semantic tokens are still active")
	}
}

func TestSemanticTokensRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "func main() {}\n")
	c.ShowSemanticTokens(c.doc.Path, c.doc.buf.Version(), []SemanticToken{
		{Line: 0, Start: 0, Length: 4, Kind: 4},
	})
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(20, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("%v allocations with semantic tokens", n)
	}
}
