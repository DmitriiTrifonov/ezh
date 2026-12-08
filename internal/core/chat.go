package core

import (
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

type chatState struct {
	id     string
	title  string
	lines  []string
	top    int
	follow bool
	input  string
	busy   bool
	closed bool
	status string
	active bool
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
		if c.chat.busy {
			c.chatReq = &ChatRequest{Kind: ChatCancel, ID: c.chat.id}
		}
	case "<CR>":
		if c.chat.busy || c.chat.closed || c.chat.input == "" || c.chat.id == "" {
			return
		}
		c.chat.lines = append(c.chat.lines, "you: "+c.chat.input)
		c.chatReq = &ChatRequest{Kind: ChatPrompt, ID: c.chat.id, Text: c.chat.input}
		c.chat.input = ""
		c.chat.follow = true
		c.chat.top = max(len(c.chat.lines)-1, 0)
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

// chatRows is the number of transcript rows visible above the input line.
func (c *Core) chatRows() int {
	if c.chat.id != "" {
		if index := c.terminalIndex(c.chat.id); index >= 0 {
			_, _, _, h := c.terminalRect(index)
			return max(h-2, 1)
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

// renderChatTile draws the conversation, input line and cursor inside the chat
// tile's content rect. It runs on the render path, so it must not allocate.
func (c *Core) renderChatTile(g *ui.Grid, x, y, w, h int, focused bool) ui.Cursor {
	transcript := max(h-1, 0)
	maxTop := max(len(c.chat.lines)-transcript, 0)
	if c.chat.follow {
		c.chat.top = maxTop
	}
	c.chat.top = min(max(c.chat.top, 0), maxTop)
	for row := 0; row < transcript && c.chat.top+row < len(c.chat.lines); row++ {
		g.Text(x, y+row, x+w, c.chat.lines[c.chat.top+row], c.theme.Text)
	}

	iy := y + h - 1
	g.Fill(x, iy, w, 1, ' ', c.theme.Status)
	g.Text(x, iy, x+w, "> ", c.theme.ModeSel)
	g.Text(x+2, iy, x+w, c.chat.input, c.theme.Text)
	if !focused {
		return ui.Cursor{Shape: ui.CursorHidden}
	}
	cx := 2 + ui.TextWidth(c.chat.input)
	if cx > w-1 {
		cx = max(w-1, 0)
	}
	return ui.Cursor{X: x + cx, Y: iy, Shape: ui.CursorBar}
}

// chatTileMouse handles clicks and the wheel inside the chat tile.
func (c *Core) chatTileMouse(panel *terminalState, x, y, w, h int, m Mouse) {
	switch m.Action {
	case Press, Context:
		c.FocusTerminal(panel.id)
	case WheelUp:
		c.chat.top = max(c.chat.top-wheelStep, 0)
		c.chat.follow = false
	case WheelDown:
		c.chat.top += wheelStep
		c.chat.follow = true
	}
}
