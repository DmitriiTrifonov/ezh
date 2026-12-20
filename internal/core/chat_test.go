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
	index := c.terminalIndex("kimi-acp-1")
	if index < 0 {
		t.Fatal("chat tile is not open")
	}
	x, y, _, h := c.terminalRect(index)
	if got := g.At(x, y+h-1).Ch; got != 'k' {
		t.Fatalf("chat title = %q", got) // "kimi acp · ready"
	}
	if got := g.At(x+1, y).Ch; got != 'a' {
		t.Fatalf("transcript = %q", got) // "agent: ready"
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

func TestChatSlashCommandStartsResponseOnNewLine(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "agent", nil, false, "ready")
	keys(c, "/help<CR>")
	if got := c.chat.lines; len(got) != 2 || got[0] != "you: /help" || got[1] != "" {
		t.Fatalf("slash command lines = %q", got)
	}
	c.ChatLine("acp-1", "agent: # Commands")
	if got := c.chat.lines[len(c.chat.lines)-1]; got != "agent: # Commands" {
		t.Fatalf("response line = %q", got)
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

func TestChatTranscriptWrapsLongLines(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "agent", nil, false, "ready")
	index := c.terminalIndex("acp-1")
	x, _, w, _ := c.terminalRect(index)
	c.ChatLine("acp-1", strings.Repeat("я", chatRowWidth(w, 0))+"конец")
	var g ui.Grid
	c.Render(&g)
	if got := g.At(x+1, 0).Ch; got != 'я' {
		t.Fatalf("first wrapped row starts with %q", got)
	}
	secondRow := make([]rune, 0, 4)
	for col := x + 3; col < x+7; col++ {
		secondRow = append(secondRow, g.At(col, 1).Ch)
	}
	if got := string(secondRow); got != "коне" {
		t.Fatalf("second wrapped row = %q", got)
	}
}

func TestChatFormatsMarkdownAndNewlines(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "agent", []string{"agent: # Commands\n- `/help` — **show help**"}, false, "ready")
	var g ui.Grid
	c.Render(&g)
	index := c.terminalIndex("acp-1")
	x, y, w, _ := c.terminalRect(index)
	row := func(row int) string {
		var text strings.Builder
		for col := x; col < x+w; col++ {
			text.WriteRune(g.At(col, y+row).Ch)
		}
		return strings.TrimSpace(text.String())
	}
	if got := row(0); got != "agent: # Commands" {
		t.Fatalf("heading row = %q", got)
	}
	if got := row(1); got != "- /help — show" {
		t.Fatalf("command row 1 = %q, want %q", got, "- /help — show")
	}
	if got := row(2); got != "help" {
		t.Fatalf("command row 2 = %q, want %q", got, "help")
	}
	if got := g.At(x+8, y).Style; got != c.theme.ChatHeading {
		t.Fatalf("heading style = %+v", got)
	}
	if got := g.At(x+5, y+1).Style; got != c.theme.ChatCode {
		t.Fatalf("code style = %+v", got)
	}
	bold := c.theme.ChatAgent
	bold.Attr |= ui.Bold
	if got := g.At(x+13, y+1).Style; got != bold {
		t.Fatalf("bold style = %+v, want %+v", got, bold)
	}
}

func TestChatColorsRolesAndShowsInputHints(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "agent", []string{
		"you: hello",
		"agent: hi",
		"thinking: checking",
		"tool: read main.go",
		"plan:",
		"  [pending] answer",
	}, true, "")
	var g ui.Grid
	cursor := c.Render(&g)
	index := c.terminalIndex("acp-1")
	x, y, _, h := c.terminalRect(index)
	styles := []ui.Style{c.theme.ChatUser, c.theme.ChatAgent, c.theme.ChatThought, c.theme.ChatTool, c.theme.ChatPlan, c.theme.ChatPlan}
	for i, want := range styles {
		got := g.At(x+1, y+i).Style
		if i != 5 {
			want.Attr |= ui.Bold
		}
		if got != want {
			t.Errorf("line %d style = %+v, want %+v", i, got, want)
		}
	}
	inputY := y + h - 2
	if got := g.At(x+1, inputY).Ch; got != '›' {
		t.Fatalf("input prompt = %q", got)
	}
	if got := g.At(x+3, inputY).Ch; got != 'W' {
		t.Fatalf("busy input hint = %q", got)
	}
	if cursor.X != x+3 || cursor.Y != inputY {
		t.Fatalf("empty input cursor = %+v", cursor)
	}
}

func TestChatInputWrapsAndShowsEveryLine(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "agent", nil, false, "ready")
	keys(c, "a very long prompt whose beginning and end must stay visible<S-CR>вторая строка")
	var g ui.Grid
	cursor := c.Render(&g)
	index := c.terminalIndex("acp-1")
	x, y, w, h := c.terminalRect(index)
	inputRows := chatInputRows(c.chat.input, w)
	if inputRows < 3 {
		t.Fatalf("input rows = %d, want wrapped text and an explicit newline", inputRows)
	}
	var input strings.Builder
	for row := 0; row < inputRows; row++ {
		for col := x + 3; col < x+w; col++ {
			input.WriteRune(g.At(col, y+h-1-inputRows+row).Ch)
		}
		input.WriteByte('\n')
	}
	for _, want := range []string{"a very long", "prompt whose", "beginning and", "end must stay", "visible", "вторая строка"} {
		if !strings.Contains(input.String(), want) {
			t.Errorf("input rows do not contain %q:\n%s", want, input.String())
		}
	}
	if cursor.X != x+3+ui.TextWidth("вторая строка") || cursor.Y != y+h-2 {
		t.Fatalf("input cursor = %+v, tile = (%d, %d, %d, %d)", cursor, x, y, w, h)
	}
	keys(c, "<CR>")
	req, ok := c.TakeChatRequest()
	want := "a very long prompt whose beginning and end must stay visible\nвторая строка"
	if !ok || req.Text != want {
		t.Fatalf("multiline prompt request = %+v, ok=%v", req, ok)
	}
}

func TestChatTileCommandAndCollapsedChip(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "agent", []string{"hello"}, false, "ready")
	c.FocusEditor()
	keys(c, ":tile chat<CR>")
	if !c.chatFocused() {
		t.Fatal(":tile chat did not focus the chat tile")
	}
	c.Key("<Esc>")
	if c.ChatActive() || c.terminalIndex("acp-1") >= 0 {
		t.Fatal("Esc did not collapse the chat tile")
	}
	// The collapsed chip asks the server to reopen the ACP chat.
	var g ui.Grid
	c.Render(&g)
	if len(c.collapsedHits) != 1 || c.collapsedHits[0].id != "acp-1" {
		t.Fatalf("collapsed hits = %#v", c.collapsedHits)
	}
	hit := c.collapsedHits[0]
	c.Mouse(Mouse{X: hit.start, Y: c.h - 2, Action: Press})
	req, ok := c.TakeAgentRequest()
	if !ok || req.Action != AgentShow || req.ID != "acp-1" {
		t.Fatalf("chip did not request AgentShow: %+v, ok=%v", req, ok)
	}
}

func TestChatMouseSelectionCopiesAndPastes(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "agent", []string{"abcdef", "abcdef"}, true, "")
	var g ui.Grid
	c.Render(&g)
	index := c.terminalIndex("acp-1")
	x, y, _, _ := c.terminalRect(index)
	c.Mouse(Mouse{X: x + 3, Y: y, Action: Press})
	c.Mouse(Mouse{X: x + 6, Y: y, Action: Drag})
	c.Mouse(Mouse{X: x + 5, Y: y + 1, Action: Drag})
	c.Mouse(Mouse{X: x + 5, Y: y + 1, Action: Release})
	if got := c.selectedChatText(); got != "cdef\nabcd" {
		t.Fatalf("selected text = %q", got)
	}
	c.Key("<C-c>")
	if got, ok := c.TakeClipboard(); !ok || got != "cdef\nabcd" {
		t.Fatalf("clipboard = (%q, %v)", got, ok)
	}
	if _, ok := c.TakeChatRequest(); ok {
		t.Fatal("copying a selection cancelled the running turn")
	}
	c.Key("<C-v>")
	if got := c.chat.input; got != "cdef\nabcd" {
		t.Fatalf("input = %q", got)
	}
	c.Mouse(Mouse{X: x + 3, Y: y, Action: Context})
	if got, ok := c.TakeClipboard(); !ok || got != "cdef\nabcd" {
		t.Fatalf("right-click clipboard = (%q, %v)", got, ok)
	}
}

func TestChatMouseSelectionHandlesUnicodeAndWrapping(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "agent", []string{"я🙂z" + strings.Repeat("a", 80)}, false, "")
	var g ui.Grid
	c.Render(&g)
	index := c.terminalIndex("acp-1")
	x, y, w, _ := c.terminalRect(index)
	c.Mouse(Mouse{X: x + 1, Y: y, Action: Press})
	c.Mouse(Mouse{X: x + 4, Y: y, Action: Drag})
	c.Mouse(Mouse{X: x + 4, Y: y, Action: Release})
	if got := c.selectedChatText(); got != "я🙂" {
		t.Fatalf("Unicode selection = %q", got)
	}
	c.Mouse(Mouse{X: x + 1, Y: y, Action: Press})
	c.Mouse(Mouse{X: x + 3, Y: y + 1, Action: Drag})
	c.Mouse(Mouse{X: x + 3, Y: y + 1, Action: Release})
	want := "я🙂z" + strings.Repeat("a", chatRowWidth(w, 0)-ui.TextWidth("я🙂z"))
	if got := c.selectedChatText(); got != want {
		t.Fatalf("wrapped selection = %q, want %q", got, want)
	}
}

func TestChatCopyWithoutSelectionStillCancels(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "agent", []string{"agent: working"}, true, "")
	c.Key("<C-c>")
	if req, ok := c.TakeChatRequest(); !ok || req.Kind != ChatCancel {
		t.Fatalf("cancel request = %+v, ok=%v", req, ok)
	}
}

func TestChatRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = "agent: a long enough transcript line to fill the window"
	}
	c.ShowChat("acp-1", "agent", lines, true, "")
	c.chat.input = "a long enough input line to require horizontal scrolling"
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(20, func() { c.Render(&g) }); n != 0 {
		t.Errorf("%v allocations per chat frame", n)
	}
}

func TestChatCloseActionsStopAgentWithoutCollapsedChip(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "agent", []string{"hello"}, false, "ready")

	// Ctrl-q x requests AgentClose instead of collapsing into the status bar.
	if !c.TerminalKey("<C-q>") || !c.TerminalKey("x") {
		t.Fatal("Ctrl-q x was not handled by the chat tile")
	}
	req, ok := c.TakeAgentRequest()
	if !ok || req.Action != AgentClose || req.ID != "acp-1" {
		t.Fatalf("Ctrl-q x did not request AgentClose: %+v, ok=%v", req, ok)
	}
	if len(c.collapsed) != 0 {
		t.Fatalf("Ctrl-q x left collapsed chip: %#v", c.collapsed)
	}

	// Clicking the × button also requests AgentClose instead of collapsing.
	index := c.terminalIndex("acp-1")
	x, y, w, h := c.terminalRect(index)
	c.Mouse(Mouse{X: x + w - 1, Y: y + h - 1, Action: Press})
	req, ok = c.TakeAgentRequest()
	if !ok || req.Action != AgentClose || req.ID != "acp-1" {
		t.Fatalf("× click did not request AgentClose: %+v, ok=%v", req, ok)
	}
	if len(c.collapsed) != 0 {
		t.Fatalf("× click left collapsed chip: %#v", c.collapsed)
	}

	// When the ACP agent has already exited, Ctrl-q x closes the tile directly
	// without leaving a collapsed chip.
	c.CloseChat("acp-1", "agent exited")
	if !c.TerminalKey("<C-q>") || !c.TerminalKey("x") {
		t.Fatal("Ctrl-q x was not handled on an exited chat tile")
	}
	if c.terminalIndex("acp-1") >= 0 || c.ChatActive() || len(c.collapsed) != 0 {
		t.Fatalf("exited chat tile did not close cleanly: active=%v collapsed=%#v", c.ChatActive(), c.collapsed)
	}
	if _, ok := c.TakeAgentRequest(); ok {
		t.Fatal("closing an already-exited chat tile should not request AgentClose")
	}
}

func TestChatExitRemovesCollapsedChip(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "agent", []string{"hello"}, false, "ready")
	c.TerminalKey("<C-q>")
	c.TerminalKey("a")
	if len(c.collapsed) != 1 {
		t.Fatalf("collapsed = %#v", c.collapsed)
	}
	c.CloseChat("acp-1", "agent exited")
	if len(c.collapsed) != 0 {
		t.Fatalf("collapsed after chat exit = %#v", c.collapsed)
	}
}

func TestChatWordWrapSelectionAndInputCursor(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "agent", []string{"agent: hello world-wide internal/core/wrap.go"}, false, "ready")
	var g ui.Grid
	c.Render(&g)
	index := c.terminalIndex("acp-1")
	x, y, w, h := c.terminalRect(index)

	// Select across wrapped transcript rows: original text including spaces is copied intact.
	c.Mouse(Mouse{X: x + 1, Y: y, Action: Press})
	c.Mouse(Mouse{X: x + w - 1, Y: y + 1, Action: Drag})
	c.Mouse(Mouse{X: x + w - 1, Y: y + 1, Action: Release})
	gotSel := c.selectedChatText()
	if !strings.HasPrefix(gotSel, "agent: hello ") || !strings.Contains(gotSel, "world-wide") {
		t.Fatalf("word-wrapped chat selection = %q", gotSel)
	}

	// Typing a multi-word input that wraps places the bar cursor at the end of the last word-wrapped row.
	c.chat.input = ""
	keys(c, "one two three four five")
	cur := c.Render(&g)
	inputRows := chatInputRows(c.chat.input, w)
	lastRowStart := 0
	visible := max(w-4, 1)
	for {
		_, next, more := nextTextWrapRow(c.chat.input, lastRowStart, visible, true, false)
		if !more {
			break
		}
		lastRowStart = next
	}
	wantX := x + min(3+ui.TextWidth(c.chat.input[lastRowStart:]), max(w-1, 0))
	wantY := y + h - 2
	if cur.X != wantX || cur.Y != wantY || inputRows < 2 {
		t.Fatalf("word-wrapped input cursor = %+v (rows=%d), want (%d, %d)", cur, inputRows, wantX, wantY)
	}
}
