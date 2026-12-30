// Package core owns editor state (buffers, windows, commands, events). All
// of it belongs to one goroutine (docs/ARCHITECTURE.md, section 13): the
// server's core loop calls Key, Mouse, DiskChanged, Render and the Core API
// methods; the in-process client used by tests does the same.
//
// The editor shell owns tabs, vertical splits, the project tree, palettes and
// tiled agent terminals alongside the active document.
package core

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

// Core is the editor state.
type Core struct {
	cfg                    config.Editor
	theme                  ui.Theme
	doc                    *Doc
	km                     vim.Keymap
	tabs                   []*tabState
	activeTab              int
	tabTop                 int
	tabHits                []tabHit
	split                  bool
	splitLeft              int
	splitRight             int
	splitWidth             int
	resizingSplit          bool
	windowPrefix           bool
	gPrefix                bool // g was pressed, waiting for t/T (tabs)
	project                projectState
	palette                paletteState
	terminals              []terminalState
	terminal               terminalState
	lastTerminalID         string
	terminalFull           bool
	terminalLayoutDirty    bool
	terminalDirection      string
	terminalExtent         int
	tileSides              [panelKindCount]string
	tileExtents            [4]int
	resizingSide           string
	toolStripY             [toolStripCount]int
	collapsed              []collapsedPanel
	collapsedHits          []collapsedHit
	agentTabActive         [4]string
	agentTabHits           []agentTabHit
	chatSnapshots          map[string]chatState
	panelHints             []panelHintHit
	projectStatusStart     int
	projectStatusEnd       int
	gitStatusStart         int
	gitStatusEnd           int
	markdownPreview        bool
	markdownTop            int
	markdownFocusLink      int
	markdownStatusStart    int
	markdownStatusEnd      int
	markdownFallbackCache  markdownCache
	review                 reviewState
	changeset              changesetState
	changesetResolvedAgent string
	changesetResolvedPath  string
	reviewAutoAgent        string
	agentReq               *AgentRequest
	taskReq                *TaskRequest
	pluginReq              *PluginRequest
	pluginCmds             map[string]pluginCommand
	pluginKeys             map[string]map[string]pluginKey
	approval               approvalState
	approvalDecision       approvalDecision
	question               questionState
	questionAnswer         QuestionResult
	questionAnswerSet      bool
	chat                   chatState
	chatReq                *ChatRequest
	problems               problemsState
	structure              structureState
	agentsRunning          int
	agentsWaiting          int
	agentsText             string
	agentsStatusStart      int
	agentsStatusEnd        int
	terminalMouseReq       *TerminalMouse
	leader                 bool
	tileLeader             bool // Space pressed in a focused non-input tile, waiting for a digit
	gitPrefix              bool
	bracketDir             int // ] or [ was pressed, waiting for c
	git                    gitState
	db                     dbState
	merge                  mergeState
	lsp                    lspState
	debug                  debugState
	test                   testState
	clipboardReq           string
	hasClipboard           bool
	openURLReq             string
	hasOpenURL             bool

	w, h      int // screen size
	top, left int // first visible line, first visible display column
	topWrap   int // first visible wrapped sub-row within top when wrap is on

	wrapPrompt       wrapPromptState
	wrapSaveSet      bool
	wrapSaveVal      bool
	scrollPrompt     scrollPromptState
	scrollSaveSet    bool
	scrollSaveVal    string
	closePrompt      closePromptState
	freeScrollActive bool

	cmd    []rune // the : command being typed
	inCmd  bool
	msg    string
	msgErr bool
	quit   bool

	detach       bool // a client asked to detach from the session
	detachPrefix bool // Ctrl-q was pressed, waiting for d

	savedPaths []string // buffers written since the last server loop turn

	pasting bool
	paste   []rune

	press struct {
		down   bool
		pos    int
		x, y   int
		at     time.Time
		clicks int
	}
	now func() time.Time

	// Reused by every frame so rendering does not allocate.
	line          []byte
	sels          []edit.Range
	num           []byte
	semStart      []int
	semEnd        []int
	semKind       []uint8
	editorGrid    ui.Grid
	splitGrid     ui.Grid
	workspaceGrid ui.Grid
}

// New opens path ("" for a scratch buffer) with the given settings.
func New(cfg config.Editor, path string) (*Core, error) {
	sides := defaultTileSides(cfg.Tiles)
	c := &Core{
		cfg:               cfg,
		theme:             ui.DefaultTheme(),
		terminalDirection: sides[panelTerminal],
		tileSides:         sides,
		now:               time.Now,
		w:                 80,
		h:                 24,
	}
	c.debug.state = DebugIdle
	c.collapsedHits = make([]collapsedHit, 0, 8)
	c.agentTabHits = make([]agentTabHit, 0, 8)
	for i := range c.toolStripY {
		c.toolStripY[i] = -1
	}
	if err := c.open(path); err != nil {
		return nil, err
	}
	c.initProject()
	c.syncAllTests()
	return c, nil
}

func (c *Core) open(path string) error {
	d, isNew, err := openDoc(path)
	if err != nil {
		return err
	}
	km, err := vim.New(c.cfg.Keys, d.ed)
	if err != nil {
		return err
	}
	t := &tabState{doc: d, km: km}
	if len(c.tabs) == 0 {
		c.tabs = append(c.tabs, t)
	} else {
		c.tabs[c.activeTab] = t
	}
	c.loadTab(c.activeTab)
	d.syncTests(c.testRoot())
	if isNew {
		c.info(fmt.Sprintf("%q [new file]", d.short()))
	}
	c.documentSwitched()
	return nil
}

// Quit reports that the editor should exit.
func (c *Core) Quit() bool { return c.quit }

// WatchPath is the file whose changes on disk the client should report with
// DiskChanged ("" for none).
func (c *Core) WatchPath() string { return c.doc.Path }

// Doc returns the open document.
func (c *Core) Doc() *Doc { return c.doc }

// Mode returns the keymap mode.
func (c *Core) Mode() vim.Mode { return c.km.Mode() }

// Message returns the current message and whether it is an error.
func (c *Core) Message() (string, bool) { return c.msg, c.msgErr }

// Warn shows a problem the client ran into (no file watcher, …).
func (c *Core) Warn(s string) { c.fail(s) }

// Info shows a status message from the server or a subsystem.
func (c *Core) Info(s string) { c.info(s) }

// MouseCapture reports whether clients should capture the mouse. `:set
// mouse=off` hands the pointer back to the surrounding terminal, where native
// text selection works even when an agent enables mouse reporting.
func (c *Core) MouseCapture() bool { return c.cfg.Mouse }

// Title is the terminal window title.
func (c *Core) Title() string {
	prefix := c.projectName()
	if prefix == "" {
		prefix = "ezh"
	}
	if c.merge.active {
		return prefix + " — merge: " + filepath.Base(c.merge.path)
	}
	if c.chatFocused() {
		return prefix + " — chat: " + c.chat.title
	}
	if c.review.kind != reviewNone {
		if c.review.kind == reviewDiff {
			return prefix + " — diff: " + c.review.title
		}
		return prefix + " — review: " + c.review.title
	}
	if c.terminal.id != "" {
		if c.terminal.kind == panelTerminal {
			return prefix + " — agent: " + c.terminal.title
		}
		if c.terminal.title != "" {
			return prefix + " — " + c.terminal.title
		}
	}
	name := c.doc.short()
	if c.doc.Dirty() {
		return prefix + " — " + name + " [+]"
	}
	return prefix + " — " + name
}

func (c *Core) info(s string) { c.msg, c.msgErr = s, false }
func (c *Core) fail(s string) { c.msg, c.msgErr = s, true }
func (c *Core) textRows() int {
	_, _, _, height := c.editorArea()
	return max(height-2-c.tabRows()-c.breadcrumbRows(), 1)
}
func (c *Core) text() edit.Text { return c.doc.ed.Text() }

// Resize sets the screen size.
func (c *Core) Resize(w, h int) {
	c.w, c.h = max(w, 1), max(h, 1)
	c.follow()
}

// Key handles one key in the keymaps' notation ("x", "<Esc>", "<C-r>").
func (c *Core) Key(k string) {
	defer c.doc.syncSyntax()
	if c.pasting {
		if r := pasteRune(k); r != 0 {
			c.paste = append(c.paste, r)
		}
		return
	}
	if c.question.active {
		c.questionKey(k)
		return
	}
	if c.wrapPrompt.active {
		c.wrapPromptKey(k)
		return
	}
	if c.scrollPrompt.active {
		c.scrollPromptKey(k)
		return
	}
	if c.closePrompt.active {
		c.closePromptKey(k)
		return
	}
	if c.approval.active {
		c.approvalKey(k)
		return
	}
	if c.merge.active {
		c.mergeKey(k)
		return
	}
	if k == "<Esc>" {
		c.gitPrefix = false
		c.bracketDir = 0
		c.leader = false
		c.tileLeader = false
		c.gPrefix = false
		c.windowPrefix = false
		c.detachPrefix = false
		c.lsp.signature.active = false
	}
	switch k {
	case "<F5>":
		if c.debugPaused() {
			c.debugContinue()
		} else if !c.debugActive() {
			c.startDebug("")
		} else {
			c.info("debug: already running")
		}
		return
	case "<S-F5>":
		c.debugStop()
		return
	case "<F9>":
		c.ToggleBreakpoint()
		return
	case "<F11>":
		c.debugStep(DebugStepInto)
		return
	case "<S-F11>":
		c.debugStep(DebugStepOut)
		return
	case "<F10>":
		if c.debugPaused() {
			c.debugStep(DebugStepOver)
			return
		}
	}
	if c.inCmd {
		c.msg = ""
		c.cmdKey(k)
		return
	}
	if c.palette.kind != 0 {
		c.paletteKey(k)
		return
	}
	if c.terminal.id != "" && c.terminal.kind != panelTerminal {
		if c.tileLeader {
			c.tileLeader = false
			if k >= "1" && k <= "9" {
				c.toggleTileShortcut(k)
				return
			}
		}
		// In a focused tile with no text input and no digit bindings,
		// Space starts the same 1..9 shortcut so a focused tile hides.
		// Git (1/2 switch views), chat, commit and db keep Space for input.
		switch c.terminal.kind {
		case panelProject, panelProblems, panelDebug, panelTest:
			if k == " " || k == "<Space>" {
				c.tileLeader = true
				return
			}
		case panelStructure:
			if !c.structure.filtering && (k == " " || k == "<Space>") {
				c.tileLeader = true
				return
			}
		}
		c.componentKey(k)
		return
	}
	if c.markdownPreview {
		c.markdownPreviewKey(k)
		return
	}
	if c.detachPrefix {
		c.detachPrefix = false
		// в is the D key in the Russian layout; the command may be typed
		// without switching back to Latin.
		if k == "d" || k == "D" || k == "в" || k == "В" {
			c.detach = true
			return
		}
		// Any other key cancels the prefix and is handled normally.
	}
	if c.lsp.hover.active && c.hoverKey(k) {
		return
	}
	if c.lsp.completion.active && c.completionKey(k) {
		return
	}
	if k == "<F1>" {
		c.openQuickHelp()
		return
	}
	c.msg = ""
	if c.inCmd {
		c.cmdKey(k)
		return
	}
	if c.palette.kind != 0 {
		c.paletteKey(k)
		return
	}
	if k == "<C-q>" {
		c.detachPrefix = true
		c.info("detach: Ctrl-q d (the session keeps running)")
		return
	}
	if command, ok := c.pluginKey(k); ok && !c.km.Pending() {
		c.exec(command)
		c.follow()
		return
	}
	if c.leader {
		c.leader = false
		c.leaderKey(k)
		return
	}
	if c.gitPrefix {
		c.gitPrefix = false
		c.gitKey(k)
		return
	}
	if c.bracketDir != 0 {
		dir := c.bracketDir
		c.bracketDir = 0
		if c.km.Mode() == vim.Normal && (k == "c" || k == "с") {
			c.jumpHunk(dir)
			return
		}
		if dir > 0 {
			c.km.Feed("]")
		} else {
			c.km.Feed("[")
		}
		c.km.Feed(k)
		c.follow()
		return
	}
	if c.windowPrefix {
		c.windowPrefix = false
		c.splitKey(k)
		return
	}
	if c.gPrefix {
		c.gPrefix = false
		if c.km.Mode() == vim.Normal {
			switch k {
			case "t", "е":
				c.nextTab(1)
				return
			case "T", "Е":
				c.nextTab(-1)
				return
			case "j", "о":
				c.moveVisualVertical(1)
				return
			case "k", "л":
				c.moveVisualVertical(-1)
				return
			}
		}
		// Not gt/gT/gj/gk: replay g so the keymap sees the whole prefix (gg, ge…).
		c.km.Feed("g")
		c.km.Feed(k)
		c.follow()
		return
	}
	if k == "<C-w>" && c.splitValid() && c.km.Mode() == vim.Normal {
		c.windowPrefix = true
		return
	}
	if (k == "g" || k == "п") && !c.projectFocused() && c.km.Mode() == vim.Normal && !c.km.Pending() {
		c.gPrefix = true
		return
	}
	if (k == "]" || k == "[") && c.km.Mode() == vim.Normal && !c.km.Pending() && c.gitSigns() {
		if k == "]" {
			c.bracketDir = 1
		} else {
			c.bracketDir = -1
		}
		return
	}
	if (k == " " || k == "<Space>") && c.km.Mode() == vim.Normal && !c.km.Pending() {
		c.leader = true
		c.info("leader: Space search · a actions · e project · i agents · d definition · h hover · p problems · o outline · s symbols · 1..9 tool windows")
		return
	}
	if k == "<C-Space>" || k == "<C-@>" || k == "<C-x>" {
		if c.km.Mode() == vim.Insert && !c.km.Pending() {
			c.complete()
			return
		}
	}
	if k == "<A-CR>" && c.km.Mode() == vim.Normal && !c.km.Pending() {
		c.codeAction()
		return
	}
	insert := c.km.Mode() == vim.Insert
	switch k {
	case "<C-s>":
		c.exec("w")
		return
	case "<PgDn>", "<PgUp>":
		c.page(k == "<PgDn>", c.textRows()-2)
		return
	case "<Up>", "<Down>":
		if c.cfg.SoftWrap() && !c.km.Pending() && (insert || c.km.Mode() == vim.Normal) {
			delta := 1
			if k == "<Up>" {
				delta = -1
			}
			c.moveVisualVertical(delta)
			return
		}
	case "<C-d>", "<C-u>", "<C-f>", "<C-b>":
		if !insert {
			n := c.textRows() / 2
			if k == "<C-f>" || k == "<C-b>" {
				n = c.textRows() - 2
			}
			c.page(k == "<C-d>" || k == "<C-f>", n)
			return
		}
	case "<C-c>":
		if !c.km.Pending() {
			if selection := c.Selection(); !selection.IsEmpty {
				c.copyToClipboard(selection.Text)
				return
			}
		}
		if !insert && c.km.Mode() == vim.Normal {
			c.info("type :q to quit, :q! to discard changes")
			return
		}
		k = "<Esc>"
	}
	if k == ":" && c.km.Mode() == vim.Normal && !c.km.Pending() {
		c.inCmd, c.cmd = true, c.cmd[:0]
		return
	}
	if k == "K" && c.km.Mode() == vim.Normal && !c.km.Pending() {
		c.hover()
		return
	}
	beforeVer := c.doc.buf.Version()
	c.km.Feed(k)
	c.follow()
	c.maybePromptWrap(beforeVer)
	if c.km.Mode() == vim.Insert {
		switch k {
		case "(", ",":
			c.requestSignature()
		case ")":
			c.lsp.signature.active = false
		}
	}
}

// keyText is the character a key inserts, or 0.
func keyText(k string) rune {
	switch k {
	case "<CR>":
		return '\n'
	case "<Tab>":
		return '\t'
	case "<Space>":
		return ' '
	case "<lt>":
		return '<'
	}
	if r := []rune(k); len(r) == 1 {
		return r[0]
	}
	return 0
}

// pasteRune is the character a key represents inside a bracketed paste,
// keeping CR and LF separate so Paste can normalize CRLF without doubling
// line breaks. Terminals send raw LF (0x0a), which tcell reports as Ctrl-J.
func pasteRune(k string) rune {
	switch k {
	case "<CR>", "<C-m>":
		return '\r'
	case "<C-j>":
		return '\n'
	case "<Tab>", "<C-i>":
		return '\t'
	}
	return keyText(k)
}

func normalizePaste(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func singleLinePaste(s string) string {
	s = strings.Trim(s, "\n")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.ReplaceAll(s, "\t", " ")
}

// Pasting reports whether a bracketed terminal paste is in progress.
func (c *Core) Pasting() bool { return c.pasting }

// Paste brackets a terminal paste: keys between Paste(true) and Paste(false)
// are inserted as text before the cursor in one undo step, whatever the
// mode, instead of being run as commands.
func (c *Core) Paste(start bool) {
	defer c.doc.syncSyntax()
	if start {
		c.pasting, c.paste = true, c.paste[:0]
		return
	}
	c.pasting = false
	if len(c.paste) == 0 {
		return
	}
	c.PasteText(string(c.paste))
}

// PasteText inserts text as one paste operation without interpreting it as keys.
func (c *Core) PasteText(text string) {
	defer c.doc.syncSyntax()
	text = normalizePaste(text)
	if text == "" {
		return
	}
	if c.question.active {
		c.questionPaste(text)
		return
	}
	if c.approval.active || c.wrapPrompt.active || c.merge.active || c.closePrompt.active {
		return
	}
	if c.inCmd {
		c.cmd = append(c.cmd, []rune(singleLinePaste(text))...)
		return
	}
	if c.palette.kind != 0 {
		if c.paletteAcceptsQuery() {
			c.palette.query = append(c.palette.query, []rune(singleLinePaste(text))...)
			c.filterPalette()
		}
		return
	}
	if c.terminal.id != "" {
		switch c.terminal.kind {
		case panelChat:
			c.chatPasteText(text)
		case panelDB:
			c.db.view = dbViewQuery
			c.dbInsertText(text)
		case panelCommit:
			if c.git.commit.focus == 1 && !c.git.commit.busy {
				c.git.commit.message = append(c.git.commit.message, []rune(text)...)
			}
		case panelGit:
			if c.git.branchForm.active {
				c.git.branchForm.name = append(c.git.branchForm.name, []rune(singleLinePaste(text))...)
			}
		}
		return
	}
	ed := c.doc.ed
	beforeVer := c.doc.buf.Version()
	if c.km.Mode() == vim.Insert {
		ed.InsertText(text)
	} else {
		ed.Begin()
		ed.Map(func(_ edit.Text, r edit.Range) edit.Range { return edit.Cursor(r.Lo()) })
		ed.InsertText(text)
		ed.ClampNormal()
		ed.End()
	}
	c.follow()
	c.maybePromptWrap(beforeVer)
}

// page moves the cursor and the view by n lines.
func (c *Core) page(down bool, n int) {
	n = max(n, 1)
	if !down {
		n = -n
	}
	s := c.text()
	if tw := c.wrapWidth(s, c.editorWidth()); tw > 0 {
		c.top, c.topWrap = c.stepVisual(s, c.top, c.topWrap, n, tw)
	} else {
		c.top = min(max(c.top+n, 0), edit.LastLine(s))
		c.topWrap = 0
	}
	c.doc.ed.Map(func(s edit.Text, r edit.Range) edit.Range {
		p, goal := edit.Vertical(s, r.Head, n, r.Goal)
		if c.km.Mode() != vim.Insert {
			p = edit.ClampNormal(s, p)
		}
		nr := edit.Cursor(p)
		nr.Goal = goal
		return nr
	})
	c.follow()
}

// primary is the selection the terminal cursor and the status line follow:
// the last one, which is also the newest one added with C.
func (c *Core) primary() edit.Range {
	c.sels = c.doc.ed.AppendSels(c.sels[:0])
	return c.sels[len(c.sels)-1]
}

// follow scrolls so the primary cursor is visible with scroll_off lines
// around it.
func (c *Core) follow() {
	c.trackStructure()
	if c.freeScrollActive {
		return
	}
	s := c.text()
	head := c.primary().Head
	rows := c.textRows()
	so := min(c.cfg.ScrollOff, (rows-1)/2)
	if tw := c.wrapWidth(s, c.editorWidth()); tw > 0 {
		c.left = 0
		lastLine := edit.LastLine(s)
		c.top = min(max(c.top, 0), lastLine)
		if n := c.lineVisualRowsWithHead(s, c.top, tw, head); c.topWrap >= n {
			c.topWrap = max(n-1, 0)
		}
		if c.topWrap < 0 {
			c.topWrap = 0
		}
		curLine, curSub, _ := c.offsetVisualPos(s, head, tw)
		upperLine, upperSub := c.stepVisual(s, curLine, curSub, -so, tw)
		if cmpVisualPos(c.top, c.topWrap, upperLine, upperSub) > 0 {
			c.top, c.topWrap = upperLine, upperSub
		}
		lowerLine, lowerSub := c.stepVisual(s, curLine, curSub, -(rows - 1 - so), tw)
		if cmpVisualPos(c.top, c.topWrap, lowerLine, lowerSub) < 0 {
			c.top, c.topWrap = lowerLine, lowerSub
		}
		c.requestGitBlame()
		return
	}
	c.topWrap = 0
	line := edit.LineOf(s, head)
	if line < c.top+so {
		c.top = max(line-so, 0)
	}
	if line > c.top+rows-1-so {
		c.top = line - (rows - 1 - so)
	}
	col := c.displayCol(s, head)
	if tw := c.editorWidth() - c.gutterWidth(s); tw > 0 {
		if col < c.left {
			c.left = col
		}
		if col >= c.left+tw {
			c.left = col - tw + 1
		}
	}
	c.requestGitBlame()
}

// loadLine copies line into c.line and returns its start offset.
func (c *Core) loadLine(s edit.Text, line int) int {
	start, _ := s.LineStart(line)
	end, _ := s.LineEnd(line)
	c.line = c.line[:0]
	s.Chunks(start, end, func(_ int, data []byte) bool {
		c.line = append(c.line, data...)
		return true
	})
	return start
}

// displayCol is the display column of off within its line, including inlay
// hints that precede off.
func (c *Core) displayCol(s edit.Text, off int) int {
	line := edit.LineOf(s, off)
	start := c.loadLine(s, line)
	col := 0
	hints := c.lineHints(start, len(c.line))
	hi := 0
	for i := 0; i < len(c.line) && start+i < off; {
		for hi < len(hints) && hints[hi].Offset == start+i {
			col += hintWidth(hints[hi])
			hi++
		}
		r, n := utf8.DecodeRune(c.line[i:])
		_, w := ui.Glyph(r, col, c.cfg.TabWidth)
		col += w
		i += n
	}
	return col
}

// runeColumn is the 0-based rune column of off within its line. It reads the
// reused line buffer, so the status line does not allocate.
func (c *Core) runeColumn(s edit.Text, off int) int {
	line := edit.LineOf(s, off)
	start := c.loadLine(s, line)
	n := 0
	for i := 0; i < len(c.line) && start+i < off; {
		_, size := utf8.DecodeRune(c.line[i:])
		i += size
		n++
	}
	return n
}

// DiskChanged reloads the active file after an external change.
func (c *Core) DiskChanged() {
	c.diskChanged(c.doc, c.km)
	c.doc.syncSyntax()
}

// DiskChangedPath reloads one open file after an external change. A clean
// buffer reloads as one undo step; unsaved edits are kept and marked as a
// conflict. Background tabs are reloaded without becoming active.
func (c *Core) DiskChangedPath(path string) {
	t, err := c.buffer(path)
	if err != nil {
		return
	}
	c.diskChanged(t.doc, t.km)
	t.doc.syncSyntax()
}

func (c *Core) diskChanged(d *Doc, km vim.Keymap) {
	if d.Path == "" {
		return
	}
	data, err := os.ReadFile(d.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if !d.gone {
			d.gone = true
			c.fail(fmt.Sprintf("%q was deleted on disk; :w writes it again", d.short()))
		}
		return
	case err != nil:
		c.fail(fmt.Sprintf("%q changed on disk but cannot be read: %v", d.short(), err))
		return
	}
	if bytes.Equal(data, d.buf.Snapshot().Bytes()) {
		d.saved, d.conflict, d.gone = d.buf.Version(), false, false
		return
	}
	if d.Dirty() {
		if !d.conflict {
			d.conflict = true
			c.fail(fmt.Sprintf("%q changed on disk and you have unsaved edits: :e! loads the disk version, :w! keeps yours", d.short()))
		}
		return
	}
	if err := d.reload(data); err != nil {
		c.fail("reload: " + err.Error())
		return
	}
	if km.Mode() != vim.Insert {
		d.ed.ClampNormal()
	}
	c.info(fmt.Sprintf("%q reloaded: it changed on disk (u undoes)", d.short()))
	if d == c.doc {
		c.gitDocChanged()
		c.follow()
	} else {
		c.requestGitRefresh()
	}
}

func (c *Core) cancelCmd() {
	c.inCmd = false
	c.project.input = projectInputNone
	c.project.target = ""
	c.test.argPrompt = scriptArgPrompt{}
}

// cmdKey edits the : command line.
func (c *Core) cmdKey(k string) {
	switch k {
	case "<Esc>", "<C-c>":
		c.cancelCmd()
	case "<CR>":
		c.inCmd = false
		if c.project.input != projectInputNone {
			c.applyProjectInput(string(c.cmd))
			return
		}
		if c.test.argPrompt.active {
			c.applyScriptArgsInput(string(c.cmd))
			return
		}
		c.exec(string(c.cmd))
	case "<BS>":
		if len(c.cmd) == 0 {
			if c.project.input == projectInputNone && !c.test.argPrompt.active {
				c.inCmd = false
			}
		} else {
			c.cmd = c.cmd[:len(c.cmd)-1]
		}
	case "<C-u>":
		c.cmd = c.cmd[:0]
	default:
		if r := keyText(k); r != 0 && r != '\n' {
			c.cmd = append(c.cmd, r)
		}
	}
}

// exec runs a : command.
func (c *Core) exec(line string) {
	f := strings.Fields(line)
	if len(f) == 0 {
		return
	}
	name, arg := f[0], strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), f[0]))
	bang := strings.HasSuffix(name, "!")
	name = strings.TrimSuffix(name, "!")
	d := c.doc
	switch name {
	case "w", "write":
		c.write(arg, bang)
	case "q", "quit", "qa", "qall":
		if c.doc != nil && (c.tabs[c.activeTab].help || c.tabs[c.activeTab].scratch) && len(c.tabs) > 1 {
			c.closeTab(bang)
			return
		}
		if c.anyDirty() && !bang {
			c.fail("unsaved changes: :w saves, :q! discards them")
			return
		}
		c.quit = true
	case "wq", "x", "exit":
		if name == "wq" || d.Dirty() || arg != "" {
			if !c.write(arg, bang) {
				return
			}
		}
		if c.anyDirty() && !bang {
			c.fail("other tabs have unsaved changes")
			return
		}
		c.quit = true
	case "e", "edit":
		c.edit(arg, bang)
	case "tabnew", "tabe", "tabedit":
		if err := c.openTab(arg); err != nil {
			c.fail(err.Error())
		}
	case "tabnext", "tabn":
		if arg == "" {
			c.nextTab(1)
		} else if n, err := strconv.Atoi(arg); err == nil && n > 0 && n <= len(c.tabs) {
			c.switchTab(n - 1)
		} else {
			c.fail("usage: :tabnext [tab-number]")
		}
	case "tabprev", "tabp", "tabprevious":
		if arg != "" {
			c.fail("usage: :tabprev")
			return
		}
		c.nextTab(-1)
	case "tabclose", "tabc":
		c.closeTab(bang)
	case "vsplit", "vs", "vsp":
		if err := c.openSplit(arg); err != nil {
			c.fail(err.Error())
		}
	case "only", "closewindow", "winc":
		c.closeSplit()
	case "wincmd", "win":
		if arg == "" {
			c.fail("usage: :wincmd h|l|w|c")
			return
		}
		c.splitKey(arg)
	case "buffers", "ls", "tabs":
		c.info(c.BufferSummary())
	case "search", "everywhere":
		c.openSearch()
	case "help", "h":
		if arg == "quick" || arg == "shortcuts" {
			c.openQuickHelp()
			return
		}
		c.openHelp(arg)
	case "shortcuts", "quickhelp":
		c.openQuickHelp()
	case "actions", "action":
		c.openActions()
	case "problems":
		c.openProblems()
	case "preview", "markdown":
		c.toggleMarkdownPreview()
	case "symbols", "outline":
		if arg == "" {
			c.documentSymbols()
		} else {
			c.workspaceSymbols(arg)
		}
	case "calls", "callers":
		out := arg == "out" || arg == "outgoing" || arg == "o"
		c.calls(out)
	case "hover":
		c.hover()
	case "definition", "goto":
		c.definition()
	case "references", "refs":
		c.references()
	case "rename":
		c.rename(arg)
	case "codeaction", "fix":
		c.codeAction()
	case "format", "fmt":
		c.formatBuffer()
	case "complete", "completion":
		c.complete()
	case "lsp":
		c.lspCommand(arg)
	case "project", "tree":
		switch arg {
		case "":
			c.toggleProject()
		case "reveal", "select", "find":
			c.revealInProject()
		default:
			c.fail("usage: :project [reveal]")
		}
	case "set":
		switch arg {
		case "number", "nu":
			c.cfg.LineNumbers = true
			c.follow()
		case "nonumber", "nonu":
			c.cfg.LineNumbers = false
			c.follow()
		case "wrap":
			c.cfg.Wrap = config.BoolPtr(true)
			c.wrapPrompt.active = false
			c.wrapPrompt.dismissed = true
			c.left = 0
			c.topWrap = 0
			c.follow()
		case "wrap=word":
			c.cfg.Wrap = config.BoolPtr(true)
			c.cfg.WrapMode = "word"
			c.wrapPrompt.active = false
			c.wrapPrompt.dismissed = true
			c.left = 0
			c.topWrap = 0
			c.follow()
		case "wrap=char":
			c.cfg.Wrap = config.BoolPtr(true)
			c.cfg.WrapMode = "char"
			c.wrapPrompt.active = false
			c.wrapPrompt.dismissed = true
			c.left = 0
			c.topWrap = 0
			c.follow()
		case "nowrap":
			c.cfg.Wrap = config.BoolPtr(false)
			c.wrapPrompt.active = false
			c.wrapPrompt.dismissed = true
			c.topWrap = 0
			c.follow()
		case "breakindent", "bri":
			c.cfg.BreakIndent = config.BoolPtr(true)
			c.topWrap = 0
			c.follow()
		case "nobreakindent", "nobri":
			c.cfg.BreakIndent = config.BoolPtr(false)
			c.topWrap = 0
			c.follow()
		case "inlayhints", "inlay":
			c.cfg.InlayHints = true
			c.requestInlayHints()
		case "noinlayhints", "noinlay":
			c.cfg.InlayHints = false
			c.lsp.hints = c.lsp.hints[:0]
			c.lsp.hintsPath, c.lsp.hintsVersion = "", 0
		case "breadcrumbs", "crumbs":
			c.cfg.Breadcrumbs = true
			c.requestStructure()
			c.rebuildCrumbs()
			c.follow()
		case "nobreadcrumbs", "nocrumbs":
			c.cfg.Breadcrumbs = false
			c.rebuildCrumbs()
			c.follow()
		case "toolstrip":
			c.cfg.ToolStrip = true
			c.terminalLayoutDirty = true
		case "notoolstrip":
			c.cfg.ToolStrip = false
			c.terminalLayoutDirty = true
		case "mouse", "mouse=on", "mouse=1":
			c.cfg.Mouse = true
		case "nomouse", "mouse=off", "mouse=0":
			c.cfg.Mouse = false
		case "scroll=free", "mousescroll=free":
			c.setMouseScroll("free")
		case "scroll=cursor", "mousescroll=cursor":
			c.setMouseScroll("cursor")
		default:
			c.fail("usage: :set number|nonumber|wrap|wrap=word|wrap=char|nowrap|breakindent|nobreakindent|inlayhints|noinlayhints|toolstrip|notoolstrip|mouse=on|mouse=off|scroll=free|scroll=cursor")
		}
	case "buffer", "b":
		t, err := c.buffer(arg)
		if err != nil {
			c.fail(err.Error())
			return
		}
		for i, candidate := range c.tabs {
			if candidate == t {
				c.switchTab(i)
				return
			}
		}
	case "keys":
		if arg == "" {
			c.info("keys = " + c.km.Name())
			return
		}
		if err := c.SetKeys(arg); err != nil {
			c.fail(err.Error())
		}
	case "agent":
		c.agentCommand(arg)
	case "tile":
		c.tileCommand(arg)
	case "task":
		c.taskCommand(arg)
	case "test":
		c.testCommand(arg)
	case "shell", "sh":
		c.shellCommand(arg)
	case "update":
		c.updateCommand(arg)
	case "review", "changeset":
		if err := c.openChangesetList(arg); err != nil {
			c.fail(err.Error())
		}
	case "git":
		c.gitCommand(arg)
	case "diff":
		c.diffCommand(arg)
	case "diffthis":
		c.diffThisCommand()
	case "db", "database":
		c.dbCommand(arg)
	case "debug":
		c.debugCommand(arg)
	case "break", "breakpoint":
		c.breakCommand(arg)
	case "detach":
		c.detach = true
	case "plugins":
		c.info(c.pluginSummary())
	default:
		if cmd, ok := c.pluginCmds[name]; ok {
			c.pluginReq = &PluginRequest{Plugin: cmd.plugin, Command: name, Arg: arg}
			return
		}
		if n, err := strconv.Atoi(name); err == nil {
			s := c.text()
			d.ed.SetSels([]edit.Range{edit.Cursor(edit.GotoLine(s, n-1))})
			c.km.Feed("<Esc>")
			c.follow()
			return
		}
		c.fail(fmt.Sprintf("unknown command :%s", name))
	}
}

func (c *Core) write(arg string, bang bool) bool {
	d := c.doc
	if arg != "" {
		abs, err := filepath.Abs(arg)
		if err != nil {
			c.fail(err.Error())
			return false
		}
		if abs != d.Path {
			if _, err := os.Stat(abs); err == nil && !bang {
				c.fail(fmt.Sprintf("%q exists: :w! %s overwrites it", arg, arg))
				return false
			}
			d.setPath(abs)
			d.conflict, d.gone = false, false
			d.syncTests(c.testRoot())
		}
	}
	if d.Path == "" {
		c.fail("no file name: :w <path>")
		return false
	}
	if d.conflict && !bang {
		c.fail(fmt.Sprintf("%q changed on disk since it was loaded: :w! overwrites it, :e! loads it", d.short()))
		return false
	}
	n, err := d.save()
	if err != nil {
		c.fail("write: " + err.Error())
		return false
	}
	c.savedPaths = append(c.savedPaths, d.Path)
	c.gitDocChanged()
	c.info(fmt.Sprintf("%q %dL, %dB written", d.short(), d.buf.Snapshot().LineCount(), n))
	c.requestInlayHints()
	c.requestSemanticTokens()
	c.requestStructure()
	return true
}

func (c *Core) edit(arg string, bang bool) {
	d := c.doc
	if arg == "" || filepath.Clean(arg) == d.Name || arg == d.Path {
		if d.Path == "" {
			c.fail("no file name: :e <path>")
			return
		}
		if d.Dirty() && !bang {
			c.fail("unsaved changes: :e! discards them and loads the file")
			return
		}
		data, err := os.ReadFile(d.Path)
		if err != nil {
			c.fail(err.Error())
			return
		}
		c.km.Feed("<Esc>")
		if err := d.reload(data); err != nil {
			c.fail(err.Error())
			return
		}
		d.ed.ClampNormal()
		c.gitDocChanged()
		c.info(fmt.Sprintf("%q loaded from disk (u undoes)", d.short()))
		c.follow()
		return
	}
	if d.Dirty() && !bang {
		c.fail(fmt.Sprintf("unsaved changes in %q: :w first, or :e! %s to discard them", d.short(), arg))
		return
	}
	if err := c.open(arg); err != nil {
		c.fail(err.Error())
		return
	}
	c.follow()
}
