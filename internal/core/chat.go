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

// chatInputRows is the number of rows needed to show the whole input.
func chatInputRows(s string, w int) int {
	rows, col := 1, 0
	visible := max(w-4, 1)
	for _, r := range s {
		if r == '\n' {
			rows++
			col = 0
			continue
		}
		rw := ui.RuneWidth(r)
		if col > 0 && col+rw > visible {
			rows++
			col = 0
		}
		col += rw
	}
	return rows
}

// renderChatTile draws the conversation, wrapped input and cursor inside the
// chat tile's content rect. It runs on the render path, so it must not allocate.
func (c *Core) renderChatTile(g *ui.Grid, x, y, w, h int, focused bool) ui.Cursor {
	inputRows := chatInputRows(c.chat.input, w)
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
		start, col, row := 0, 0, 0
		visible := max(w-4, 1)
		for i, r := range c.chat.input {
			rw := ui.RuneWidth(r)
			if r == '\n' || col > 0 && col+rw > visible {
				g.Text(x+3, iy+row, x+w, c.chat.input[start:i], c.theme.ChatInput)
				row++
				start, col = i, 0
				if r == '\n' {
					start = i + 1
					continue
				}
			}
			col += rw
		}
		g.Text(x+3, iy+row, x+w, c.chat.input[start:], c.theme.ChatInput)
	}
	if !focused {
		return ui.Cursor{Shape: ui.CursorHidden}
	}
	lastBreak := strings.LastIndexByte(c.chat.input, '\n')
	lastLine := c.chat.input[lastBreak+1:]
	lastRows := chatInputRows(lastLine, w)
	lastWidth := ui.TextWidth(lastLine)
	if lastRows > 1 {
		lastWidth -= (lastRows - 1) * max(w-4, 1)
	}
	cx := min(3+lastWidth, max(w-1, 0))
	return ui.Cursor{X: x + cx, Y: iy + inputRows - 1, Shape: ui.CursorBar}
}

func chatRowWidth(w, row int) int {
	return max(w-2-min(row, 1)*2, 1)
}

func chatLineRows(s string, w int) int {
	rows, col := 1, 0
	for _, r := range s {
		if r == '\n' {
			rows++
			col = 0
			continue
		}
		rw := ui.RuneWidth(r)
		if col > 0 && col+rw > chatRowWidth(w, rows-1) {
			rows++
			col = 0
		}
		col += rw
	}
	return rows
}

func (c *Core) chatDisplayRows(w int) int {
	rows := 0
	for _, line := range c.chat.lines {
		rows += chatLineRows(line, w)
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
	skip, drawn := c.chat.top, 0
	for lineIndex, line := range c.chat.lines {
		start, col, row := 0, 0, 0
		for i, r := range line {
			rw := ui.RuneWidth(r)
			if r == '\n' || col > 0 && col+rw > chatRowWidth(w, row) {
				if skip > 0 {
					skip--
				} else {
					c.drawChatLineRow(g, x, y+drawn, w, lineIndex, line, start, i, row)
					drawn++
				}
				row++
				start, col = i, 0
				if r == '\n' {
					start = i + 1
					continue
				}
			}
			col += rw
		}
		if drawn >= h {
			return
		}
		if skip > 0 {
			skip--
		} else {
			c.drawChatLineRow(g, x, y+drawn, w, lineIndex, line, start, len(line), row)
			drawn++
		}
	}
}

func chatRowPosition(lineIndex int, line string, start, end, row, px, x int) chatPosition {
	local := px - x - 1 - min(row, 1)*2
	if local <= 0 {
		return chatPosition{line: lineIndex, off: start}
	}
	for i := start; i < end; {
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
	transcript := max(h-chatInputRows(c.chat.input, w), 0)
	if w <= 0 || py < y || py >= y+transcript {
		return chatPosition{}, false
	}
	target := py - y
	skip, drawn := c.chat.top, 0
	for lineIndex, line := range c.chat.lines {
		start, col, row := 0, 0, 0
		for i, r := range line {
			rw := ui.RuneWidth(r)
			if r == '\n' || col > 0 && col+rw > chatRowWidth(w, row) {
				if skip > 0 {
					skip--
				} else if drawn == target {
					return chatRowPosition(lineIndex, line, start, i, row, px, x), true
				} else {
					drawn++
				}
				row++
				start, col = i, 0
				if r == '\n' {
					start = i + 1
					continue
				}
			}
			col += rw
		}
		if skip > 0 {
			skip--
		} else if drawn == target {
			return chatRowPosition(lineIndex, line, start, len(line), row, px, x), true
		} else {
			drawn++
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
