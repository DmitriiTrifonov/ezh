package core

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DmitriiTrifonov/ezh/internal/buffer"
	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/syntax"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

// ChatKind is what the chat window asks the server to do.
type ChatKind uint8

const (
	ChatPrompt ChatKind = iota + 1 // send ChatRequest.Text as a user message
	ChatCancel                     // cancel the running prompt turn
	ChatClose                      // stop the agent and close the conversation
	ChatUsage                      // display live usage/context stats without blocking
	ChatConfig                     // handle local ACP config commands (/model, /effort)
)

// ChatRequest is one action the ACP chat window needs from the server. The
// core only records it; the ACP client lives off the core goroutine.
type ChatRequest struct {
	Kind ChatKind
	ID   string
	Text string
}

type chatPosition struct {
	line int
	off  int
}

type chatSelection struct {
	start, end chatPosition
	active     bool
	dragging   bool
}

type chatCell struct {
	x    int32
	ch   rune
	st   ui.Style
	line int32
	off  int32
	link int32 // -1 if not a link, else index into chatLayoutCache.links
}

type chatRow struct {
	start    int
	end      int
	line     int32
	startOff int32
	endOff   int32
}

type chatLayoutCache struct {
	valid       bool
	version     uint64
	width       int
	tabWidth    int
	wordWrap    bool
	breakIndent bool

	rows  []chatRow
	cells []chatCell
	links []string
}

type chatGlyph struct {
	r    rune
	st   ui.Style
	off  int32
	end  int32 // byte offset immediately after this rune in the source line
	link int32
}

type chatSegment struct {
	rawStart  int
	bodyStart int
	end       int
}

type chatTable struct {
	header    []string
	headerSeg int
	aligns    []markdownAlign
	body      [][]string
	bodySegs  []int
	endSeg    int
}

type chatVimState struct {
	active   bool
	buf      *buffer.Buffer
	ed       *edit.Editor
	km       vim.Keymap
	selStart int
	selEnd   int
	hasSel   bool
}

type chatState struct {
	id              string
	title           string
	lines           []string
	version         uint64
	top             int
	follow          bool
	input           string
	cursor          int
	goalCol         int
	vim             chatVimState
	busy            bool
	closed          bool
	status          string
	queued          int    // follow-up messages waiting for the busy turn
	statusLine      string // cached status word; the render path must not allocate
	active          bool
	selection       chatSelection
	clipboard       string
	cache           chatLayoutCache
	pressLinkTarget string
	pressDragged    bool
}

// ShowChat opens (or refreshes) the conversation of one ACP agent as a tile.
// lines is the transcript so far; the server owns it so closing and reopening
// the window loses nothing.
func (c *Core) ShowChat(id, title string, lines []string, busy bool, status string) {
	if id == "" {
		return
	}
	state := terminalState{id: id, title: title, kind: panelChat}
	if c.chat.id != "" && c.chat.id != id {
		previousID := c.chat.id
		clipboard := c.chat.clipboard
		c.chat.active = false
		if c.chatSnapshots == nil {
			c.chatSnapshots = make(map[string]chatState)
		}
		c.chatSnapshots[previousID] = c.chat
		if saved, ok := c.chatSnapshots[id]; ok {
			c.chat = saved
			delete(c.chatSnapshots, id)
		} else {
			c.chat = chatState{clipboard: clipboard}
		}
		if index := c.terminalIndex(previousID); index >= 0 {
			previous := &c.terminals[index]
			previous.tabbed = true
			state.tabbed = true
			state.side = previous.side
		}
	}
	c.chat.id = id
	c.chat.title = title
	c.chat.lines = append(c.chat.lines[:0], lines...)
	c.chat.version++
	c.chat.busy = busy
	c.chat.closed = false
	c.chat.status = status
	c.chat.active = true
	c.chat.selection = chatSelection{}
	c.chat.pressLinkTarget = ""
	c.chat.pressDragged = false
	c.chat.goalCol = -1
	c.chat.follow = true
	c.chat.top = max(len(c.chat.lines)-1, 0)
	c.refreshChatStatusLine()
	state.status = c.chat.statusLine
	c.showPanel(state)
}

// ChatLine appends one complete transcript line to the active chat or its
// background tab snapshot. Updates for a closed chat are dropped; the server
// keeps the history.
func (c *Core) ChatLine(id, text string) {
	if text == "" {
		return
	}
	if c.chat.id != id {
		if saved, ok := c.chatSnapshots[id]; ok {
			saved.lines = append(saved.lines, text)
			saved.version++
			if saved.follow {
				saved.top = max(len(saved.lines)-1, 0)
			}
			c.chatSnapshots[id] = saved
		}
		return
	}
	if !c.chat.active {
		return
	}
	c.chat.lines = append(c.chat.lines, text)
	c.chat.version++
	if c.chat.follow {
		c.chat.top = max(len(c.chat.lines)-1, 0)
	}
}

// ChatAppend appends streamed text to the last transcript line, creating one
// when the message starts.
func (c *Core) ChatAppend(id, text string) {
	if text == "" {
		return
	}
	if c.chat.id != id {
		if saved, ok := c.chatSnapshots[id]; ok {
			saved.version++
			if len(saved.lines) == 0 {
				saved.lines = append(saved.lines, text)
			} else {
				saved.lines[len(saved.lines)-1] += text
			}
			c.chatSnapshots[id] = saved
		}
		return
	}
	if !c.chat.active {
		return
	}
	c.chat.version++
	if len(c.chat.lines) == 0 {
		c.chat.lines = append(c.chat.lines, text)
		return
	}
	c.chat.lines[len(c.chat.lines)-1] += text
}

// ClearChat removes the visible transcript while keeping the conversation open.
func (c *Core) ClearChat(id string) {
	if c.chat.id != id {
		if saved, ok := c.chatSnapshots[id]; ok {
			saved.lines = saved.lines[:0]
			saved.version++
			saved.selection = chatSelection{}
			saved.pressLinkTarget = ""
			saved.pressDragged = false
			saved.top = 0
			saved.follow = true
			c.chatSnapshots[id] = saved
		}
		return
	}
	if !c.chat.active {
		return
	}
	c.chat.lines = c.chat.lines[:0]
	c.chat.version++
	c.chat.selection = chatSelection{}
	c.chat.pressLinkTarget = ""
	c.chat.pressDragged = false
	c.chat.top = 0
	c.chat.follow = true
}

// SetChatBusy updates the running state and status line of the chat.
func (c *Core) SetChatBusy(id string, busy bool, status string) {
	if c.chat.id != id {
		if saved, ok := c.chatSnapshots[id]; ok {
			saved.busy = busy
			saved.status = status
			refreshChatStatusLine(&saved)
			c.chatSnapshots[id] = saved
		}
		return
	}
	if !c.chat.active {
		return
	}
	c.chat.busy = busy
	c.chat.status = status
	c.refreshChatStatusLine()
}

// SetChatQueued records how many follow-up messages wait for the busy turn.
// The chat status line shows the count (working · queued: N); the string is
// cached here so rendering stays allocation-free.
func (c *Core) SetChatQueued(id string, n int) {
	if n < 0 {
		n = 0
	}
	if c.chat.id != id {
		if saved, ok := c.chatSnapshots[id]; ok {
			saved.queued = n
			refreshChatStatusLine(&saved)
			c.chatSnapshots[id] = saved
		}
		return
	}
	// Track the count even while the window is hidden so reopening the
	// chat shows the right number.
	c.chat.queued = n
	c.refreshChatStatusLine()
}

// CloseChat marks a conversation finished, usually because the agent exited.
func (c *Core) CloseChat(id, status string) {
	c.collapsed = removeCollapsed(c.collapsed, id)
	if c.chat.id != id {
		if saved, ok := c.chatSnapshots[id]; ok {
			saved.busy = false
			saved.closed = true
			saved.queued = 0
			saved.vim = chatVimState{}
			saved.status = status
			refreshChatStatusLine(&saved)
			if status != "" {
				saved.lines = append(saved.lines, status)
				saved.version++
			}
			c.chatSnapshots[id] = saved
		}
		return
	}
	if !c.chat.active {
		return
	}
	c.chat.busy = false
	c.chat.closed = true
	c.chat.queued = 0
	c.chat.vim = chatVimState{}
	c.chat.status = status
	c.refreshChatStatusLine()
	if status != "" {
		c.chat.lines = append(c.chat.lines, status)
		c.chat.version++
	}
}

// ChatActive reports whether the chat window is on screen.
func (c *Core) ChatActive() bool { return c.chat.active }

// chatFocused reports whether the chat tile has keyboard focus.
func (c *Core) chatFocused() bool { return c.chat.id != "" && c.terminal.id == c.chat.id }

// TakeChatRequest returns and clears the pending chat action.
func (c *Core) TakeChatRequest() (ChatRequest, bool) {
	if c.chatReq == nil {
		return ChatRequest{}, false
	}
	req := *c.chatReq
	c.chatReq = nil
	return req, true
}

// chatKey handles keys while the chat window is open. The detach prefix still
// works; every other key belongs to the input line or the scrollback.
func (c *Core) chatKey(k string) {
	if c.detachPrefix {
		c.detachPrefix = false
		if k == "d" || k == "D" || k == "в" || k == "В" {
			c.detach = true
		}
		return
	}
	if k == "<C-q>" {
		c.detachPrefix = true
		return
	}
	if k == "<F10>" {
		c.FocusEditor()
		return
	}
	if c.chat.vim.active {
		c.chatVimKey(k)
		return
	}
	switch k {
	case "<C-g>":
		if !c.chat.closed {
			c.enterChatVim()
		}
	case "<Esc>":
		c.chat.active = false
		c.collapseTerminal(c.chat.id)
	case "<C-c>":
		if c.chat.selection.active {
			c.copyChatSelection()
		} else if c.chat.busy {
			c.chatReq = &ChatRequest{Kind: ChatCancel, ID: c.chat.id}
		}
	case "<C-v>":
		if !c.chat.closed && c.chat.clipboard != "" {
			c.chatInsertInput(c.chat.clipboard)
		}
	case "<CR>":
		c.submitChatInput()
	case "<S-CR>", "<A-CR>":
		if !c.chat.closed {
			c.chatInsertInput("\n")
		}
	case "<BS>":
		if !c.chat.closed {
			c.chatBackspace()
		}
	case "<Del>":
		if !c.chat.closed {
			c.chatDelete()
		}
	case "<Left>":
		c.chatMoveLeft()
	case "<Right>":
		c.chatMoveRight()
	case "<Home>":
		c.chatMoveHome()
	case "<End>":
		c.chatMoveEnd()
	case "<Up>":
		if !c.chatMoveVertical(-1) {
			c.chat.top = max(c.chat.top-1, 0)
			c.chat.follow = false
		}
	case "<Down>":
		if !c.chatMoveVertical(1) {
			c.chat.top++
			c.chat.follow = true
		}
	case "<PgUp>":
		c.chat.top = max(c.chat.top-c.chatRows(), 0)
		c.chat.follow = false
	case "<PgDn>":
		c.chat.top += c.chatRows()
		c.chat.follow = true
	default:
		if c.chat.closed {
			return
		}
		if k == " " || k == "<Space>" {
			c.chatInsertInput(" ")
			return
		}
		if utf8.RuneCountInString(k) == 1 && k != "" && k[0] >= 0x20 {
			c.chatInsertInput(k)
		}
	}
}

func (c *Core) chatClampCursor() int {
	pos := min(max(c.chat.cursor, 0), len(c.chat.input))
	for pos > 0 && pos < len(c.chat.input) && !utf8.RuneStart(c.chat.input[pos]) {
		pos--
	}
	c.chat.cursor = pos
	return pos
}

func (c *Core) chatInputVisibleWidth() int {
	if c.chat.id != "" {
		if index := c.terminalIndex(c.chat.id); index >= 0 {
			_, _, w, _ := c.terminalRect(index)
			return max(w-4, 1)
		}
	}
	return max(c.w-4, 1)
}

func (c *Core) chatInsertInput(text string) {
	if text == "" {
		return
	}
	pos := c.chatClampCursor()
	c.chat.input = c.chat.input[:pos] + text + c.chat.input[pos:]
	c.chat.cursor = pos + len(text)
	c.chat.goalCol = -1
}

func (c *Core) chatBackspace() {
	pos := c.chatClampCursor()
	if pos == 0 {
		return
	}
	_, size := utf8.DecodeLastRuneInString(c.chat.input[:pos])
	c.chat.input = c.chat.input[:pos-size] + c.chat.input[pos:]
	c.chat.cursor = pos - size
	c.chat.goalCol = -1
}

func (c *Core) chatDelete() {
	pos := c.chatClampCursor()
	if pos >= len(c.chat.input) {
		return
	}
	_, size := utf8.DecodeRuneInString(c.chat.input[pos:])
	c.chat.input = c.chat.input[:pos] + c.chat.input[pos+size:]
	c.chat.goalCol = -1
}

func (c *Core) chatMoveLeft() {
	pos := c.chatClampCursor()
	if pos > 0 {
		_, size := utf8.DecodeLastRuneInString(c.chat.input[:pos])
		c.chat.cursor = pos - size
	}
	c.chat.goalCol = -1
}

func (c *Core) chatMoveRight() {
	pos := c.chatClampCursor()
	if pos < len(c.chat.input) {
		_, size := utf8.DecodeRuneInString(c.chat.input[pos:])
		c.chat.cursor = pos + size
	}
	c.chat.goalCol = -1
}

func (c *Core) chatMoveHome() {
	pos := c.chatClampCursor()
	visible := c.chatInputVisibleWidth()
	wordWrap := c.cfg.WordWrap()
	curRow, _, _ := chatInputCursorPos(c.chat.input, pos, visible, wordWrap)
	rowStart := chatInputRowStart(c.chat.input, curRow, visible, wordWrap)
	if pos != rowStart {
		c.chat.cursor = rowStart
	} else if nl := strings.LastIndexByte(c.chat.input[:pos], '\n'); nl >= 0 {
		c.chat.cursor = nl + 1
	} else {
		c.chat.cursor = 0
	}
	c.chat.goalCol = -1
}

func (c *Core) chatMoveEnd() {
	pos := c.chatClampCursor()
	visible := c.chatInputVisibleWidth()
	wordWrap := c.cfg.WordWrap()
	curRow, _, _ := chatInputCursorPos(c.chat.input, pos, visible, wordWrap)
	rowEnd := chatInputRowEnd(c.chat.input, curRow, visible, wordWrap)
	if pos != rowEnd {
		c.chat.cursor = rowEnd
	} else if nl := strings.IndexByte(c.chat.input[pos:], '\n'); nl >= 0 {
		c.chat.cursor = pos + nl
	} else {
		c.chat.cursor = len(c.chat.input)
	}
	c.chat.goalCol = -1
}

func (c *Core) chatMoveVertical(delta int) bool {
	if c.chat.input == "" {
		return false
	}
	pos := c.chatClampCursor()
	visible := c.chatInputVisibleWidth()
	wordWrap := c.cfg.WordWrap()
	curRow, curCol, totalRows := chatInputCursorPos(c.chat.input, pos, visible, wordWrap)
	targetRow := curRow + delta
	if targetRow < 0 || targetRow >= totalRows {
		return false
	}
	if c.chat.goalCol < 0 {
		c.chat.goalCol = curCol
	}
	c.chat.cursor = chatInputOffsetAt(c.chat.input, targetRow, c.chat.goalCol, visible, wordWrap)
	return true
}

func isChatUsageCommand(s string) bool {
	trimmed := strings.TrimSpace(s)
	return trimmed == "/usage" || strings.HasPrefix(trimmed, "/usage ")
}

func isChatConfigCommand(s string) bool {
	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(trimmed, "/") {
		return false
	}
	name := trimmed[1:]
	if idx := strings.IndexAny(name, " \t\n"); idx >= 0 {
		name = name[:idx]
	}
	switch strings.ToLower(name) {
	case "model", "effort", "thinking":
		return true
	}
	return false
}

func (c *Core) submitChatInput() {
	if c.chat.closed || c.chat.input == "" || c.chat.id == "" {
		return
	}
	if isChatUsageCommand(c.chat.input) {
		c.chatReq = &ChatRequest{Kind: ChatUsage, ID: c.chat.id, Text: strings.TrimSpace(c.chat.input)}
		c.chat.input = ""
		c.chat.cursor = 0
		c.chat.goalCol = -1
		if c.chat.vim.active {
			c.resetChatVimBuffer()
		}
		c.chat.follow = true
		return
	}
	if isChatConfigCommand(c.chat.input) {
		if c.chat.busy {
			c.info("agent is busy (/usage works now, Ctrl-c cancels)")
			return
		}
		c.chatReq = &ChatRequest{Kind: ChatConfig, ID: c.chat.id, Text: strings.TrimSpace(c.chat.input)}
		c.chat.input = ""
		c.chat.cursor = 0
		c.chat.goalCol = -1
		if c.chat.vim.active {
			c.resetChatVimBuffer()
		}
		c.chat.follow = true
		return
	}
	if c.chat.busy {
		// While the agent works, every other submission becomes a
		// follow-up: the server queues it (or handles /steer and
		// /queue) and dispatches it after the running turn.
		c.chatReq = &ChatRequest{Kind: ChatPrompt, ID: c.chat.id, Text: strings.TrimSpace(c.chat.input)}
		c.chat.input = ""
		c.chat.cursor = 0
		c.chat.goalCol = -1
		if c.chat.vim.active {
			c.resetChatVimBuffer()
		}
		c.chat.follow = true
		return
	}
	c.chat.lines = append(c.chat.lines, "you: "+c.chat.input)
	if strings.HasPrefix(c.chat.input, "/") {
		c.chat.lines = append(c.chat.lines, "")
	}
	c.chat.version++
	c.chatReq = &ChatRequest{Kind: ChatPrompt, ID: c.chat.id, Text: c.chat.input}
	c.chat.input = ""
	c.chat.cursor = 0
	c.chat.goalCol = -1
	if c.chat.vim.active {
		c.resetChatVimBuffer()
	}
	c.chat.follow = true
	c.chat.top = max(len(c.chat.lines)-1, 0)
}

func (c *Core) chatPasteText(text string) {
	if c.chat.closed || text == "" {
		return
	}
	if !c.chat.vim.active {
		c.chatInsertInput(text)
		return
	}
	ed := c.chat.vim.ed
	if c.chat.vim.km.Mode() == vim.Insert {
		ed.InsertText(text)
	} else {
		ed.Begin()
		ed.Map(func(_ edit.Text, r edit.Range) edit.Range { return edit.Cursor(r.Lo()) })
		ed.InsertText(text)
		ed.ClampNormal()
		ed.End()
	}
	c.syncChatFromVim()
}

func (c *Core) toggleChatVim() {
	if c.chat.closed {
		return
	}
	if c.chat.vim.active {
		c.exitChatVim()
	} else {
		c.enterChatVim()
	}
}

func (c *Core) resetChatVimBuffer() {
	buf := buffer.New([]byte(c.chat.input))
	ed := edit.New(buf, AuthorUser)
	km, err := vim.New("vim", ed)
	if err != nil {
		c.chat.vim = chatVimState{}
		return
	}
	pos := edit.ClampNormal(ed.Text(), c.chatClampCursor())
	ed.SetSels([]edit.Range{edit.Cursor(pos)})
	c.chat.vim = chatVimState{
		active: true,
		buf:    buf,
		ed:     ed,
		km:     km,
	}
	c.syncChatFromVim()
}

func (c *Core) enterChatVim() {
	c.resetChatVimBuffer()
	if c.chat.vim.active {
		c.info("ACP chat: Vim mode (Esc to exit, Ctrl-g to toggle)")
	}
}

func (c *Core) exitChatVim() {
	if !c.chat.vim.active {
		return
	}
	c.syncChatFromVim()
	c.chat.vim = chatVimState{}
	c.info("ACP chat: Vim mode off")
}

func (c *Core) syncChatFromVim() {
	if !c.chat.vim.active || c.chat.vim.ed == nil {
		return
	}
	s := c.chat.vim.ed.Text()
	c.chat.input = s.String()
	sels := c.chat.vim.ed.Sels()
	prim := sels[len(sels)-1]
	c.chat.cursor = min(max(prim.Head, 0), len(c.chat.input))
	c.chat.goalCol = -1
	mode := c.chat.vim.km.Mode()
	if (mode == vim.Visual || mode == vim.VisualLine) && len(c.chat.input) > 0 {
		lo := prim.Lo()
		hi := edit.Next(s, prim.Hi())
		if mode == vim.VisualLine {
			sp := edit.LineSpan(s, lo, prim.Hi())
			lo, hi = sp.Start, sp.End
		}
		c.chat.vim.selStart = lo
		c.chat.vim.selEnd = hi
		c.chat.vim.hasSel = hi > lo
	} else {
		c.chat.vim.hasSel = false
	}
}

func (c *Core) chatVimModeLabel() string {
	if !c.chat.vim.active || c.chat.vim.km == nil {
		return ""
	}
	switch c.chat.vim.km.Mode() {
	case vim.Insert:
		return " · VIM INSERT"
	case vim.Visual, vim.VisualLine:
		return " · VIM VISUAL"
	default:
		return " · VIM NORMAL"
	}
}

func (c *Core) chatVimKey(k string) {
	if k == "<C-g>" {
		c.exitChatVim()
		return
	}
	switch k {
	case "<PgUp>":
		c.chat.top = max(c.chat.top-c.chatRows(), 0)
		c.chat.follow = false
		return
	case "<PgDn>":
		c.chat.top += c.chatRows()
		c.chat.follow = true
		return
	case "<C-c>":
		if c.chat.selection.active {
			c.copyChatSelection()
			return
		}
		if c.chat.busy {
			c.chatReq = &ChatRequest{Kind: ChatCancel, ID: c.chat.id}
			return
		}
		if c.chat.vim.km.Mode() != vim.Normal || c.chat.vim.km.Pending() {
			c.chat.vim.km.Feed("<Esc>")
			c.syncChatFromVim()
		}
		return
	case "<C-v>":
		if !c.chat.closed && c.chat.clipboard != "" {
			c.chatPasteText(c.chat.clipboard)
		}
		return
	case "<Esc>":
		if c.chat.vim.km.Mode() != vim.Normal || c.chat.vim.km.Pending() {
			c.chat.vim.km.Feed("<Esc>")
			c.syncChatFromVim()
			return
		}
		c.exitChatVim()
		return
	}
	if c.chat.closed {
		return
	}
	mode := c.chat.vim.km.Mode()
	pending := c.chat.vim.km.Pending()
	if k == "<CR>" {
		if mode == vim.Normal && !pending {
			c.submitChatInput()
			return
		}
		if mode == vim.Insert {
			c.chat.vim.km.Feed("<CR>")
			c.syncChatFromVim()
			return
		}
	}
	if k == "<S-CR>" || k == "<A-CR>" {
		if mode == vim.Insert {
			c.chat.vim.km.Feed("<CR>")
		} else {
			c.chat.vim.km.Feed("o")
		}
		c.syncChatFromVim()
		return
	}
	if !pending && (k == "<Up>" || k == "<Down>") && mode != vim.Visual && mode != vim.VisualLine {
		delta := 1
		if k == "<Up>" {
			delta = -1
		}
		if c.chatMoveVertical(delta) {
			pos := c.chat.cursor
			if mode != vim.Insert {
				pos = edit.ClampNormal(c.chat.vim.ed.Text(), pos)
			}
			c.chat.vim.ed.SetSels([]edit.Range{edit.Cursor(pos)})
			savedGoal := c.chat.goalCol
			c.syncChatFromVim()
			c.chat.goalCol = savedGoal
			return
		}
		if delta < 0 {
			c.chat.top = max(c.chat.top-1, 0)
			c.chat.follow = false
		} else {
			c.chat.top++
			c.chat.follow = true
		}
		return
	}
	if mode == vim.Normal && !pending && c.chat.input == "" {
		if k == "k" {
			c.chat.top = max(c.chat.top-1, 0)
			c.chat.follow = false
			return
		}
		if k == "j" {
			c.chat.top++
			c.chat.follow = true
			return
		}
	}
	c.chat.vim.km.Feed(k)
	c.syncChatFromVim()
}

func chatPositionLess(a, b chatPosition) bool {
	return a.line < b.line || a.line == b.line && a.off < b.off
}

func (c *Core) selectedChatText() string {
	if !c.chat.selection.active {
		return ""
	}
	start, end := c.chat.selection.start, c.chat.selection.end
	if chatPositionLess(end, start) {
		start, end = end, start
	}
	if start.line < 0 || end.line >= len(c.chat.lines) {
		return ""
	}
	if start.line == end.line {
		line := c.chat.lines[start.line]
		return line[min(start.off, len(line)):min(end.off, len(line))]
	}
	var b strings.Builder
	b.WriteString(c.chat.lines[start.line][min(start.off, len(c.chat.lines[start.line])):])
	for line := start.line + 1; line < end.line; line++ {
		b.WriteByte('\n')
		b.WriteString(c.chat.lines[line])
	}
	b.WriteByte('\n')
	last := c.chat.lines[end.line]
	b.WriteString(last[:min(end.off, len(last))])
	return b.String()
}

func (c *Core) copyChatSelection() {
	text := c.selectedChatText()
	if text == "" {
		return
	}
	c.chat.clipboard = text
	c.copyToClipboard(text)
	c.info("ACP chat selection copied; Ctrl-v inserts it into the input")
}

// chatRows is the number of transcript rows visible above the input line.
func (c *Core) chatRows() int {
	if c.chat.id != "" {
		if index := c.terminalIndex(c.chat.id); index >= 0 {
			_, _, w, h := c.terminalRect(index)
			return max(h-chatInputRows(c.chat.input, w)-1-c.agentTabRows(&c.terminals[index]), 1)
		}
	}
	return max(c.h-3, 1)
}

// chatStatusLine is the chat tile's status word (the title is rendered
// first). It returns a cached string so the render path never allocates.
func (c *Core) chatStatusLine() string { return c.chat.statusLine }

func (c *Core) refreshChatStatusLine() { refreshChatStatusLine(&c.chat) }

func refreshChatStatusLine(st *chatState) {
	switch {
	case st.closed:
		st.statusLine = "agent exited"
	case st.busy && st.queued > 0:
		st.statusLine = fmt.Sprintf("working · queued: %d", st.queued)
	case st.busy:
		st.statusLine = "working"
	case st.status != "":
		st.statusLine = st.status
	default:
		st.statusLine = "ready"
	}
}

// chatInputRows is the number of rows needed to show the whole input in word-wrap mode.
func chatInputRows(s string, w int) int {
	return chatInputRowsMode(s, w, true)
}

func chatInputRowsMode(s string, w int, wordWrap bool) int {
	visible := max(w-4, 1)
	rows, start := 0, 0
	for {
		_, next, more := nextTextWrapRow(s, start, visible, wordWrap, false)
		rows++
		if !more {
			return rows
		}
		start = next
	}
}

func chatInputCursorPos(s string, cursor, visible int, wordWrap bool) (curRow, curCol, totalRows int) {
	cursor = min(max(cursor, 0), len(s))
	start, row := 0, 0
	found := false
	for {
		end, next, more := nextTextWrapRow(s, start, visible, wordWrap, false)
		if !found {
			if !more {
				curRow = row
				curCol = ui.TextWidth(s[start:min(cursor, end)])
				found = true
			} else if next > end {
				if cursor <= end {
					curRow = row
					curCol = ui.TextWidth(s[start:cursor])
					found = true
				}
			} else if cursor < end {
				curRow = row
				curCol = ui.TextWidth(s[start:cursor])
				found = true
			}
		}
		row++
		if !more {
			return curRow, curCol, row
		}
		start = next
	}
}

func chatInputRowStart(s string, targetRow, visible int, wordWrap bool) int {
	start, row := 0, 0
	for {
		_, next, more := nextTextWrapRow(s, start, visible, wordWrap, false)
		if row == targetRow || !more {
			return start
		}
		row++
		start = next
	}
}

func chatInputRowEnd(s string, targetRow, visible int, wordWrap bool) int {
	start, row := 0, 0
	for {
		end, next, more := nextTextWrapRow(s, start, visible, wordWrap, false)
		if row == targetRow || !more {
			if more && next == end && end > start {
				_, sz := utf8.DecodeLastRuneInString(s[start:end])
				return end - sz
			}
			return end
		}
		row++
		start = next
	}
}

func chatInputOffsetAt(s string, targetRow, targetCol, visible int, wordWrap bool) int {
	start, row := 0, 0
	for {
		end, next, more := nextTextWrapRow(s, start, visible, wordWrap, false)
		if row == targetRow || !more {
			col := 0
			for i := start; i < end; {
				r, sz := utf8.DecodeRuneInString(s[i:end])
				rw := ui.RuneWidth(r)
				if col+rw > targetCol {
					return i
				}
				col += rw
				i += sz
			}
			if more && next == end && end > start {
				_, sz := utf8.DecodeLastRuneInString(s[start:end])
				return end - sz
			}
			return end
		}
		row++
		start = next
	}
}

// renderChatTile draws the conversation, wrapped input and cursor inside the
// chat tile's content rect. It runs on the render path, so it must not allocate.
func (c *Core) renderChatTile(g *ui.Grid, x, y, w, h int, focused bool) ui.Cursor {
	wordWrap := c.cfg.WordWrap()
	inputRows := chatInputRowsMode(c.chat.input, w, wordWrap)
	transcript := max(h-inputRows, 0)
	cache := c.ensureChatCache(w)
	maxTop := max(len(cache.rows)-transcript, 0)
	if c.chat.follow {
		c.chat.top = maxTop
	}
	c.chat.top = min(max(c.chat.top, 0), maxTop)
	c.renderChatLines(g, cache, x, y, w, transcript)

	iy := y + transcript
	g.Fill(x, iy, w, min(inputRows, h), ' ', c.theme.ChatInput)
	promptStyle := c.theme.ChatUser
	if c.chat.vim.active {
		promptStyle = c.theme.ChatPlan
		promptStyle.Attr |= ui.Bold
	}
	promptStyle.Bg = c.theme.ChatInput.Bg
	g.Text(x+1, iy, x+w, "›", promptStyle)
	visible := max(w-4, 1)
	if c.chat.input == "" {
		hintStyle := c.theme.ChatInput
		hintStyle.Fg = ui.Palette(244)
		hint := "Type a message"
		switch {
		case c.chat.closed:
			hint = "Agent exited"
		case c.chat.busy:
			if c.chat.status == "compacting" {
				hint = "Compacting…  /usage or Ctrl-C"
			} else {
				hint = "Working…  /usage or Ctrl-C"
			}
		}
		g.Text(x+3, iy, x+w-1, hint, hintStyle)
	} else {
		hasSel := c.chat.vim.active && c.chat.vim.hasSel
		selStart, selEnd := c.chat.vim.selStart, c.chat.vim.selEnd
		start, row := 0, 0
		for {
			end, next, more := nextTextWrapRow(c.chat.input, start, visible, wordWrap, false)
			if !hasSel {
				g.Text(x+3, iy+row, x+w, c.chat.input[start:end], c.theme.ChatInput)
			} else {
				cx := x + 3
				for i := start; i < end; {
					r, sz := utf8.DecodeRuneInString(c.chat.input[i:end])
					st := c.theme.ChatInput
					if i >= selStart && i < selEnd {
						st.Bg = c.theme.Selection.Bg
					}
					rw := ui.RuneWidth(r)
					if cx+rw > x+w {
						break
					}
					g.Set(cx, iy+row, r, st)
					for k := 1; k < rw; k++ {
						g.Set(cx+k, iy+row, 0, st)
					}
					cx += rw
					i += sz
				}
			}
			if !more {
				break
			}
			row++
			start = next
		}
	}
	if !focused {
		return ui.Cursor{Shape: ui.CursorHidden}
	}
	curRow, curCol, _ := chatInputCursorPos(c.chat.input, c.chatClampCursor(), visible, wordWrap)
	shape := ui.CursorBar
	if c.chat.vim.active && c.chat.vim.km != nil && c.chat.vim.km.Mode() != vim.Insert {
		shape = ui.CursorBlock
	}
	cx := min(3+curCol, max(w-1, 0))
	return ui.Cursor{X: x + cx, Y: iy + curRow, Shape: shape}
}

func chatRowWidth(w, row int) int {
	return max(w-2-min(row, 1)*2, 1)
}

func (c *Core) chatLineStyles(line string) (ui.Style, ui.Style, int) {
	prefix, body := c.theme.Text, c.theme.Text
	prefixLen := 0
	switch {
	case strings.HasPrefix(line, "you: "):
		prefix, prefixLen = c.theme.ChatUser, len("you: ")
	case strings.HasPrefix(line, "agent: "):
		prefix, body, prefixLen = c.theme.ChatAgent, c.theme.ChatAgent, len("agent: ")
	case strings.HasPrefix(line, "thinking: "):
		prefix, body, prefixLen = c.theme.ChatThought, c.theme.ChatThought, len("thinking: ")
	case strings.HasPrefix(line, "tool: "):
		prefix, body, prefixLen = c.theme.ChatTool, c.theme.ChatTool, len("tool: ")
	case line == "plan:":
		prefix, body, prefixLen = c.theme.ChatPlan, c.theme.ChatPlan, len(line)
	case strings.HasPrefix(line, "  ["):
		prefix, body = c.theme.ChatPlan, c.theme.ChatPlan
	case strings.HasPrefix(line, "auto-approved: "):
		prefix, body = c.theme.ChatAgent, c.theme.ChatAgent
	case strings.HasPrefix(line, "usage: "):
		prefix, body, prefixLen = c.theme.ChatPlan, c.theme.Text, len("usage: ")
	case strings.HasPrefix(line, "question: "):
		prefix, body, prefixLen = c.theme.ChatPlan, c.theme.ChatPlan, len("question: ")
	case strings.HasPrefix(line, "answer: "):
		prefix, prefixLen = c.theme.ChatUser, len("answer: ")
	case line == "agent exited":
		prefix, body = c.theme.Error, c.theme.Error
	default:
		prefix, body = c.theme.ChatSystem, c.theme.ChatSystem
	}
	prefix.Attr |= ui.Bold
	return prefix, body, prefixLen
}

func (c *Core) ensureChatCache(w int) *chatLayoutCache {
	cache := &c.chat.cache
	tab := max(c.cfg.TabWidth, 1)
	wordWrap := c.cfg.WordWrap()
	breakIndent := c.cfg.SoftBreakIndent()
	if w <= 0 {
		cache.rows = cache.rows[:0]
		cache.cells = cache.cells[:0]
		cache.links = cache.links[:0]
		cache.valid = true
		cache.version = c.chat.version
		cache.width = w
		cache.tabWidth = tab
		cache.wordWrap = wordWrap
		cache.breakIndent = breakIndent
		return cache
	}
	if cache.valid &&
		cache.version == c.chat.version &&
		cache.width == w &&
		cache.tabWidth == tab &&
		cache.wordWrap == wordWrap &&
		cache.breakIndent == breakIndent {
		return cache
	}
	c.buildChatCache(cache, w, tab, wordWrap, breakIndent)
	cache.valid = true
	cache.version = c.chat.version
	cache.width = w
	cache.tabWidth = tab
	cache.wordWrap = wordWrap
	cache.breakIndent = breakIndent
	return cache
}

func splitChatSegments(line string, prefixLen int) []chatSegment {
	var segs []chatSegment
	pos := 0
	for {
		end := len(line)
		hasNL := false
		if nl := strings.IndexByte(line[pos:], '\n'); nl >= 0 {
			end = pos + nl
			hasNL = true
		}
		bodyStart := pos
		if pos == 0 {
			bodyStart = min(prefixLen, end)
		}
		segs = append(segs, chatSegment{
			rawStart:  pos,
			bodyStart: bodyStart,
			end:       end,
		})
		if !hasNL {
			break
		}
		pos = end + 1
	}
	return segs
}

func chatPrefixGlyphs(line string, from, to int, st ui.Style) []chatGlyph {
	out := make([]chatGlyph, 0, to-from)
	for i := from; i < to; {
		r, size := utf8.DecodeRuneInString(line[i:to])
		out = append(out, chatGlyph{
			r:    r,
			st:   st,
			off:  int32(i),
			end:  int32(i + size),
			link: -1,
		})
		i += size
	}
	return out
}

func chatLiteralGlyphs(s string, off int, st ui.Style) []chatGlyph {
	out := make([]chatGlyph, 0, len(s))
	for _, r := range s {
		out = append(out, chatGlyph{
			r:    r,
			st:   st,
			off:  int32(off),
			end:  int32(off),
			link: -1,
		})
	}
	return out
}

func chatCodeLanguage(info string) *syntax.Lang {
	fields := strings.Fields(info)
	if len(fields) == 0 {
		return nil
	}
	name := strings.ToLower(fields[0])
	switch name {
	case "golang":
		name = "go"
	case "py", "python":
		name = "py"
	case "js", "javascript", "node", "nodejs":
		name = "js"
	case "ts", "typescript":
		name = "ts"
	case "c++", "cpp", "cxx":
		name = "cpp"
	case "sh", "bash", "shell", "shellscript", "zsh":
		name = "sh"
	case "yml", "yaml":
		name = "yaml"
	case "rb", "ruby":
		name = "rb"
	case "pl", "perl":
		name = "pl"
	case "kt", "kotlin":
		name = "kt"
	case "protobuf":
		name = "proto"
	case "md", "markdown":
		name = "md"
	case "make", "makefile":
		return syntax.ForPath("Makefile")
	case "docker", "dockerfile":
		return syntax.ForPath("Dockerfile")
	case "ld", "linker", "linkerscript":
		name = "ld"
	}
	return syntax.ForPath("chat." + name)
}

func (c *Core) chatCodeGlyphs(line string, seg chatSegment, lang *syntax.Lang) []chatGlyph {
	text := line[seg.bodyStart:seg.end]
	spans := lang.Line([]byte(text))
	codeGlyphs := make([]chatGlyph, 0, len(text))
	sp := 0
	for i := 0; i < len(text); {
		for sp < len(spans) && spans[sp].End <= i {
			sp++
		}
		st := c.theme.ChatCode
		if sp < len(spans) && spans[sp].Start <= i {
			st = c.theme.Syntax[spans[sp].Kind]
			st.Bg = c.theme.ChatCode.Bg
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		codeGlyphs = append(codeGlyphs, chatGlyph{
			r:    r,
			st:   st,
			off:  int32(seg.bodyStart + i),
			end:  int32(seg.bodyStart + i + size),
			link: -1,
		})
		i += size
	}
	return codeGlyphs
}

func (c *Core) buildChatCache(cache *chatLayoutCache, w, tab int, wordWrap, breakIndent bool) {
	cache.rows = cache.rows[:0]
	cache.cells = cache.cells[:0]
	cache.links = cache.links[:0]

	for lineIndex, line := range c.chat.lines {
		prefix, body, prefixLen := c.chatLineStyles(line)
		segs := splitChatSegments(line, prefixLen)
		isMarkdownMsg := strings.HasPrefix(line, "agent: ")
		if !isMarkdownMsg {
			rowInLine := 0
			for si, seg := range segs {
				var lead []chatGlyph
				if si == 0 && seg.bodyStart > seg.rawStart {
					lead = chatPrefixGlyphs(line, seg.rawStart, seg.bodyStart, prefix)
				}
				var glyphs []chatGlyph
				if seg.bodyStart < seg.end {
					glyphs = c.appendChatInline(nil, line, seg.bodyStart, seg.end, body, nil, cache, -1, false, false)
				}
				firstX := 1 + min(rowInLine, 1)*2
				contX := 3
				rowInLine = emitChatWrappedBlock(cache, glyphs, lineIndex, seg.rawStart, seg.end, firstX, contX, w, tab, wordWrap, true, lead, nil, rowInLine)
			}
			continue
		}

		c.buildChatMarkdownMessage(cache, lineIndex, line, segs, prefix, body, w, tab, wordWrap, breakIndent)
	}
}

func (c *Core) buildChatMarkdownMessage(cache *chatLayoutCache, lineIndex int, line string, segs []chatSegment, prefix, body ui.Style, w, tab int, wordWrap, breakIndent bool) {
	// Pass 1: collect reference link definitions outside code fences.
	var refDefs map[string]string
	inCode := false
	for _, seg := range segs {
		trimmed := strings.TrimSpace(line[seg.bodyStart:seg.end])
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inCode = !inCode
			continue
		}
		if inCode {
			continue
		}
		if key, dest, ok := parseMarkdownRefDef(trimmed); ok {
			if refDefs == nil {
				refDefs = make(map[string]string)
			}
			if _, exists := refDefs[key]; !exists {
				refDefs[key] = dest
			}
		}
	}

	prefixGlyphs := chatPrefixGlyphs(line, segs[0].rawStart, segs[0].bodyStart, prefix)
	emitPrefixOnly := func(seg chatSegment) {
		emitChatWrappedBlock(cache, nil, lineIndex, seg.rawStart, seg.bodyStart, 1, 3, w, tab, wordWrap, true, prefixGlyphs, nil, 0)
	}

	dimStyle := ui.Style{Fg: c.theme.StatusDim.Fg}
	inCode = false
	var codeLang *syntax.Lang
	rowInLine := 0

	for si := 0; si < len(segs); {
		seg := segs[si]
		bodyText := line[seg.bodyStart:seg.end]
		trimmed := strings.TrimSpace(bodyText)

		// Code fence open/close.
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			if !inCode {
				inCode = true
				lang := strings.TrimSpace(strings.TrimLeft(trimmed, "`~"))
				codeLang = chatCodeLanguage(lang)
				if si == 0 {
					var langGlyphs []chatGlyph
					if lang != "" {
						langGlyphs = chatLiteralGlyphs(lang, seg.bodyStart, dimStyle)
					}
					rowInLine = emitChatWrappedBlock(cache, langGlyphs, lineIndex, seg.rawStart, seg.end, 1, 3, w, tab, wordWrap, true, prefixGlyphs, nil, rowInLine)
				} else if lang != "" {
					langGlyphs := chatLiteralGlyphs(lang, seg.bodyStart, dimStyle)
					rowInLine = emitChatWrappedBlock(cache, langGlyphs, lineIndex, seg.rawStart, seg.end, 3, 3, w, tab, wordWrap, true, nil, nil, rowInLine)
				}
			} else {
				inCode = false
				codeLang = nil
			}
			si++
			continue
		}

		// Inside fenced code block: preserve raw text, indentation and breakindent.
		if inCode {
			codeGlyphs := c.chatCodeGlyphs(line, seg, codeLang)
			firstX := 3
			if w <= 4 {
				firstX = 1
			}
			avail := max(w-firstX-1, 1)
			contIndent := 0
			if breakIndent {
				contIndent = lineBreakIndentString(bodyText, tab, avail)
			}
			rowInLine = emitChatWrappedBlock(cache, codeGlyphs, lineIndex, seg.rawStart, seg.end, firstX, firstX+contIndent, w, tab, wordWrap, false, nil, nil, rowInLine)
			si++
			continue
		}

		// Hidden reference link definitions.
		if _, _, ok := parseMarkdownRefDef(trimmed); ok {
			if si == 0 {
				emitPrefixOnly(seg)
				rowInLine++
			}
			si++
			continue
		}

		// GFM table.
		if tbl, ok := parseChatTable(line, segs, si); ok {
			if si == 0 {
				emitPrefixOnly(seg)
				rowInLine++
			}
			c.layoutChatTable(cache, tbl, line, segs, refDefs, lineIndex, body, w, tab, wordWrap)
			rowInLine++
			si = tbl.endSeg + 1
			continue
		}

		// Blank line.
		if trimmed == "" {
			if si == 0 {
				emitPrefixOnly(seg)
				rowInLine++
			} else {
				pos := len(cache.cells)
				cache.rows = append(cache.rows, chatRow{
					start:    pos,
					end:      pos,
					line:     int32(lineIndex),
					startOff: int32(seg.rawStart),
					endOff:   int32(seg.end),
				})
				rowInLine++
			}
			si++
			continue
		}

		// Horizontal rule.
		if markdownHorizontalRule(trimmed) {
			if si == 0 {
				emitPrefixOnly(seg)
				rowInLine++
			}
			startX := 3
			if w <= 5 {
				startX = 1
			}
			cellStart := len(cache.cells)
			for x := startX; x < w-1; x++ {
				cache.cells = append(cache.cells, chatCell{
					x:    int32(x),
					ch:   '─',
					st:   dimStyle,
					line: int32(lineIndex),
					off:  int32(seg.rawStart),
					link: -1,
				})
			}
			cache.rows = append(cache.rows, chatRow{
				start:    cellStart,
				end:      len(cache.cells),
				line:     int32(lineIndex),
				startOff: int32(seg.rawStart),
				endOff:   int32(seg.end),
			})
			rowInLine++
			si++
			continue
		}

		// Heading (# .. ######).
		if level := markdownHeadingLevel(trimmed); level > 0 {
			trimOffset := len(bodyText) - len(strings.TrimLeft(bodyText, " \t"))
			contentStart := seg.bodyStart + trimOffset + level
			for contentStart < seg.end && (line[contentStart] == ' ' || line[contentStart] == '\t') {
				contentStart++
			}
			hStyle := c.theme.ChatHeading
			hStyle.Attr |= ui.Bold
			glyphs := c.appendChatInline(nil, line, contentStart, seg.end, hStyle, refDefs, cache, -1, false, false)
			var lead []chatGlyph
			firstX := 3
			if si == 0 {
				lead = prefixGlyphs
				firstX = 1
			}
			rowInLine = emitChatWrappedBlock(cache, glyphs, lineIndex, seg.rawStart, seg.end, firstX, 3, w, tab, wordWrap, true, lead, nil, rowInLine)
			si++
			continue
		}

		// Blockquote (> ...).
		if strings.HasPrefix(trimmed, ">") {
			if si == 0 {
				emitPrefixOnly(seg)
				rowInLine++
			}
			gtIdx := strings.IndexByte(bodyText, '>')
			contentStart := seg.bodyStart + gtIdx + 1
			if contentStart < seg.end && line[contentStart] == ' ' {
				contentStart++
			}
			qStyle := ui.Style{Fg: c.theme.StatusDim.Fg}
			glyphs := c.appendChatInline(nil, line, contentStart, seg.end, qStyle, refDefs, cache, -1, false, false)
			bar := chatLiteralGlyphs("│ ", seg.bodyStart+gtIdx, dimStyle)
			startX := 3
			if w <= 6 {
				startX = 1
			}
			rowInLine = emitChatWrappedBlock(cache, glyphs, lineIndex, seg.rawStart, seg.end, startX, startX, w, tab, wordWrap, true, bar, bar, rowInLine)
			si++
			continue
		}

		// Lists: checklist, unordered bullet, or ordered (1. ...).
		if marker, markerStyle, indentSpaces, skipBytes, ok := c.parseChatListMarker(bodyText); ok {
			contentStart := seg.bodyStart + skipBytes
			glyphs := c.appendChatInline(nil, line, contentStart, seg.end, body, refDefs, cache, -1, false, false)
			baseIndent := 3
			if si == 0 {
				baseIndent = 1
			}
			cappedIndent := min(indentSpaces, max(w/4, 0))
			var lead []chatGlyph
			if si == 0 {
				lead = append(lead, prefixGlyphs...)
			}
			if cappedIndent > 0 {
				lead = append(lead, chatLiteralGlyphs(strings.Repeat(" ", cappedIndent), seg.bodyStart, body)...)
			}
			lead = append(lead, chatLiteralGlyphs(marker, seg.bodyStart+indentSpaces, markerStyle)...)
			markerW := ui.TextWidth(marker)
			contX := min(3+cappedIndent+markerW, max(w-4, 1))
			if si == 0 {
				contX = min(1+cappedIndent+markerW, max(w-4, 1))
			}
			rowInLine = emitChatWrappedBlock(cache, glyphs, lineIndex, seg.rawStart, seg.end, baseIndent, contX, w, tab, wordWrap, true, lead, nil, rowInLine)
			si++
			continue
		}

		// Plain paragraph line with full inline Markdown.
		glyphs := c.appendChatInline(nil, line, seg.bodyStart, seg.end, body, refDefs, cache, -1, false, false)
		var lead []chatGlyph
		firstX := 3
		if si == 0 {
			lead = prefixGlyphs
			firstX = 1
		}
		rowInLine = emitChatWrappedBlock(cache, glyphs, lineIndex, seg.rawStart, seg.end, firstX, 3, w, tab, wordWrap, true, lead, nil, rowInLine)
		si++
	}
}

func (c *Core) parseChatListMarker(bodyText string) (marker string, style ui.Style, indentSpaces, skipBytes int, ok bool) {
	indent := 0
	for indent < len(bodyText) && bodyText[indent] == ' ' {
		indent++
	}
	rest := bodyText[indent:]
	switch {
	case strings.HasPrefix(rest, "- [ ] ") || strings.HasPrefix(rest, "* [ ] "):
		return "☐ ", c.theme.ChatPlan, indent, indent + 6, true
	case strings.HasPrefix(rest, "- [x] ") || strings.HasPrefix(rest, "- [X] ") ||
		strings.HasPrefix(rest, "* [x] ") || strings.HasPrefix(rest, "* [X] "):
		return "☑ ", c.theme.ChatPlan, indent, indent + 6, true
	case strings.HasPrefix(rest, "- ") || strings.HasPrefix(rest, "* ") || strings.HasPrefix(rest, "+ "):
		return "• ", c.theme.ChatHeading, indent, indent + 2, true
	}
	// Ordered list: 1. item, 12) item
	digits := 0
	for digits < len(rest) && digits < 6 && rest[digits] >= '0' && rest[digits] <= '9' {
		digits++
	}
	if digits > 0 && digits+1 < len(rest) && (rest[digits] == '.' || rest[digits] == ')') && rest[digits+1] == ' ' {
		return rest[:digits+2], c.theme.ChatHeading, indent, indent + digits + 2, true
	}
	return "", ui.Style{}, 0, 0, false
}

func parseChatTable(line string, segs []chatSegment, startSeg int) (chatTable, bool) {
	if startSeg+1 >= len(segs) {
		return chatTable{}, false
	}
	headerRaw := line[segs[startSeg].bodyStart:segs[startSeg].end]
	headerTrim := strings.TrimSpace(headerRaw)
	if headerTrim == "" || markdownHeadingLevel(headerTrim) > 0 || strings.HasPrefix(headerTrim, ">") || markdownHorizontalRule(headerTrim) {
		return chatTable{}, false
	}
	delimRaw := line[segs[startSeg+1].bodyStart:segs[startSeg+1].end]
	aligns, ok := parseTableDelimiter(delimRaw)
	if !ok {
		return chatTable{}, false
	}
	headerCells, hasPipe := splitTableCells(headerRaw)
	if !hasPipe && len(aligns) == 1 {
		return chatTable{}, false
	}
	if len(headerCells) != len(aligns) {
		return chatTable{}, false
	}
	tbl := chatTable{
		header:    headerCells,
		headerSeg: startSeg,
		aligns:    aligns,
		endSeg:    startSeg + 1,
	}
	numCols := len(aligns)
	for si := startSeg + 2; si < len(segs); si++ {
		raw := line[segs[si].bodyStart:segs[si].end]
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" ||
			strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") ||
			markdownHeadingLevel(trimmed) > 0 ||
			strings.HasPrefix(trimmed, ">") ||
			markdownHorizontalRule(trimmed) {
			break
		}
		if _, _, isRef := parseMarkdownRefDef(trimmed); isRef {
			break
		}
		cells, rowHasPipe := splitTableCells(raw)
		if !rowHasPipe {
			break
		}
		for len(cells) < numCols {
			cells = append(cells, "")
		}
		if len(cells) > numCols {
			cells = cells[:numCols]
		}
		tbl.body = append(tbl.body, cells)
		tbl.bodySegs = append(tbl.bodySegs, si)
		tbl.endSeg = si
	}
	return tbl, true
}

func (c *Core) layoutChatTable(cache *chatLayoutCache, tbl chatTable, line string, segs []chatSegment, refDefs map[string]string, lineIndex int, bodyStyle ui.Style, w, tab int, wordWrap bool) {
	numCols := len(tbl.aligns)
	if numCols == 0 || w <= 0 {
		return
	}
	headerBase := c.theme.ChatHeading
	headerBase.Attr |= ui.Bold
	borderStyle := ui.Style{Fg: c.theme.StatusDim.Fg}

	parseCell := func(cellText string, segIdx int, base ui.Style) []chatGlyph {
		seg := segs[segIdx]
		raw := line[seg.bodyStart:seg.end]
		// Map offsets into the source line when cellText appears verbatim; fallback to seg.bodyStart.
		baseOff := seg.bodyStart
		if cellText != "" {
			if idx := strings.Index(raw, cellText); idx >= 0 {
				return c.appendChatInline(nil, line, seg.bodyStart+idx, seg.bodyStart+idx+len(cellText), base, refDefs, cache, -1, false, false)
			}
		}
		glyphs := c.appendChatInline(nil, cellText, 0, len(cellText), base, refDefs, cache, -1, false, false)
		for i := range glyphs {
			glyphs[i].off = int32(baseOff)
			glyphs[i].end = int32(seg.end)
		}
		return glyphs
	}

	headerGlyphs := make([][]chatGlyph, numCols)
	natW := make([]int, numCols)
	for j := 0; j < numCols; j++ {
		headerGlyphs[j] = parseCell(tbl.header[j], tbl.headerSeg, headerBase)
		natW[j] = max(chatGlyphsDisplayWidth(headerGlyphs[j], tab), 1)
	}

	bodyGlyphs := make([][][]chatGlyph, len(tbl.body))
	for ri, row := range tbl.body {
		bodyGlyphs[ri] = make([][]chatGlyph, numCols)
		for j := 0; j < numCols; j++ {
			bodyGlyphs[ri][j] = parseCell(row[j], tbl.bodySegs[ri], bodyStyle)
			if cw := chatGlyphsDisplayWidth(bodyGlyphs[ri][j], tab); cw > natW[j] {
				natW[j] = cw
			}
		}
	}

	startX := 3
	maxW := w - 4
	if maxW < 4*numCols+1 {
		startX = 1
		maxW = w - 2
	}
	if w <= 2 {
		startX = 0
		maxW = w
	}
	pad := 1
	if maxW < 4*numCols+1 {
		pad = 0
	}
	overhead := (2*pad+1)*numCols + 1
	avail := max(maxW-overhead, numCols)

	colW := make([]int, numCols)
	total := 0
	for j := 0; j < numCols; j++ {
		colW[j] = natW[j]
		total += colW[j]
	}
	for total > avail {
		maxIdx := -1
		for j := 0; j < numCols; j++ {
			if colW[j] > 1 && (maxIdx < 0 || colW[j] > colW[maxIdx]) {
				maxIdx = j
			}
		}
		if maxIdx < 0 {
			break
		}
		colW[maxIdx]--
		total--
	}

	headerWrapped := make([][]mdWrappedLine, numCols)
	headerHeight := 1
	for j := 0; j < numCols; j++ {
		headerWrapped[j] = wrapChatCellGlyphs(headerGlyphs[j], colW[j], tab, wordWrap)
		if len(headerWrapped[j]) > headerHeight {
			headerHeight = len(headerWrapped[j])
		}
	}

	bodyWrapped := make([][][]mdWrappedLine, len(bodyGlyphs))
	bodyHeights := make([]int, len(bodyGlyphs))
	hasWrappedBody := false
	for ri, row := range bodyGlyphs {
		bodyWrapped[ri] = make([][]mdWrappedLine, numCols)
		h := 1
		for j := 0; j < numCols; j++ {
			bodyWrapped[ri][j] = wrapChatCellGlyphs(row[j], colW[j], tab, wordWrap)
			if len(bodyWrapped[ri][j]) > h {
				h = len(bodyWrapped[ri][j])
			}
		}
		bodyHeights[ri] = h
		if h > 1 {
			hasWrappedBody = true
		}
	}

	emitCell := func(x, limit int, ch rune, st ui.Style, off int32, link int32) {
		if x < 0 || x >= limit {
			return
		}
		cache.cells = append(cache.cells, chatCell{
			x:    int32(x),
			ch:   ch,
			st:   st,
			line: int32(lineIndex),
			off:  off,
			link: link,
		})
	}

	emitRule := func(left, mid, right rune, segIdx int) {
		seg := segs[segIdx]
		cellStart := len(cache.cells)
		x := startX
		emitCell(x, w, left, borderStyle, int32(seg.rawStart), -1)
		x++
		for j := 0; j < numCols; j++ {
			span := colW[j] + 2*pad
			for k := 0; k < span; k++ {
				emitCell(x, w, '─', borderStyle, int32(seg.rawStart), -1)
				x++
			}
			sep := mid
			if j == numCols-1 {
				sep = right
			}
			emitCell(x, w, sep, borderStyle, int32(seg.rawStart), -1)
			x++
		}
		cache.rows = append(cache.rows, chatRow{
			start:    cellStart,
			end:      len(cache.cells),
			line:     int32(lineIndex),
			startOff: int32(seg.rawStart),
			endOff:   int32(seg.end),
		})
	}

	emitDataRow := func(rowGlyphs [][]chatGlyph, wrapped [][]mdWrappedLine, height, segIdx int) {
		seg := segs[segIdx]
		for sr := 0; sr < height; sr++ {
			cellStart := len(cache.cells)
			x := startX
			emitCell(x, w, '│', borderStyle, int32(seg.rawStart), -1)
			x++
			for j := 0; j < numCols; j++ {
				cellLeft := x + pad
				cellLimit := min(cellLeft+colW[j], w)
				if sr < len(wrapped[j]) {
					wl := wrapped[j][sr]
					leftPad := 0
					if rem := colW[j] - wl.width; rem > 0 {
						switch tbl.aligns[j] {
						case mdAlignRight:
							leftPad = rem
						case mdAlignCenter:
							leftPad = rem / 2
						}
					}
					cx := cellLeft + leftPad
					vcol := 0
					for _, gl := range rowGlyphs[j][wl.start:wl.end] {
						show, gw := ui.Glyph(gl.r, vcol, tab)
						if cx >= cellLimit {
							break
						}
						if cx+gw > cellLimit {
							for k := cx; k < cellLimit; k++ {
								emitCell(k, cellLimit, ' ', gl.st, gl.off, gl.link)
							}
							break
						}
						emitCell(cx, cellLimit, show[0], gl.st, gl.off, gl.link)
						for k := 1; k < gw; k++ {
							ch := rune(0)
							if show[1] != 0 && k == 1 {
								ch = show[1]
							} else if show[0] == ' ' {
								ch = ' '
							}
							emitCell(cx+k, cellLimit, ch, gl.st, gl.off, gl.link)
						}
						cx += gw
						vcol += gw
					}
				}
				x += colW[j] + 2*pad
				emitCell(x, w, '│', borderStyle, int32(seg.end), -1)
				x++
			}
			cache.rows = append(cache.rows, chatRow{
				start:    cellStart,
				end:      len(cache.cells),
				line:     int32(lineIndex),
				startOff: int32(seg.rawStart),
				endOff:   int32(seg.end),
			})
		}
	}

	emitRule('┌', '┬', '┐', tbl.headerSeg)
	emitDataRow(headerGlyphs, headerWrapped, headerHeight, tbl.headerSeg)
	if len(bodyGlyphs) > 0 {
		emitRule('├', '┼', '┤', tbl.headerSeg+1)
		for ri := range bodyGlyphs {
			if ri > 0 && hasWrappedBody {
				emitRule('├', '┼', '┤', tbl.bodySegs[ri])
			}
			emitDataRow(bodyGlyphs[ri], bodyWrapped[ri], bodyHeights[ri], tbl.bodySegs[ri])
		}
	}
	emitRule('└', '┴', '┘', tbl.endSeg)
}

func chatGlyphsDisplayWidth(glyphs []chatGlyph, tab int) int {
	col := 0
	for _, gl := range glyphs {
		_, w := ui.Glyph(gl.r, col, tab)
		col += w
	}
	return col
}

func wrapChatCellGlyphs(glyphs []chatGlyph, colW, tab int, wordWrap bool) []mdWrappedLine {
	if colW < 1 {
		colW = 1
	}
	if len(glyphs) == 0 {
		return []mdWrappedLine{{start: 0, end: 0, width: 0}}
	}
	var out []mdWrappedLine
	lineStart := 0
	vcol := 0
	rowHasContent := false
	atTokenStart := true
	var prevRune rune
	hasPrev := false

	trimLineEnd := func(start, end int) (int, int) {
		for end > start && glyphs[end-1].r == ' ' {
			end--
		}
		return end, chatGlyphsDisplayWidth(glyphs[start:end], tab)
	}

	for i := 0; i < len(glyphs); i++ {
		r := glyphs[i].r
		if wordWrap && r == ' ' && vcol >= colW {
			end, lw := trimLineEnd(lineStart, i)
			out = append(out, mdWrappedLine{start: lineStart, end: end, width: lw})
			lineStart = i + 1
			vcol = 0
			rowHasContent = false
			atTokenStart = true
			prevRune = r
			hasPrev = true
			continue
		}
		if wordWrap && atTokenStart && rowHasContent && vcol > 0 && !isWrapSpace(r) {
			if chatGlyphTokenExceedsTab(glyphs, i, colW-vcol, tab, prevRune, hasPrev) {
				end, lw := trimLineEnd(lineStart, i)
				out = append(out, mdWrappedLine{start: lineStart, end: end, width: lw})
				lineStart = i
				vcol = 0
				rowHasContent = false
			}
		}
		_, gw, wrapped := glyphWrapAt(r, vcol, 0, 0, tab, colW)
		if wrapped {
			end, lw := trimLineEnd(lineStart, i)
			out = append(out, mdWrappedLine{start: lineStart, end: end, width: lw})
			if wordWrap && r == ' ' {
				lineStart = i + 1
				vcol = 0
				rowHasContent = false
				atTokenStart = true
				prevRune = r
				hasPrev = true
				continue
			}
			lineStart = i
			vcol = 0
			rowHasContent = false
			_, gw = ui.Glyph(r, 0, tab)
		}
		vcol += gw
		if !isWrapSpace(r) {
			rowHasContent = true
		}
		var nextRune rune
		hasNext := false
		if i+1 < len(glyphs) {
			nextRune = glyphs[i+1].r
			hasNext = true
		}
		atTokenStart = shouldStartNewTokenAfter(prevRune, r, nextRune, hasPrev, hasNext)
		prevRune = r
		hasPrev = true
	}
	if lineStart < len(glyphs) || len(out) == 0 {
		end, lw := trimLineEnd(lineStart, len(glyphs))
		out = append(out, mdWrappedLine{start: lineStart, end: end, width: lw})
	}
	return out
}

func (c *Core) chatInlineStyle(base ui.Style, bold, italic, code bool, linkIdx int32) ui.Style {
	st := base
	if code {
		st = c.theme.ChatCode
	}
	if linkIdx >= 0 {
		st.Fg = c.theme.DiagnosticInfo.Fg
		st.Attr |= ui.Underline
	}
	if bold {
		st.Attr |= ui.Bold
	}
	if italic {
		st.Attr |= ui.Italic
	}
	return st
}

func (c *Core) appendChatInline(out []chatGlyph, line string, from, to int, base ui.Style, refDefs map[string]string, cache *chatLayoutCache, linkIdx int32, bold, italic bool) []chatGlyph {
	sub := line[from:to]
	for i := 0; i < len(sub); {
		// Backslash escapes for ASCII punctuation.
		if sub[i] == '\\' && i+1 < len(sub) && isMarkdownEscapable(sub[i+1]) {
			out = append(out, chatGlyph{
				r:    rune(sub[i+1]),
				st:   c.chatInlineStyle(base, bold, italic, false, linkIdx),
				off:  int32(from + i + 1),
				end:  int32(from + i + 2),
				link: linkIdx,
			})
			i += 2
			continue
		}

		// Inline code span (`...` or ``...``).
		if sub[i] == '`' {
			ticks := 0
			for i+ticks < len(sub) && sub[i+ticks] == '`' {
				ticks++
			}
			if closePos := findClosingBackticks(sub, i+ticks, ticks); closePos >= 0 {
				innerStart := i + ticks
				innerEnd := closePos
				if innerEnd-innerStart >= 2 && sub[innerStart] == ' ' && sub[innerEnd-1] == ' ' && strings.TrimSpace(sub[innerStart:innerEnd]) != "" {
					innerStart++
					innerEnd--
				}
				st := c.chatInlineStyle(base, bold, italic, true, linkIdx)
				for j := innerStart; j < innerEnd; {
					r, size := utf8.DecodeRuneInString(sub[j:innerEnd])
					out = append(out, chatGlyph{
						r:    r,
						st:   st,
						off:  int32(from + j),
						end:  int32(from + j + size),
						link: linkIdx,
					})
					j += size
				}
				i = closePos + ticks
				continue
			}
			st := c.chatInlineStyle(base, bold, italic, false, linkIdx)
			for k := 0; k < ticks; k++ {
				out = append(out, chatGlyph{
					r:    '`',
					st:   st,
					off:  int32(from + i + k),
					end:  int32(from + i + k + 1),
					link: linkIdx,
				})
			}
			i += ticks
			continue
		}

		// Image ![alt](src) or ![alt][ref].
		if sub[i] == '!' && i+1 < len(sub) && sub[i+1] == '[' {
			if label, dest, nextPos, ok := parseMarkdownBracketLink(sub, i+1, refDefs); ok {
				imgBase := base
				if linkIdx < 0 {
					imgBase = ui.Style{Fg: c.theme.StatusDim.Fg, Attr: ui.Italic}
				}
				labelStart := from + i + 2
				labelEnd := labelStart + len(label)
				if labelEnd > labelStart {
					out = c.appendChatInline(out, line, labelStart, labelEnd, imgBase, refDefs, cache, linkIdx, bold, italic)
				} else {
					st := c.chatInlineStyle(imgBase, bold, italic, false, linkIdx)
					for _, r := range dest {
						out = append(out, chatGlyph{
							r:    r,
							st:   st,
							off:  int32(from + i),
							end:  int32(from + nextPos),
							link: linkIdx,
						})
					}
				}
				i = nextPos
				continue
			}
		}

		// Markdown links [label](dest), [label][ref], [label][], [ref].
		if linkIdx < 0 && sub[i] == '[' {
			if label, dest, nextPos, ok := parseMarkdownBracketLink(sub, i, refDefs); ok {
				newIdx := int32(len(cache.links))
				cache.links = append(cache.links, dest)
				labelStart := from + i + 1
				labelEnd := labelStart + len(label)
				if labelEnd > labelStart {
					out = c.appendChatInline(out, line, labelStart, labelEnd, base, refDefs, cache, newIdx, bold, italic)
				} else {
					st := c.chatInlineStyle(base, bold, italic, false, newIdx)
					for _, r := range dest {
						out = append(out, chatGlyph{
							r:    r,
							st:   st,
							off:  int32(from + i),
							end:  int32(from + nextPos),
							link: newIdx,
						})
					}
				}
				i = nextPos
				continue
			}
		}

		// Autolink <https://...>, <http://...>, <mailto:...>, <file://...>.
		if linkIdx < 0 && sub[i] == '<' {
			if dest, display, nextPos, ok := parseMarkdownAutolink(sub, i); ok {
				newIdx := int32(len(cache.links))
				cache.links = append(cache.links, dest)
				st := c.chatInlineStyle(base, bold, italic, false, newIdx)
				dispStart := i + 1
				if strings.HasPrefix(strings.ToLower(sub[dispStart:]), "mailto:") {
					dispStart += len("mailto:")
				}
				for j := 0; j < len(display); {
					r, size := utf8.DecodeRuneInString(display[j:])
					out = append(out, chatGlyph{
						r:    r,
						st:   st,
						off:  int32(from + dispStart + j),
						end:  int32(from + dispStart + j + size),
						link: newIdx,
					})
					j += size
				}
				i = nextPos
				continue
			}
		}

		// Bare URL (https://..., http://..., file://...).
		if linkIdx < 0 && hasBareURLPrefix(sub[i:]) && !prevIsIdent(sub, i) {
			if dest, nextPos, ok := parseMarkdownBareURL(sub, i); ok {
				newIdx := int32(len(cache.links))
				cache.links = append(cache.links, dest)
				st := c.chatInlineStyle(base, bold, italic, false, newIdx)
				for j := i; j < nextPos; {
					r, size := utf8.DecodeRuneInString(sub[j:nextPos])
					out = append(out, chatGlyph{
						r:    r,
						st:   st,
						off:  int32(from + j),
						end:  int32(from + j + size),
						link: newIdx,
					})
					j += size
				}
				i = nextPos
				continue
			}
		}

		// Bold (** or __).
		if strings.HasPrefix(sub[i:], "**") {
			if bold || hasClosingMarkdownDelim(sub, i+2, "**", false) {
				bold = !bold
				i += 2
				continue
			}
		}
		if strings.HasPrefix(sub[i:], "__") {
			if bold && !nextIsIdent(sub, i+2) {
				bold = false
				i += 2
				continue
			}
			if !bold && !prevIsIdent(sub, i) && hasClosingMarkdownDelim(sub, i+2, "__", true) {
				bold = true
				i += 2
				continue
			}
		}

		// Italic (* or _).
		if sub[i] == '*' && !strings.HasPrefix(sub[i:], "**") {
			if italic || hasClosingMarkdownDelim(sub, i+1, "*", false) {
				italic = !italic
				i++
				continue
			}
		}
		if sub[i] == '_' && !strings.HasPrefix(sub[i:], "__") {
			if italic && !nextIsIdent(sub, i+1) {
				italic = false
				i++
				continue
			}
			if !italic && !prevIsIdent(sub, i) && hasClosingMarkdownDelim(sub, i+1, "_", true) {
				italic = true
				i++
				continue
			}
		}

		r, size := utf8.DecodeRuneInString(sub[i:])
		out = append(out, chatGlyph{
			r:    r,
			st:   c.chatInlineStyle(base, bold, italic, false, linkIdx),
			off:  int32(from + i),
			end:  int32(from + i + size),
			link: linkIdx,
		})
		i += size
	}
	return out
}

func chatGlyphTokenExceedsTab(glyphs []chatGlyph, i, rem, tab int, prev rune, hasPrev bool) bool {
	width := 0
	for j := i; j < len(glyphs); j++ {
		r := glyphs[j].r
		if isWrapSpace(r) {
			return false
		}
		_, rw := ui.Glyph(r, 0, tab)
		width += rw
		if width > rem {
			return true
		}
		if j+1 >= len(glyphs) {
			return false
		}
		next := glyphs[j+1].r
		if shouldStartNewTokenAfter(prev, r, next, hasPrev, true) {
			return false
		}
		prev = r
		hasPrev = true
	}
	return false
}

func emitChatWrappedBlock(
	cache *chatLayoutCache,
	glyphs []chatGlyph,
	lineIndex, segStart, segEnd int,
	firstX, contX, w, tab int,
	wordWrap, trimSpaceOnWrap bool,
	leadPrefix, repeatPrefix []chatGlyph,
	rowInLine int,
) int {
	limit := max(w-1, 1)
	if w <= 1 {
		limit = w
	}

	emitPref := func(pref []chatGlyph, x int) int {
		for _, gl := range pref {
			show, gw := ui.Glyph(gl.r, 0, tab)
			if gw <= 0 || x+gw > w {
				continue
			}
			cache.cells = append(cache.cells, chatCell{
				x:    int32(x),
				ch:   show[0],
				st:   gl.st,
				line: int32(lineIndex),
				off:  gl.off,
				link: gl.link,
			})
			for k := 1; k < gw; k++ {
				ch := rune(0)
				if show[1] != 0 && k == 1 {
					ch = show[1]
				} else if show[0] == ' ' {
					ch = ' '
				}
				cache.cells = append(cache.cells, chatCell{
					x:    int32(x + k),
					ch:   ch,
					st:   gl.st,
					line: int32(lineIndex),
					off:  gl.off,
					link: gl.link,
				})
			}
			x += gw
		}
		return x
	}

	if len(glyphs) == 0 {
		cellStart := len(cache.cells)
		emitPref(leadPrefix, firstX)
		cache.rows = append(cache.rows, chatRow{
			start:    cellStart,
			end:      len(cache.cells),
			line:     int32(lineIndex),
			startOff: int32(segStart),
			endOff:   int32(segEnd),
		})
		return rowInLine + 1
	}

	i := 0
	subRow := 0
	for i < len(glyphs) {
		cellStart := len(cache.cells)
		rowStartOff := glyphs[i].off
		if subRow == 0 && len(leadPrefix) > 0 {
			rowStartOff = leadPrefix[0].off
		}
		rowEndOff := glyphs[i].off

		baseX := firstX
		if subRow > 0 {
			baseX = contX
		}
		cx := baseX
		if subRow == 0 && len(leadPrefix) > 0 {
			cx = emitPref(leadPrefix, baseX)
		} else if subRow > 0 && len(repeatPrefix) > 0 {
			cx = emitPref(repeatPrefix, baseX)
		}
		textStartX := cx
		tw := max(limit-textStartX, 1)
		col := 0
		rowHasContent := subRow == 0 && len(leadPrefix) > 0 && leadPrefixHasWord(leadPrefix)
		atTokenStart := true
		var prevRune rune
		hasPrev := false
		if subRow == 0 && len(leadPrefix) > 0 {
			prevRune = leadPrefix[len(leadPrefix)-1].r
			hasPrev = true
		}
		nextIdx := len(glyphs)

		for j := i; j < len(glyphs); j++ {
			gl := glyphs[j]
			r := gl.r
			if wordWrap && atTokenStart && rowHasContent && col > 0 && !isWrapSpace(r) {
				if chatGlyphTokenExceedsTab(glyphs, j, tw-col, tab, prevRune, hasPrev) {
					nextIdx = j
					break
				}
			}
			show, rw := ui.Glyph(r, col, tab)
			if r == '\t' && col+rw > tw {
				rw = max(tw-col, 1)
			}
			if col > 0 && col+rw > tw {
				if trimSpaceOnWrap && wordWrap && r == ' ' {
					k := j + 1
					for k < len(glyphs) && glyphs[k].r == ' ' {
						k++
					}
					nextIdx = k
					break
				}
				nextIdx = j
				break
			}
			px := textStartX + col
			if rw > 0 && px+rw <= w {
				cache.cells = append(cache.cells, chatCell{
					x:    int32(px),
					ch:   show[0],
					st:   gl.st,
					line: int32(lineIndex),
					off:  gl.off,
					link: gl.link,
				})
				for pad := 1; pad < rw; pad++ {
					ch := rune(0)
					if show[1] != 0 && pad == 1 {
						ch = show[1]
					} else if show[0] == ' ' {
						ch = ' '
					}
					cache.cells = append(cache.cells, chatCell{
						x:    int32(px + pad),
						ch:   ch,
						st:   gl.st,
						line: int32(lineIndex),
						off:  gl.off,
						link: gl.link,
					})
				}
			}
			col += rw
			rowEndOff = gl.end
			if !isWrapSpace(r) {
				rowHasContent = true
			}
			var nextRune rune
			hasNext := false
			if j+1 < len(glyphs) {
				nextRune = glyphs[j+1].r
				hasNext = true
			}
			atTokenStart = shouldStartNewTokenAfter(prevRune, r, nextRune, hasPrev, hasNext)
			prevRune = r
			hasPrev = true
		}

		if nextIdx >= len(glyphs) {
			rowEndOff = int32(segEnd)
		}
		cache.rows = append(cache.rows, chatRow{
			start:    cellStart,
			end:      len(cache.cells),
			line:     int32(lineIndex),
			startOff: rowStartOff,
			endOff:   rowEndOff,
		})
		rowInLine++
		subRow++
		if nextIdx == i {
			i++
		} else {
			i = nextIdx
		}
	}
	return rowInLine
}

func leadPrefixHasWord(pref []chatGlyph) bool {
	for _, gl := range pref {
		if unicode.IsLetter(gl.r) || unicode.IsDigit(gl.r) {
			return true
		}
	}
	return false
}

func (c *Core) chatCellSelected(line, off int) bool {
	if !c.chat.selection.active {
		return false
	}
	start, end := c.chat.selection.start, c.chat.selection.end
	if chatPositionLess(end, start) {
		start, end = end, start
	}
	pos := chatPosition{line: line, off: off}
	return !chatPositionLess(pos, start) && chatPositionLess(pos, end)
}

func (c *Core) renderChatLines(g *ui.Grid, cache *chatLayoutCache, x, y, w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	for sy := 0; sy < h; sy++ {
		rowIdx := c.chat.top + sy
		if rowIdx >= len(cache.rows) {
			break
		}
		row := cache.rows[rowIdx]
		for _, cell := range cache.cells[row.start:row.end] {
			st := cell.st
			if c.chatCellSelected(int(cell.line), int(cell.off)) {
				st.Bg = c.theme.Selection.Bg
			}
			g.Set(x+int(cell.x), y+sy, cell.ch, st)
		}
	}
}

func (c *Core) chatResolvedTop(cache *chatLayoutCache, transcript int) int {
	maxTop := max(len(cache.rows)-transcript, 0)
	if c.chat.follow {
		return maxTop
	}
	return min(max(c.chat.top, 0), maxTop)
}

func (c *Core) chatPositionAt(px, py, x, y, w, h int) (chatPosition, bool) {
	wordWrap := c.cfg.WordWrap()
	contentH := max(h-1, 0)
	transcript := max(contentH-chatInputRowsMode(c.chat.input, w, wordWrap), 0)
	if w <= 0 || py < y || py >= y+transcript {
		return chatPosition{}, false
	}
	cache := c.ensureChatCache(w)
	rowIdx := c.chatResolvedTop(cache, transcript) + (py - y)
	if rowIdx < 0 || rowIdx >= len(cache.rows) {
		return chatPosition{}, false
	}
	row := cache.rows[rowIdx]
	cells := cache.cells[row.start:row.end]
	localX := px - x
	if len(cells) == 0 || localX <= int(cells[0].x) {
		return chatPosition{line: int(row.line), off: int(row.startOff)}, true
	}
	for _, cell := range cells {
		if int(cell.x) == localX {
			return chatPosition{line: int(cell.line), off: int(cell.off)}, true
		}
	}
	return chatPosition{line: int(row.line), off: int(row.endOff)}, true
}

func (c *Core) chatLinkAt(px, py, x, y, w, h int) (string, bool) {
	wordWrap := c.cfg.WordWrap()
	contentH := max(h-1, 0)
	transcript := max(contentH-chatInputRowsMode(c.chat.input, w, wordWrap), 0)
	if w <= 0 || py < y || py >= y+transcript {
		return "", false
	}
	cache := c.ensureChatCache(w)
	rowIdx := c.chatResolvedTop(cache, transcript) + (py - y)
	if rowIdx < 0 || rowIdx >= len(cache.rows) {
		return "", false
	}
	row := cache.rows[rowIdx]
	localX := px - x
	for _, cell := range cache.cells[row.start:row.end] {
		if int(cell.x) == localX && cell.link >= 0 && int(cell.link) < len(cache.links) {
			return cache.links[cell.link], true
		}
	}
	return "", false
}

func (c *Core) activateChatLink(rawTarget string) {
	target := strings.TrimSpace(rawTarget)
	if target == "" {
		return
	}
	if isExternalURL(target) {
		c.openURL(target)
		c.info("opening " + target)
		return
	}
	if strings.HasPrefix(target, "#") {
		return
	}
	if c.openMarkdownRepoLink(target, false) {
		c.FocusEditor()
	}
}

// chatTileMouse handles clicks, links, selection and the wheel inside the chat tile.
func (c *Core) chatTileMouse(panel *terminalState, x, y, w, h int, m Mouse) {
	switch m.Action {
	case Press:
		c.FocusTerminal(panel.id)
		c.chat.selection = chatSelection{}
		c.chat.pressLinkTarget = ""
		c.chat.pressDragged = false
		wordWrap := c.cfg.WordWrap()
		contentH := max(h-1, 0)
		inputRows := chatInputRowsMode(c.chat.input, w, wordWrap)
		transcript := max(contentH-inputRows, 0)
		if m.Y >= y+transcript && m.Y < y+contentH {
			targetRow := m.Y - (y + transcript)
			targetCol := max(m.X-(x+3), 0)
			visible := max(w-4, 1)
			pos := chatInputOffsetAt(c.chat.input, targetRow, targetCol, visible, wordWrap)
			c.chat.cursor = pos
			c.chat.goalCol = -1
			if c.chat.vim.active && c.chat.vim.ed != nil {
				if c.chat.vim.km.Mode() != vim.Insert {
					pos = edit.ClampNormal(c.chat.vim.ed.Text(), pos)
				}
				c.chat.vim.ed.SetSels([]edit.Range{edit.Cursor(pos)})
				c.syncChatFromVim()
			}
			return
		}
		if target, ok := c.chatLinkAt(m.X, m.Y, x, y, w, h); ok {
			c.chat.pressLinkTarget = target
		}
		if pos, ok := c.chatPositionAt(m.X, m.Y, x, y, w, h); ok {
			c.chat.selection.start = pos
			c.chat.selection.end = pos
			c.chat.selection.dragging = true
		}
	case Drag:
		c.chat.pressDragged = true
		if !c.chat.selection.dragging {
			return
		}
		if pos, ok := c.chatPositionAt(m.X, m.Y, x, y, w, h); ok {
			c.chat.selection.end = pos
			c.chat.selection.active = c.chat.selection.start != pos
		}
	case Release:
		target := c.chat.pressLinkTarget
		dragged := c.chat.pressDragged
		c.chat.pressLinkTarget = ""
		c.chat.pressDragged = false
		if c.chat.selection.dragging {
			if pos, ok := c.chatPositionAt(m.X, m.Y, x, y, w, h); ok {
				c.chat.selection.end = pos
				c.chat.selection.active = c.chat.selection.start != pos
			}
			c.chat.selection.dragging = false
		}
		if !dragged && !c.chat.selection.active && target != "" {
			if cur, ok := c.chatLinkAt(m.X, m.Y, x, y, w, h); ok && cur == target {
				c.activateChatLink(target)
			}
		}
	case Context:
		c.FocusTerminal(panel.id)
		if c.chat.selection.active {
			c.copyChatSelection()
		}
	case WheelUp:
		c.chat.top = max(c.chat.top-wheelStep, 0)
		c.chat.follow = false
	case WheelDown:
		c.chat.top += wheelStep
		c.chat.follow = true
	}
}
