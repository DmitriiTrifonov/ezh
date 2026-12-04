package core

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/buffer"
	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

// Diagnostic is one language-server problem. Positions are 0-based lines
// and UTF-16 columns, as in LSP; the renderer converts them to byte spans.
type Diagnostic struct {
	Path     string
	Line     int
	Col      int
	EndLine  int
	EndCol   int
	Severity int
	Source   string
	Code     string
	Message  string
}

// CompletionItem is one suggestion with the byte range it replaces.
type CompletionItem struct {
	Label         string
	Detail        string
	Documentation string
	Text          string
	Start, End    int
	Kind          int
}

// LocationChoice is a place to jump to, with 1-based line and byte column.
type LocationChoice struct {
	Path  string
	Line  int
	Col   int
	Label string
}

// CodeActionChoice is a fix offered by a language server.
type CodeActionChoice struct {
	Title string
	Kind  string
	ID    int
}

// LSPRequestKind is what the editor asks the server-side LSP manager to do.
type LSPRequestKind uint8

const (
	LSPComplete LSPRequestKind = iota + 1
	LSPHover
	LSPDefinition
	LSPReferences
	LSPRename
	LSPCodeAction
	LSPFormat
	LSPApplyAction
)

// LSPRequest is one asynchronous language-server operation. The core only
// records it; the session drains it with TakeLSPRequest and never blocks the
// core goroutine on a language server.
type LSPRequest struct {
	Kind        LSPRequestKind
	Path        string
	Text        string
	Version     uint64
	Offset      int
	NewName     string
	ActionIndex int
	Generation  int
}

type completionState struct {
	active     bool
	generation int
	version    uint64
	offset     int
	items      []CompletionItem
	selected   int
	top        int
}

type hoverState struct {
	active bool
	lines  []string
}

type lspState struct {
	status       map[string]string
	text         string // status line for the active buffer
	diagText     string // cached E/W summary for the status line
	diags        map[string][]Diagnostic
	spans        []diagSpan
	spansPath    string
	spansVersion uint64
	lineSeverity []uint8
	completion   completionState
	hover        hoverState
	locations    []LocationChoice
	actions      []CodeActionChoice
	generation   int
	req          *LSPRequest
}

type diagSpan struct {
	start, end int
	severity   int
}

// TakeLSPRequest returns the pending language-server operation, if any.
func (c *Core) TakeLSPRequest() (LSPRequest, bool) {
	if c.lsp.req == nil {
		return LSPRequest{}, false
	}
	req := *c.lsp.req
	c.lsp.req = nil
	return req, true
}

// SetLSPStatus replaces the status line describing the active language
// server. The session updates it as servers start and stop.
func (c *Core) SetLSPStatus(s string) {
	if c.lsp.text != s {
		c.lsp.text = s
	}
}

// SetLSPStatusFor records a server status by language.
func (c *Core) SetLSPStatusFor(language, status string) {
	if c.lsp.status == nil {
		c.lsp.status = make(map[string]string)
	}
	c.lsp.status[language] = status
}

// SetDiagnostics replaces the diagnostics of path. A closed file is still
// kept, so a later open shows the latest problems.
func (c *Core) SetDiagnostics(path string, diagnostics []Diagnostic) {
	if c.lsp.diags == nil {
		c.lsp.diags = make(map[string][]Diagnostic)
	}
	cp := make([]Diagnostic, len(diagnostics))
	copy(cp, diagnostics)
	sort.SliceStable(cp, func(i, j int) bool {
		if cp[i].Line != cp[j].Line {
			return cp[i].Line < cp[j].Line
		}
		return cp[i].Col < cp[j].Col
	})
	if len(cp) == 0 {
		delete(c.lsp.diags, path)
	} else {
		c.lsp.diags[path] = cp
	}
	if path == c.doc.Path {
		c.lsp.spansPath = "" // force a recompute in the next frame
		c.refreshDiagnosticText()
	}
}

// Diagnostics returns the diagnostics of path, or of every open buffer when
// path is empty.
func (c *Core) Diagnostics(path string) []Diagnostic {
	if path != "" {
		return append([]Diagnostic(nil), c.lsp.diags[path]...)
	}
	var out []Diagnostic
	seen := make(map[string]bool, len(c.tabs))
	for _, t := range c.tabs {
		if seen[t.doc.Path] {
			continue
		}
		seen[t.doc.Path] = true
		out = append(out, c.lsp.diags[t.doc.Path]...)
	}
	return out
}

// DiagnosticCount is the number of cached diagnostics of path without
// copying them.
func (c *Core) DiagnosticCount(path string) int { return len(c.lsp.diags[path]) }

func (c *Core) requestLSP(kind LSPRequestKind) bool {
	if c.doc.Path == "" {
		c.fail("save the buffer before using a language server")
		return false
	}
	s := c.text()
	off := c.primary().Head
	if c.km.Mode() != vim.Insert {
		off = edit.ClampNormal(s, off)
	}
	c.lsp.generation++
	c.lsp.req = &LSPRequest{
		Kind: kind, Path: c.doc.Path, Text: s.String(), Version: c.doc.buf.Version(),
		Offset: off, Generation: c.lsp.generation,
	}
	return true
}

func (c *Core) complete() bool {
	return c.requestLSP(LSPComplete)
}

func (c *Core) hover() bool {
	if !c.requestLSP(LSPHover) {
		return false
	}
	c.info("hover: waiting for the language server")
	return true
}

func (c *Core) definition() bool {
	if !c.requestLSP(LSPDefinition) {
		return false
	}
	c.info("definition: waiting for the language server")
	return true
}

func (c *Core) references() bool {
	if !c.requestLSP(LSPReferences) {
		return false
	}
	c.info("references: waiting for the language server")
	return true
}

func (c *Core) formatBuffer() bool {
	if !c.requestLSP(LSPFormat) {
		return false
	}
	c.info("format: waiting for the language server")
	return true
}

func (c *Core) codeAction() bool {
	if !c.requestLSP(LSPCodeAction) {
		return false
	}
	c.info("code actions: waiting for the language server")
	return true
}

func (c *Core) rename(newName string) {
	newName = strings.TrimSpace(newName)
	if newName == "" {
		c.fail("usage: :rename <new name>")
		return
	}
	if !c.requestLSP(LSPRename) {
		return
	}
	c.lsp.req.NewName = newName
	c.info("rename: waiting for the language server")
}

// ShowCompletion displays suggestions for the request generation gen. A
// response for an older buffer version or cursor is ignored.
func (c *Core) ShowCompletion(generation int, version uint64, offset int, items []CompletionItem) {
	if version != c.doc.buf.Version() || offset != c.primary().Head {
		return
	}
	if len(items) == 0 {
		c.lsp.completion.active = false
		c.info("no completions")
		return
	}
	c.lsp.completion = completionState{
		active: true, generation: generation, version: version, offset: offset,
		items: items, selected: 0, top: 0,
	}
}

// ShowHover displays documentation near the cursor.
func (c *Core) ShowHover(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		c.info("no hover information")
		return
	}
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		lines = append(lines, wrapLine(line, max(min(c.w-8, 72), 20))...)
	}
	for len(lines) > 12 {
		lines = lines[:12]
	}
	c.lsp.hover = hoverState{active: true, lines: lines}
}

// ShowLocations lists places to jump to in a palette.
func (c *Core) ShowLocations(title string, locations []LocationChoice) {
	if len(locations) == 0 {
		c.info("no " + strings.ToLower(strings.TrimSpace(title)))
		return
	}
	if len(locations) == 1 && title == "Definition" {
		loc := locations[0]
		if err := c.RevealPath(loc.Path, loc.Line, loc.Col); err != nil {
			c.fail(err.Error())
		}
		return
	}
	c.lsp.locations = locations
	c.palette = paletteState{kind: paletteLocations, width: 72}
	for _, loc := range locations {
		label := loc.Label
		if label == "" {
			label = fmt.Sprintf("%s:%d:%d", filepath.Base(loc.Path), loc.Line, loc.Col)
		}
		c.palette.all = append(c.palette.all, paletteItem{
			label: label, path: loc.Path, line: loc.Line, col: loc.Col,
			detail: title,
		})
	}
	c.palette.items = append(c.palette.items, c.palette.all...)
}

// ShowCodeActions lists fixes in a palette.
func (c *Core) ShowCodeActions(actions []CodeActionChoice) {
	if len(actions) == 0 {
		c.info("no code actions here")
		return
	}
	c.lsp.actions = actions
	c.palette = paletteState{kind: paletteCodeActions, width: 64}
	for i, action := range actions {
		c.palette.all = append(c.palette.all, paletteItem{
			label: action.Title, detail: action.Kind, action: i,
		})
	}
	c.palette.items = append(c.palette.items, c.palette.all...)
}

// ShowRenameApplied reports how many files a rename changed.
func (c *Core) ShowRenameApplied(files, edits int) {
	if files == 0 || edits == 0 {
		c.info("rename made no changes")
		return
	}
	c.info(fmt.Sprintf("renamed in %d file(s), %d edit(s)", files, edits))
}

// ShowCodeActionApplied reports what a code action changed.
func (c *Core) ShowCodeActionApplied(files, edits int) {
	if files == 0 || edits == 0 {
		c.info("code action applied")
		return
	}
	c.info(fmt.Sprintf("code action changed %d file(s), %d edit(s)", files, edits))
}

// ApplyLSPEdits applies sorted byte edits to an open document as one undo
// step. It is used for formatting and workspace edits.
func (c *Core) ApplyLSPEdits(path string, version uint64, edits []buffer.Edit) error {
	t, err := c.buffer(path)
	if err != nil {
		return err
	}
	d := t.doc
	if version != 0 && d.buf.Version() != version {
		return fmt.Errorf("%w: have %d, edits based on %d", buffer.ErrStale, d.buf.Version(), version)
	}
	if err := d.ed.ApplyExternal(AuthorUser, edits...); err != nil {
		return err
	}
	if t.km.Mode() != vim.Insert {
		d.ed.ClampNormal()
	}
	d.syncSyntax()
	return nil
}

// openProblems lists diagnostics of all open buffers.
func (c *Core) openProblems() {
	c.syncTab()
	c.palette = paletteState{kind: paletteProblems, width: 72}
	seen := make(map[string]bool, len(c.tabs))
	for _, t := range c.tabs {
		if seen[t.doc.Path] {
			continue
		}
		seen[t.doc.Path] = true
		for _, d := range c.lsp.diags[t.doc.Path] {
			label := fmt.Sprintf("%s:%d:%d  %s", filepath.Base(t.doc.Path), d.Line+1, d.Col+1, d.Message)
			c.palette.all = append(c.palette.all, paletteItem{
				label: label, path: t.doc.Path, line: d.Line + 1, col: 1,
				detail: severityName(d.Severity),
			})
		}
	}
	c.palette.items = append(c.palette.items, c.palette.all...)
	if len(c.palette.items) == 0 {
		c.palette.kind = 0
		c.info("no problems")
	}
}

func severityName(severity int) string {
	switch severity {
	case 1:
		return "error"
	case 2:
		return "warning"
	case 3:
		return "info"
	default:
		return "hint"
	}
}

// diagnosticSeverityAt returns the earliest severity covering off and
// advances di. spans must be sorted by start.
func (c *Core) diagnosticSeverityAt(off int, di *int) int {
	for *di < len(c.lsp.spans) && c.lsp.spans[*di].end <= off {
		*di++
	}
	if *di < len(c.lsp.spans) {
		sp := c.lsp.spans[*di]
		if sp.start <= off && off < sp.end {
			return sp.severity
		}
	}
	return 0
}

// ensureDiagnosticSpans converts the active document's diagnostics from
// UTF-16 positions to byte spans. It runs only when the document or its
// diagnostics changed, not on every frame with unchanged text.
func (c *Core) ensureDiagnosticSpans() {
	if c.lsp.spansPath == c.doc.Path && c.lsp.spansVersion == c.doc.buf.Version() {
		return
	}
	c.lsp.spansPath, c.lsp.spansVersion = c.doc.Path, c.doc.buf.Version()
	c.lsp.spans = c.lsp.spans[:0]
	diags := c.lsp.diags[c.doc.Path]
	if len(diags) == 0 {
		c.lsp.lineSeverity = c.lsp.lineSeverity[:0]
		return
	}
	lines := edit.LastLine(c.text()) + 1
	if cap(c.lsp.lineSeverity) < lines {
		c.lsp.lineSeverity = make([]uint8, lines)
	}
	c.lsp.lineSeverity = c.lsp.lineSeverity[:lines]
	for i := range c.lsp.lineSeverity {
		c.lsp.lineSeverity[i] = 0
	}
	for _, d := range diags {
		lo := positionOffset(c.text(), d.Line, d.Col)
		hi := positionOffset(c.text(), d.EndLine, d.EndCol)
		if hi <= lo {
			hi = min(lo+1, c.doc.buf.Len())
		}
		c.lsp.spans = append(c.lsp.spans, diagSpan{start: lo, end: hi, severity: d.Severity})
		if d.Line >= 0 && d.Line < len(c.lsp.lineSeverity) {
			sev := uint8(min(max(d.Severity, 1), 4))
			if c.lsp.lineSeverity[d.Line] == 0 || sev < c.lsp.lineSeverity[d.Line] {
				c.lsp.lineSeverity[d.Line] = sev
			}
		}
	}
	sort.SliceStable(c.lsp.spans, func(i, j int) bool {
		if c.lsp.spans[i].start != c.lsp.spans[j].start {
			return c.lsp.spans[i].start < c.lsp.spans[j].start
		}
		return c.lsp.spans[i].end < c.lsp.spans[j].end
	})
}

// positionOffset converts an LSP line and UTF-16 column to a byte offset.
func positionOffset(s edit.Text, line, char int) int {
	if line < 0 {
		return 0
	}
	start, err := s.LineStart(line)
	if err != nil {
		return s.Len()
	}
	end, _ := s.LineEnd(line)
	if char <= 0 {
		return start
	}
	col := 0
	for p := start; p < end; {
		r, n := edit.RuneAt(s, p)
		w := 1
		if r > 0xFFFF {
			w = 2
		}
		if col+w > char {
			return p
		}
		col += w
		p += n
	}
	return end
}

func (c *Core) diagnosticStyle(severity int) ui.Style {
	switch severity {
	case 1:
		return c.theme.DiagnosticError
	case 2:
		return c.theme.DiagnosticWarn
	case 3:
		return c.theme.DiagnosticInfo
	default:
		return c.theme.DiagnosticHint
	}
}

// completionKey handles the completion popup. It returns true when the key
// was consumed.
func (c *Core) completionKey(key string) bool {
	if !c.lsp.completion.active {
		return false
	}
	switch key {
	case "<Esc>", "<C-c>":
		c.lsp.completion.active = false
		return true
	case "<Tab>", "<CR>":
		c.acceptCompletion()
		return true
	case "<C-n>", "<Down>":
		c.moveCompletion(1)
		return true
	case "<C-p>", "<Up>":
		c.moveCompletion(-1)
		return true
	}
	c.lsp.completion.active = false
	return false
}

func (c *Core) moveCompletion(delta int) {
	st := &c.lsp.completion
	if len(st.items) == 0 {
		return
	}
	st.selected = min(max(st.selected+delta, 0), len(st.items)-1)
	if st.selected < st.top {
		st.top = st.selected
	}
	if st.selected >= st.top+10 {
		st.top = st.selected - 9
	}
}

func (c *Core) acceptCompletion() {
	st := &c.lsp.completion
	if !st.active || len(st.items) == 0 {
		return
	}
	item := st.items[st.selected]
	st.active = false
	if st.version != c.doc.buf.Version() {
		c.fail("completion is stale: the buffer changed")
		return
	}
	start, end := item.Start, item.End
	if start < 0 || start > end || end > c.doc.buf.Len() {
		c.fail("completion has an invalid range")
		return
	}
	if err := c.doc.ed.ApplyExternal(AuthorUser, buffer.Edit{Start: start, End: end, Text: []byte(item.Text)}); err != nil {
		c.fail("completion: " + err.Error())
		return
	}
	c.doc.ed.SetSels([]edit.Range{edit.Cursor(start + len(item.Text))})
	c.follow()
}

// hoverKey closes the hover popup.
func (c *Core) hoverKey(key string) bool {
	if !c.lsp.hover.active {
		return false
	}
	c.lsp.hover.active = false
	return key == "<Esc>" || key == "<C-c>"
}

// completionRect returns the popup rectangle for the current cursor.
func (c *Core) completionRect() (x, y, width, height int) {
	st := &c.lsp.completion
	s := c.text()
	line := edit.LineOf(s, st.offset)
	col := c.displayCol(s, st.offset)
	ox, oy, _, _ := c.editorArea()
	x = ox + c.editorX() + c.gutterWidth(s) + col - c.left
	y = oy + c.tabRows() + line - c.top + 1
	width = 0
	for i := st.top; i < len(st.items) && i < st.top+10; i++ {
		label := st.items[i].Label
		if d := st.items[i].Detail; d != "" {
			label += "  " + d
		}
		width = max(width, ui.TextWidth(label)+4)
	}
	width = min(max(width, 24), max(c.w-4, 24))
	height = min(len(st.items), 10) + 2
	if y+height > c.h-2 {
		y = max(y-height-1, c.tabRows())
	}
	x = min(max(x, 0), max(c.w-width, 0))
	return x, y, width, height
}

// renderCompletion draws the completion popup near the cursor.
func (c *Core) renderCompletion(g *ui.Grid) ui.Cursor {
	st := &c.lsp.completion
	if !st.active || len(st.items) == 0 {
		return ui.Cursor{Shape: ui.CursorHidden}
	}
	x, y, width, height := c.completionRect()
	th := &c.theme
	g.Fill(x, y, width, height, ' ', th.Status)
	g.Fill(x, y, width, 1, ' ', th.ModeNormal)
	g.Text(x, y, x+width, " Completion ", th.ModeNormal)
	for row := 0; row < height-2; row++ {
		index := st.top + row
		if index >= len(st.items) {
			break
		}
		style := th.Status
		if index == st.selected {
			style = th.Selection
			style.Attr |= ui.Reverse
		}
		g.Fill(x, y+1+row, width, 1, ' ', style)
		item := st.items[index]
		label := item.Label
		end := g.Text(x+1, y+1+row, x+width-1, label, style)
		if item.Detail != "" && x+width-end > len(item.Detail)+2 {
			g.Text(end+2, y+1+row, x+width-1, item.Detail, th.StatusDim)
		}
	}
	g.Text(x+1, y+height-1, x+width-1, "Tab accept · Esc close", th.StatusDim)
	return ui.Cursor{Shape: ui.CursorHidden}
}

// renderHover draws the hover popup.
func (c *Core) renderHover(g *ui.Grid) ui.Cursor {
	h := &c.lsp.hover
	if !h.active || len(h.lines) == 0 {
		return ui.Cursor{Shape: ui.CursorHidden}
	}
	width := 0
	for _, line := range h.lines {
		width = max(width, ui.TextWidth(line))
	}
	width = min(max(width+2, 20), max(c.w-4, 20))
	height := len(h.lines) + 2
	ox, oy, _, areaHeight := c.editorArea()
	x := ox + c.editorX()
	y := oy + max((areaHeight-height)/2, 1)
	if y+height > oy+areaHeight {
		y = max(oy+areaHeight-height, oy)
	}
	th := &c.theme
	g.Fill(x, y, width, height, ' ', th.Status)
	g.Fill(x, y, width, 1, ' ', th.ModeNormal)
	g.Text(x, y, x+width, " Hover ", th.ModeNormal)
	for i, line := range h.lines {
		g.Text(x+1, y+1+i, x+width-1, line, th.Status)
	}
	return ui.Cursor{Shape: ui.CursorHidden}
}

// completionMouse selects and accepts an item clicked in the popup.
func (c *Core) completionMouse(m Mouse) bool {
	st := &c.lsp.completion
	if !st.active {
		return false
	}
	if m.Action != Press {
		return false
	}
	x, y, width, height := c.completionRect()
	if m.X < x || m.X >= x+width || m.Y < y || m.Y >= y+height {
		st.active = false
		return true
	}
	if row := m.Y - y - 1; row >= 0 && st.top+row < len(st.items) {
		st.selected = st.top + row
		c.acceptCompletion()
	}
	return true
}

// wrapLine wraps one line at word boundaries. It returns the line itself
// when it fits.
func wrapLine(s string, width int) []string {
	if ui.TextWidth(s) <= width {
		return []string{s}
	}
	var out []string
	var current strings.Builder
	curWidth := 0
	for _, word := range strings.Fields(s) {
		w := ui.TextWidth(word)
		if curWidth > 0 && curWidth+1+w > width {
			out = append(out, current.String())
			current.Reset()
			curWidth = 0
		}
		if curWidth > 0 {
			current.WriteByte(' ')
			curWidth++
		}
		current.WriteString(word)
		curWidth += w
	}
	if current.Len() > 0 {
		out = append(out, current.String())
	}
	if len(out) == 0 {
		out = []string{s}
	}
	return out
}

// lspCommand handles :lsp subcommands.
func (c *Core) lspCommand(arg string) {
	f := strings.Fields(arg)
	if len(f) == 0 || f[0] == "status" {
		c.syncTab()
		names := make([]string, 0, len(c.lsp.status))
		for name := range c.lsp.status {
			names = append(names, name)
		}
		sort.Strings(names)
		var b strings.Builder
		for _, name := range names {
			if b.Len() > 0 {
				b.WriteString(" · ")
			}
			b.WriteString(name + ": " + c.lsp.status[name])
		}
		if b.Len() == 0 {
			c.info("no language servers started")
		} else {
			c.info(b.String())
		}
		return
	}
	if f[0] == "restart" {
		c.fail("restart the session to restart language servers")
		return
	}
	c.fail("usage: :lsp [status]")
}

// lspDiagnosticsText is a one-line summary for the status bar.
// refreshDiagnosticText caches the E/W summary. It runs when diagnostics or
// the active buffer change, never from the render path.
func (c *Core) refreshDiagnosticText() {
	c.lsp.diagText = ""
	if c.doc.Path == "" {
		return
	}
	diags := c.lsp.diags[c.doc.Path]
	if len(diags) == 0 {
		return
	}
	errors, warnings := 0, 0
	for _, d := range diags {
		switch d.Severity {
		case 1:
			errors++
		case 2:
			warnings++
		}
	}
	switch {
	case errors > 0 && warnings > 0:
		c.lsp.diagText = fmt.Sprintf("E%d W%d", errors, warnings)
	case errors > 0:
		c.lsp.diagText = fmt.Sprintf("E%d", errors)
	case warnings > 0:
		c.lsp.diagText = fmt.Sprintf("W%d", warnings)
	default:
		c.lsp.diagText = fmt.Sprintf("%d diagnostics", len(diags))
	}
}

func (c *Core) lspDiagnosticsText() string { return c.lsp.diagText }
