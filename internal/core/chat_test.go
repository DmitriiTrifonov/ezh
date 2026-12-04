package core

import (
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func TestChatWindowSendsPrompts(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("kimi-acp-1", "kimi acp", []string{"agent: ready"}, false, "ready")
	if !c.ChatActive() {
		t.Fatal("chat did not open")
	}
	var g ui.Grid
	c.Render(&g)
	if got := g.At(0, 0).Ch; got != 'k' {
		t.Fatalf("chat title = %q", got)
	}
	if got := g.At(0, 1).Ch; got != 'a' {
		t.Fatalf("transcript = %q", got)
	}

	keys(c, "hello world<CR>")
	req, ok := c.TakeChatRequest()
	if !ok || req.Kind != ChatPrompt || req.ID != "kimi-acp-1" || req.Text != "hello world" {
		t.Fatalf("prompt request: %+v, ok=%v", req, ok)
	}
	if !strings.Contains(strings.Join(c.chat.lines, "\n"), "you: hello world") {
		t.Fatalf("chat lines: %q", c.chat.lines)
	}

	// A running turn rejects Enter and accepts Ctrl-c.
	c.SetChatBusy("kimi-acp-1", true, "")
	keys(c, "ignored<CR>")
	if _, ok := c.TakeChatRequest(); ok {
		t.Fatal("Enter started a second prompt while the agent was busy")
	}
	c.Key("<C-c>")
	if req, ok := c.TakeChatRequest(); !ok || req.Kind != ChatCancel || req.ID != "kimi-acp-1" {
		t.Fatalf("cancel request: %+v, ok=%v", req, ok)
	}

	// Backspace edits the input, Esc hides the window but keeps the agent.
	c.chat.input = ""
	keys(c, "ab<BS>c")
	if c.chat.input != "ac" {
		t.Fatalf("input = %q", c.chat.input)
	}
	c.Key("<Esc>")
	if c.ChatActive() {
		t.Fatal("Esc did not close the chat window")
	}
}

func TestChatStreamsUpdates(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "agent", nil, true, "")
	c.ChatLine("acp-1", "agent: ")
	c.ChatAppend("acp-1", "hel")
	c.ChatAppend("acp-1", "lo")
	c.ChatLine("other", "must not appear")
	if got := c.chat.lines[len(c.chat.lines)-1]; got != "agent: hello" {
		t.Fatalf("streamed line = %q", got)
	}
	if len(c.chat.lines) != 1 {
		t.Fatalf("closed chats received updates: %q", c.chat.lines)
	}
	c.CloseChat("acp-1", "agent exited")
	if c.chat.busy || !c.chat.closed || c.chat.lines[len(c.chat.lines)-1] != "agent exited" {
		t.Fatalf("closed chat state: %+v", c.chat)
	}
	c.chat.input = "ignored"
	c.Key("<CR>")
	if _, ok := c.TakeChatRequest(); ok {
		t.Fatal("a closed chat still sent a prompt")
	}
}

func TestChatRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = "agent: a long enough transcript line to fill the window"
	}
	c.ShowChat("acp-1", "agent", lines, true, "")
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(20, func() { c.Render(&g) }); n != 0 {
		t.Errorf("%v allocations per chat frame", n)
	}
}
