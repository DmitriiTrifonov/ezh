package core

import (
	"strings"
	"unicode/utf8"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// ChatKind is what the chat window asks the server to do.
type ChatKind uint8

const (
	ChatPrompt ChatKind = iota + 1 // send ChatRequest.Text as a user message
	ChatCancel                     // cancel the running prompt turn
	ChatClose                      // stop the agent and close the conversation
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

type chatState struct {
	id        string
	title     string
	lines     []string
	top       int
	follow    bool
	input     string
	busy      bool
	closed    bool
	status    string
	active    bool
	selection chatSelection
	clipboard string
}

// ShowChat opens (or refreshes) the conversation of one ACP agent as a tile.
// lines is the transcript so far; the server owns it so closing and reopening
// the window loses nothing.
func (c *Core) ShowChat(id, title string, lines []string, busy bool, status string) {
	if id == "" {
		return
	}
	if c.chat.id != "" && c.chat.id != id {
		c.CloseTerminal(c.chat.id)
	}
	c.chat.id = id
	c.chat.title = title
	c.chat.lines = append(c.chat.lines[:0], lines...)
	c.chat.busy = busy
	c.chat.closed = false
	c.chat.status = status
	c.chat.active = true
	c.chat.selection = chatSelection{}
	c.chat.follow = true
	c.chat.top = max(len(c.chat.lines)-1, 0)
	c.showPanel(terminalState{id: id, title: title, kind: panelChat, status: c.chatStatusLine()})
}

// ChatLine appends one complete transcript line when the matching chat is
// open. Updates for a closed chat are dropped; the server keeps the history.
func (c *Core) ChatLine(id, text string) {
	if !c.chat.active || c.chat.id != id || text == "" {
		return
	}
	c.chat.lines = append(c.chat.lines, text)
	if c.chat.follow {
		c.chat.top = max(len(c.chat.lines)-1, 0)
	}
}

// ChatAppend appends streamed text to the last transcript line, creating one
// when the message starts.
func (c *Core) ChatAppend(id, text string) {
	if !c.chat.active || c.chat.id != id || text == "" {
		return
	}
	if len(c.chat.lines) == 0 {
		c.chat.lines = append(c.chat.lines, text)
		return
	}
	c.chat.lines[len(c.chat.lines)-1] += text
}

// ClearChat removes the visible transcript while keeping the conversation open.
func (c *Core) ClearChat(id string) {
	if !c.chat.active || c.chat.id != id {
		return
	}
	c.chat.lines = c.chat.lines[:0]
	c.chat.selection = chatSelection{}
	c.chat.top = 0
	c.chat.follow = true
}

// SetChatBusy updates the running state and status line of the chat.
func (c *Core) SetChatBusy(id string, busy bool, status string) {
	if !c.chat.active || c.chat.id != id {
		return
	}
	c.chat.busy = busy
	c.chat.status = status
}

// CloseChat marks a conversation finished, usually because the agent exited.
func (c *Core) CloseChat(id, status string) {
	c.collapsed = removeCollapsed(c.collapsed, id)
	if !c.chat.active || c.chat.id != id {
		return
	}
	c.chat.busy = false
	c.chat.closed = true
	c.chat.status = status
	if status != "" {
		c.chat.lines = append(c.chat.lines, status)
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
	switch k {
	case "<Esc>":
		c.chat.active = false
		c.collapseTerminal(c.chat.id)
	case "<F10>":
		c.FocusEditor()
	case "<C-c>":
		if c.chat.selection.active {
			c.copyChatSelection()
		} else if c.chat.busy {
			c.chatReq = &ChatRequest{Kind: ChatCancel, ID: c.chat.id}
		}
	case "<C-v>":
		if !c.chat.closed && c.chat.clipboard != "" {
			c.chat.input += c.chat.clipboard
		}
	case "<CR>":
		if c.chat.busy || c.chat.closed || c.chat.input == "" || c.chat.id == "" {
			return
		}
		c.chat.lines = append(c.chat.lines, "you: "+c.chat.input)
		if strings.HasPrefix(c.chat.input, "/") {
			c.chat.lines = append(c.chat.lines, "")
		}
		c.chatReq = &ChatRequest{Kind: ChatPrompt, ID: c.chat.id, Text: c.chat.input}
		c.chat.input = ""
		c.chat.follow = true
		c.chat.top = max(len(c.chat.lines)-1, 0)
	case "<S-CR>", "<A-CR>":
		if !c.chat.closed {
			c.chat.input += "\n"
		}
	case "<BS>":
		if c.chat.input != "" {
			_, size := utf8.DecodeLastRuneInString(c.chat.input)
			c.chat.input = c.chat.input[:len(c.chat.input)-size]
		}
	case "<Up>":
		c.chat.top = max(c.chat.top-1, 0)
		c.chat.follow = false
	case "<Down>":
		c.chat.top++
		c.chat.follow = true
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
			c.chat.input += " "
			return
		}
		if utf8.RuneCountInString(k) == 1 && k != "" && k[0] >= 0x20 {
			c.chat.input += k
		}
	}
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
			return max(h-chatInputRows(c.chat.input, w)-1, 1)
		}
	}
	return max(c.h-3, 1)
}

// chatStatusLine is the chat tile's status word (the title is rendered first).
func (c *Core) chatStatusLine() string {
	switch {
	case c.chat.closed:
		return "agent exited"
	case c.chat.busy:
		return "working"
	case c.chat.status != "":
		return c.chat.status
	}
	return "ready"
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

// renderChatTile draws the conversation, wrapped input and cursor inside the
// chat tile's content rect. It runs on the render path, so it must not allocate.
func (c *Core) renderChatTile(g *ui.Grid, x, y, w, h int, focused bool) ui.Cursor {
	wordWrap := c.cfg.WordWrap()
	inputRows := chatInputRowsMode(c.chat.input, w, wordWrap)
	transcript := max(h-inputRows, 0)
	maxTop := max(c.chatDisplayRows(w)-transcript, 0)
	if c.chat.follow {
		c.chat.top = maxTop
	}
	c.chat.top = min(max(c.chat.top, 0), maxTop)
	c.renderChatLines(g, x, y, w, transcript)

	iy := y + transcript
	g.Fill(x, iy, w, min(inputRows, h), ' ', c.theme.ChatInput)
	promptStyle := c.theme.ChatUser
	promptStyle.Bg = c.theme.ChatInput.Bg
	g.Text(x+1, iy, x+w, "›", promptStyle)
	lastWidth := 0
	if c.chat.input == "" {
		hintStyle := c.theme.ChatInput
		hintStyle.Fg = ui.Palette(244)
		hint := "Type a message"
		switch {
		case c.chat.closed:
			hint = "Agent exited"
		case c.chat.busy:
			hint = "Working…  Ctrl-C to cancel"
		}
		g.Text(x+3, iy, x+w-1, hint, hintStyle)
	} else {
		visible := max(w-4, 1)
		start, row := 0, 0
		for {
			end, next, more := nextTextWrapRow(c.chat.input, start, visible, wordWrap, false)
			g.Text(x+3, iy+row, x+w, c.chat.input[start:end], c.theme.ChatInput)
			if !more {
				lastWidth = ui.TextWidth(c.chat.input[start:end])
				break
			}
			row++
			start = next
		}
	}
	if !focused {
		return ui.Cursor{Shape: ui.CursorHidden}
	}
	cx := min(3+lastWidth, max(w-1, 0))
	return ui.Cursor{X: x + cx, Y: iy + inputRows - 1, Shape: ui.CursorBar}
}

func chatRowWidth(w, row int) int {
	return max(w-2-min(row, 1)*2, 1)
}

func chatInlineMarkerLen(line string, i, prefixLen int) int {
	if i < prefixLen {
		return 0
	}
	if line[i] == '`' {
		return 1
	}
	if strings.HasPrefix(line[i:], "**") {
		return 2
	}
	return 0
}

func chatTokenExceeds(line string, i, prefixLen, rem int, prev rune, hasPrev bool) bool {
	width := 0
	for j := i; j < len(line); {
		if skip := chatInlineMarkerLen(line, j, prefixLen); skip > 0 {
			j += skip
			continue
		}
		r, n := utf8.DecodeRuneInString(line[j:])
		if r == '\n' || isWrapSpace(r) {
			return false
		}
		width += ui.RuneWidth(r)
		if width > rem {
			return true
		}
		nextPos := j + n
		for nextPos < len(line) {
			if skip := chatInlineMarkerLen(line, nextPos, prefixLen); skip > 0 {
				nextPos += skip
				continue
			}
			break
		}
		if nextPos >= len(line) {
			return false
		}
		next, _ := utf8.DecodeRuneInString(line[nextPos:])
		if next == '\n' || shouldStartNewTokenAfter(prev, r, next, hasPrev, true) {
			return false
		}
		prev = r
		hasPrev = true
		j = nextPos
	}
	return false
}

func nextChatWrapRow(line string, start, prefixLen, tw int, wordWrap, trimAfterWrap bool) (end, next int, more bool) {
	if tw <= 0 {
		tw = 1
	}
	col := 0
	rowHasContent := false
	atTokenStart := true
	var prev rune
	hasPrev := false
	for i := start; i < len(line); {
		if skip := chatInlineMarkerLen(line, i, prefixLen); skip > 0 {
			i += skip
			continue
		}
		r, n := utf8.DecodeRuneInString(line[i:])
		if r == '\n' {
			return i, i + 1, true
		}
		if wordWrap && atTokenStart && rowHasContent && col > 0 && !isWrapSpace(r) {
			if chatTokenExceeds(line, i, prefixLen, tw-col, prev, hasPrev) {
				return i, i, true
			}
		}
		rw := ui.RuneWidth(r)
		if col > 0 && col+rw > tw {
			if trimAfterWrap && r == ' ' {
				next := i + n
				for next < len(line) && line[next] == ' ' {
					next++
				}
				if next < len(line) && line[next] == '\n' {
					return i, next + 1, true
				}
				return i, next, next < len(line)
			}
			return i, i, true
		}
		col += rw
		if !isWrapSpace(r) {
			rowHasContent = true
		}
		nextPos := i + n
		peek := nextPos
		for peek < len(line) {
			if skip := chatInlineMarkerLen(line, peek, prefixLen); skip > 0 {
				peek += skip
				continue
			}
			break
		}
		var nextRune rune
		hasNext := false
		if peek < len(line) {
			nr, _ := utf8.DecodeRuneInString(line[peek:])
			if nr != '\n' {
				nextRune = nr
				hasNext = true
			}
		}
		atTokenStart = shouldStartNewTokenAfter(prev, r, nextRune, hasPrev, hasNext)
		prev = r
		hasPrev = true
		i = nextPos
	}
	return len(line), len(line), false
}

func (c *Core) chatLineRowsMode(s string, w int, wordWrap bool) int {
	_, _, prefixLen := c.chatLineStyles(s)
	rows, start := 0, 0
	for {
		_, next, more := nextChatWrapRow(s, start, prefixLen, chatRowWidth(w, rows), wordWrap, wordWrap)
		rows++
		if !more {
			return rows
		}
		start = next
	}
}

func (c *Core) chatDisplayRows(w int) int {
	wordWrap := c.cfg.WordWrap()
	rows := 0
	for _, line := range c.chat.lines {
		rows += c.chatLineRowsMode(line, w, wordWrap)
	}
	return rows
}

func (c *Core) chatLineStyles(line string) (ui.Style, ui.Style, int) {
	prefix, body := c.theme.Text, c.theme.Text
	prefixLen := 0
	switch {
	case strings.HasPrefix(line, "you: "):
		prefix, prefixLen = c.theme.ChatUser, len("you: ")
	case strings.HasPrefix(line, "agent: "):
		prefix, body, prefixLen = c.theme.ChatAgent, c.theme.ChatAgent, len("agent: ")
		if strings.HasPrefix(line[prefixLen:], "#") {
			body = c.theme.ChatHeading
		}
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

func (c *Core) drawChatLineRow(g *ui.Grid, x, y, w int, lineIndex int, line string, start, end, row int) {
	prefix, body, prefixLen := c.chatLineStyles(line)
	if row > 0 && body == c.theme.ChatHeading {
		body = c.theme.ChatAgent
	}
	limit := x + w
	x += 1 + min(row, 1)*2
	for start < min(end, prefixLen) {
		style := prefix
		if c.chatCellSelected(lineIndex, start) {
			style.Bg = c.theme.Selection.Bg
		}
		_, size := utf8.DecodeRuneInString(line[start:prefixLen])
		g.Text(x, y, limit, line[start:start+size], style)
		x += ui.TextWidth(line[start : start+size])
		start += size
	}
	if end > prefixLen {
		start = max(start, prefixLen)
		code, bold := false, false
		for i := prefixLen; i < start; {
			switch {
			case line[i] == '`':
				code = !code
				i++
			case strings.HasPrefix(line[i:start], "**"):
				bold = !bold
				i += 2
			default:
				_, size := utf8.DecodeRuneInString(line[i:start])
				i += size
			}
		}
		for start < end {
			size := 1
			switch {
			case line[start] == '`':
				code = !code
			case strings.HasPrefix(line[start:end], "**"):
				bold = !bold
				size = 2
			default:
				style := body
				if code {
					style = c.theme.ChatCode
				}
				if bold {
					style.Attr |= ui.Bold
				}
				if c.chatCellSelected(lineIndex, start) {
					style.Bg = c.theme.Selection.Bg
				}
				_, size = utf8.DecodeRuneInString(line[start:end])
				g.Text(x, y, limit, line[start:start+size], style)
				x += ui.TextWidth(line[start : start+size])
			}
			start += size
		}
	}
}

func (c *Core) renderChatLines(g *ui.Grid, x, y, w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	wordWrap := c.cfg.WordWrap()
	skip, drawn := c.chat.top, 0
	for lineIndex, line := range c.chat.lines {
		_, _, prefixLen := c.chatLineStyles(line)
		start, row := 0, 0
		for {
			end, next, more := nextChatWrapRow(line, start, prefixLen, chatRowWidth(w, row), wordWrap, wordWrap)
			if skip > 0 {
				skip--
			} else {
				c.drawChatLineRow(g, x, y+drawn, w, lineIndex, line, start, end, row)
				drawn++
				if drawn >= h {
					return
				}
			}
			if !more {
				break
			}
			row++
			start = next
		}
	}
}

func chatRowPosition(lineIndex int, line string, start, end, prefixLen, row, px, x int) chatPosition {
	local := px - x - 1 - min(row, 1)*2
	if local <= 0 {
		return chatPosition{line: lineIndex, off: start}
	}
	for i := start; i < end; {
		if skip := chatInlineMarkerLen(line, i, prefixLen); skip > 0 {
			i += skip
			continue
		}
		r, size := utf8.DecodeRuneInString(line[i:end])
		local -= ui.RuneWidth(r)
		if local < 0 {
			return chatPosition{line: lineIndex, off: i}
		}
		i += size
	}
	return chatPosition{line: lineIndex, off: end}
}

func (c *Core) chatPositionAt(px, py, x, y, w, h int) (chatPosition, bool) {
	wordWrap := c.cfg.WordWrap()
	transcript := max(h-chatInputRowsMode(c.chat.input, w, wordWrap), 0)
	if w <= 0 || py < y || py >= y+transcript {
		return chatPosition{}, false
	}
	target := py - y
	skip, drawn := c.chat.top, 0
	for lineIndex, line := range c.chat.lines {
		_, _, prefixLen := c.chatLineStyles(line)
		start, row := 0, 0
		for {
			end, next, more := nextChatWrapRow(line, start, prefixLen, chatRowWidth(w, row), wordWrap, wordWrap)
			if skip > 0 {
				skip--
			} else if drawn == target {
				return chatRowPosition(lineIndex, line, start, end, prefixLen, row, px, x), true
			} else {
				drawn++
			}
			if !more {
				break
			}
			row++
			start = next
		}
	}
	return chatPosition{}, false
}

// chatTileMouse handles clicks, selection and the wheel inside the chat tile.
func (c *Core) chatTileMouse(panel *terminalState, x, y, w, h int, m Mouse) {
	switch m.Action {
	case Press:
		c.FocusTerminal(panel.id)
		c.chat.selection = chatSelection{}
		if pos, ok := c.chatPositionAt(m.X, m.Y, x, y, w, h); ok {
			c.chat.selection.start = pos
			c.chat.selection.end = pos
			c.chat.selection.dragging = true
		}
	case Drag, Release:
		if !c.chat.selection.dragging {
			return
		}
		if pos, ok := c.chatPositionAt(m.X, m.Y, x, y, w, h); ok {
			c.chat.selection.end = pos
			c.chat.selection.active = c.chat.selection.start != pos
		}
		if m.Action == Release {
			c.chat.selection.dragging = false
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
