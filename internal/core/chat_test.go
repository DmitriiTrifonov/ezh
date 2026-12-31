package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/syntax"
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

	// A running turn queues Enter as a follow-up and accepts Ctrl-c.
	c.SetChatBusy("kimi-acp-1", true, "")
	keys(c, "follow-up<CR>")
	if req, ok := c.TakeChatRequest(); !ok || req.Kind != ChatPrompt || req.ID != "kimi-acp-1" || req.Text != "follow-up" {
		t.Fatalf("busy prompt request: %+v, ok=%v", req, ok)
	}
	if !strings.Contains(c.chat.statusLine, "working") {
		t.Fatalf("busy status line = %q", c.chat.statusLine)
	}
	c.SetChatQueued("kimi-acp-1", 2)
	if got := c.chat.statusLine; got != "working · queued: 2" {
		t.Fatalf("queued status line = %q", got)
	}
	c.Resize(120, 24)
	var qg ui.Grid
	c.Render(&qg)
	if got := gridText(&qg); !strings.Contains(got, "working · queued: 2") {
		t.Fatalf("rendered chat missing queued status:\n%s", got)
	}
	c.SetChatQueued("kimi-acp-1", 0)
	if got := c.chat.statusLine; got != "working" {
		t.Fatalf("drained status line = %q", got)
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
	if got := row(0); got != "agent: Commands" {
		t.Fatalf("heading row = %q", got)
	}
	if got := row(1); got != "• /help — show" {
		t.Fatalf("command row 1 = %q, want %q", got, "• /help — show")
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
	// Hanging indent aligns wrapped list continuation under "/help".
	if got := g.At(x+5, y+2).Ch; got != 'h' {
		t.Fatalf("wrapped list continuation not aligned at x+5: ch=%q", got)
	}
}

func TestChatHighlightsFencedCode(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.Resize(100, 30)
	msg := strings.Join([]string{
		"agent: ```go",
		"func main() {",
		"\ts := \"text\" // note",
		"}",
		"```",
		"```python",
		"def answer():",
		"\treturn 42",
		"```",
		"```unknown",
		"plain text",
		"```",
	}, "\n")
	c.ShowChat("acp-1", "agent", []string{msg}, false, "ready")

	var g ui.Grid
	c.Render(&g)
	index := c.terminalIndex("acp-1")
	x, y, w, h := c.terminalRect(index)
	syntaxStyle := func(kind syntax.Kind) ui.Style {
		st := c.theme.Syntax[kind]
		st.Bg = c.theme.ChatCode.Bg
		return st
	}
	for _, tc := range []struct {
		text string
		want ui.Style
	}{
		{text: "func", want: syntaxStyle(syntax.Keyword)},
		{text: "main", want: syntaxStyle(syntax.Function)},
		{text: "\"text\"", want: syntaxStyle(syntax.String)},
		{text: "// note", want: syntaxStyle(syntax.Comment)},
		{text: "def", want: syntaxStyle(syntax.Keyword)},
		{text: "return", want: syntaxStyle(syntax.Keyword)},
		{text: "42", want: syntaxStyle(syntax.Number)},
		{text: "plain text", want: c.theme.ChatCode},
	} {
		cx, cy := findInRect(t, &g, x, y, w, h, tc.text)
		if got := g.At(cx, cy).Style; got != tc.want {
			t.Errorf("%q style = %+v, want %+v", tc.text, got, tc.want)
		}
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

func findInRect(t *testing.T, g *ui.Grid, rx, ry, rw, rh int, needle string) (int, int) {
	t.Helper()
	want := []rune(needle)
	for y := ry; y < ry+rh; y++ {
		for x := rx; x < rx+rw; x++ {
			cx := x
			matched := true
			for _, wr := range want {
				if cx >= rx+rw || g.At(cx, y).Ch != wr {
					matched = false
					break
				}
				cx += max(ui.RuneWidth(wr), 1)
			}
			if matched {
				return x, y
			}
		}
	}
	t.Fatalf("text %q not found in rect (%d,%d,%d,%d):\n%s", needle, rx, ry, rw, rh, gridText(g))
	return -1, -1
}

func TestChatClickableMarkdownAndPlainLinks(t *testing.T) {
	parent := t.TempDir()
	repo := filepath.Join(parent, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "outside.txt"), []byte("secret\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	readmePath := filepath.Join(repo, "README.md")
	if err := os.WriteFile(readmePath, []byte("# Repo\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	helloPath := filepath.Join(repo, "pkg", "hello.go")
	if err := os.WriteFile(helloPath, []byte("package pkg\n\nfunc Hello() {}\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	guidePath := filepath.Join(repo, "docs", "guide.md")
	if err := os.WriteFile(guidePath, []byte("# Guide\n"), 0o640); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default().Editor
	cfg.ToolStrip = false
	c, err := New(cfg, readmePath)
	if err != nil {
		t.Fatal(err)
	}
	c.Resize(90, 24)

	fileURL := "file://" + filepath.ToSlash(helloPath) + "#L2"
	c.ShowChat("acp-1", "agent", []string{
		"agent: See [Release](https://example.com/a_(b)) and <https://go.dev>.",
		"agent: Plain https://example.org/very/long/path/docs. end",
		"agent: Repo [`hello.go`](pkg/hello.go#L3) and [Guide](docs/guide.md)",
		"agent: File " + fileURL,
		"agent: Bad [Outside](../../outside.txt)",
	}, false, "ready")

	var g ui.Grid
	c.Render(&g)
	index := c.terminalIndex("acp-1")
	tx, ty, tw, th := c.terminalRect(index)

	// Verify Markdown link syntax is hidden and link text is underlined.
	rx, ry := findInRect(t, &g, tx, ty, tw, th, "Release")
	if g.At(rx, ry).Style.Attr&ui.Underline == 0 {
		t.Fatalf("markdown link in chat is not underlined at (%d,%d)", rx, ry)
	}
	if strings.Contains(gridText(&g), "(https://example.com/a_(b))") {
		t.Fatalf("raw markdown link destination leaked into chat:\n%s", gridText(&g))
	}

	click := func(x, y int) {
		c.Mouse(Mouse{X: x, Y: y, Action: Press})
		c.Mouse(Mouse{X: x, Y: y, Action: Release})
	}

	// 1. Click Markdown external link [Release](https://example.com/a_(b)).
	click(rx, ry)
	if u, ok := c.TakeOpenURL(); !ok || u != "https://example.com/a_(b)" {
		t.Fatalf("markdown URL = (%q, %v)", u, ok)
	}

	// 2. Click wrapped plain URL tail ("path/docs") -> opens full URL without trailing '.'.
	px, py := findInRect(t, &g, tx, ty, tw, th, "path/docs")
	if g.At(px, py).Style.Attr&ui.Underline == 0 {
		t.Fatalf("plain wrapped URL is not underlined at (%d,%d)", px, py)
	}
	click(px, py)
	if u, ok := c.TakeOpenURL(); !ok || u != "https://example.org/very/long/path/docs" {
		t.Fatalf("plain wrapped URL = (%q, %v)", u, ok)
	}

	// 3. Drag-selecting across <https://go.dev> selects text without opening the URL.
	gx, gy := findInRect(t, &g, tx, ty, tw, th, "https://go.dev")
	c.Mouse(Mouse{X: gx, Y: gy, Action: Press})
	c.Mouse(Mouse{X: gx + 8, Y: gy, Action: Drag})
	c.Mouse(Mouse{X: gx + 8, Y: gy, Action: Release})
	if u, ok := c.TakeOpenURL(); ok {
		t.Fatalf("drag-selecting a link unexpectedly opened %q", u)
	}
	if sel := c.selectedChatText(); sel != "https://" {
		t.Fatalf("drag selection on link = %q, want %q", sel, "https://")
	}

	// Clicking <https://go.dev> cleanly opens it.
	click(gx, gy)
	if u, ok := c.TakeOpenURL(); !ok || u != "https://go.dev" {
		t.Fatalf("autolink URL = (%q, %v)", u, ok)
	}

	// 4. Click Markdown repo file link [`hello.go`](pkg/hello.go#L3) -> opens file at line 3 and focuses editor.
	hx, hy := findInRect(t, &g, tx, ty, tw, th, "hello.go")
	if g.At(hx, hy).Style.Attr&ui.Underline == 0 {
		t.Fatalf("code-styled repo link is not underlined at (%d,%d)", hx, hy)
	}
	click(hx, hy)
	if c.doc.Path != helloPath {
		t.Fatalf("repo link opened %q, want %q", c.doc.Path, helloPath)
	}
	if c.chatFocused() {
		t.Fatal("opening a repo file from ACP chat should focus the editor")
	}
	if prefix := c.doc.ed.Text().String()[:c.primary().Head]; strings.Count(prefix, "\n") != 2 {
		t.Fatalf("cursor not on 1-based line 3 after #L3 link, prefix=%q", prefix)
	}

	// 5. Click [Guide](docs/guide.md) while editor is focused -> opens docs/guide.md in editor.
	c.Render(&g)
	index = c.terminalIndex("acp-1")
	tx, ty, tw, th = c.terminalRect(index)
	dx, dy := findInRect(t, &g, tx, ty, tw, th, "Guide")
	click(dx, dy)
	if c.doc.Path != guidePath {
		t.Fatalf("Guide link opened %q, want %q", c.doc.Path, guidePath)
	}

	// 6. Click plain file:// URL -> jumps back to pkg/hello.go line 2.
	c.Render(&g)
	index = c.terminalIndex("acp-1")
	tx, ty, tw, th = c.terminalRect(index)
	fx, fy := findInRect(t, &g, tx, ty, tw, th, "hello.go#L2")
	click(fx, fy)
	if c.doc.Path != helloPath {
		t.Fatalf("file:// link opened %q, want %q", c.doc.Path, helloPath)
	}
	if prefix := c.doc.ed.Text().String()[:c.primary().Head]; strings.Count(prefix, "\n") != 1 {
		t.Fatalf("cursor not on 1-based line 2 after file://#L2 link, prefix=%q", prefix)
	}

	// 7. Outside-repo link is rejected.
	c.Render(&g)
	index = c.terminalIndex("acp-1")
	tx, ty, tw, th = c.terminalRect(index)
	ox, oy := findInRect(t, &g, tx, ty, tw, th, "Outside")
	click(ox, oy)
	if msg, isErr := c.Message(); !isErr || !strings.Contains(msg, "outside") {
		t.Fatalf("outside link message = (%q, err=%v), want outside error", msg, isErr)
	}
}

func TestChatLinksRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "agent", []string{
		"agent: See [Docs](https://example.com/docs) and https://example.org/path",
		"agent: Open [`chat.go`](internal/core/chat.go#L10) or <https://go.dev>",
	}, false, "ready")
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(20, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("chat with links allocated %v times per frame", n)
	}
	// Active selection must also stay zero-alloc.
	c.chat.selection = chatSelection{
		start:  chatPosition{line: 0, off: 7},
		end:    chatPosition{line: 1, off: 20},
		active: true,
	}
	if n := testing.AllocsPerRun(20, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("chat with links and active selection allocated %v times per frame", n)
	}
}

func TestChatRichMarkdownFormattingAndTables(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	readmePath := filepath.Join(repo, "README.md")
	if err := os.WriteFile(readmePath, []byte("# Repo\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	targetPath := filepath.Join(repo, "main.go")
	if err := os.WriteFile(targetPath, []byte("package main\n\nfunc main() {}\n"), 0o640); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default().Editor
	cfg.ToolStrip = false
	c, err := New(cfg, readmePath)
	if err != nil {
		t.Fatal(err)
	}
	c.Resize(100, 34)

	msg := strings.Join([]string{
		"agent: ## Overview",
		"Intro with *italic* and _under_ and snake_case_var.",
		"- [x] Finished task",
		"- [ ] Pending task",
		"1. First ordered item",
		"> Quoted line that wraps cleanly across narrow columns",
		"---",
		"| File | Kind |",
		"| :--- | ---: |",
		"| [`main.go`](main.go#L3) | [Docs][d] |",
		"```go",
		"func f() { _ = 2 * 3 }",
		"```",
		"[d]: https://example.com/docs",
	}, "\n")
	c.ShowChat("acp-1", "agent", []string{msg}, false, "ready")

	var g ui.Grid
	c.Render(&g)
	index := c.terminalIndex("acp-1")
	tx, ty, tw, th := c.terminalRect(index)

	var tileBuf strings.Builder
	for y := ty; y < ty+th-1; y++ {
		for x := tx; x < tx+tw; x++ {
			if ch := g.At(x, y).Ch; ch != 0 {
				tileBuf.WriteRune(ch)
			}
		}
		tileBuf.WriteByte('\n')
	}
	got := tileBuf.String()

	for _, want := range []string{
		"agent: Overview",
		"italic", "under", "snake_case_var",
		"☑ Finished task",
		"☐ Pending task",
		"1. First ordered item",
		"│ Quoted",
		"┌", "┬", "┐", "├", "┼", "┤", "└", "┴", "┘",
		"main.go", "Docs",
		"func f() { _ = 2 * 3 }",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("formatted chat missing %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"## Overview", "- [x]", "- [ ]", "*italic*", "_under_", "```go", "[d]:"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("formatted chat leaked raw markdown %q:\n%s", unwanted, got)
		}
	}

	// Verify italic style on "italic" and "under", and code style on code block line.
	ix, iy := findInRect(t, &g, tx, ty, tw, th, "italic")
	if g.At(ix, iy).Style.Attr&ui.Italic == 0 {
		t.Fatalf("italic text missing Italic attr at (%d,%d)", ix, iy)
	}
	ux, uy := findInRect(t, &g, tx, ty, tw, th, "under")
	if g.At(ux, uy).Style.Attr&ui.Italic == 0 {
		t.Fatalf("_under_ text missing Italic attr at (%d,%d)", ux, uy)
	}
	cx, cy := findInRect(t, &g, tx, ty, tw, th, "func f()")
	wantCode := c.theme.Syntax[syntax.Keyword]
	wantCode.Bg = c.theme.ChatCode.Bg
	if g.At(cx, cy).Style != wantCode {
		t.Fatalf("code fence style = %+v, want keyword %+v", g.At(cx, cy).Style, wantCode)
	}

	// Verify reference link inside table cell is clickable -> opens external URL.
	dx, dy := findInRect(t, &g, tx, ty, tw, th, "Docs")
	c.Mouse(Mouse{X: dx, Y: dy, Action: Press})
	c.Mouse(Mouse{X: dx, Y: dy, Action: Release})
	if u, ok := c.TakeOpenURL(); !ok || u != "https://example.com/docs" {
		t.Fatalf("table ref link URL = (%q, %v)", u, ok)
	}

	// Verify repo file link inside table cell is clickable -> opens main.go at line 3.
	mx, my := findInRect(t, &g, tx, ty, tw, th, "main.go")
	c.Mouse(Mouse{X: mx, Y: my, Action: Press})
	c.Mouse(Mouse{X: mx, Y: my, Action: Release})
	if c.doc.Path != targetPath {
		t.Fatalf("table repo link opened %q, want %q", c.doc.Path, targetPath)
	}
	if prefix := c.doc.ed.Text().String()[:c.primary().Head]; strings.Count(prefix, "\n") != 2 {
		t.Fatalf("cursor not on 1-based line 3 after table #L3 link, prefix=%q", prefix)
	}

	// Zero allocations per frame with rich Markdown tables, code blocks, lists and links.
	c.Render(&g)
	if n := testing.AllocsPerRun(20, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("rich markdown chat allocated %v times per frame", n)
	}
}

func TestChatArrowKeysCursorMovementAndEditing(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	lines := make([]string, 30)
	for i := range lines {
		lines[i] = "agent: line"
	}
	c.ShowChat("acp-1", "agent", lines, false, "ready")
	var g ui.Grid
	c.Render(&g)
	index := c.terminalIndex("acp-1")
	tx, ty, _, th := c.terminalRect(index)

	// Left/Right move cursor inside input and insert/delete at cursor.
	keys(c, "hello wrld<Left><Left><Left>")
	cur := c.Render(&g)
	if cur.Shape != ui.CursorBar || cur.X != tx+3+len("hello w") {
		t.Fatalf("cursor after 3x Left = %+v, want Bar at x=%d", cur, tx+3+len("hello w"))
	}
	keys(c, "o")
	if c.chat.input != "hello world" {
		t.Fatalf("input after insert at cursor = %q, want %q", c.chat.input, "hello world")
	}

	// Home / End / Del / BS and PasteText at cursor.
	keys(c, "<Home>say <End><Left><Del>")
	if c.chat.input != "say hello worl" {
		t.Fatalf("input after Home/End/Del = %q, want %q", c.chat.input, "say hello worl")
	}
	keys(c, "<Left><Left><Left><Left>")
	c.PasteText("BIG ")
	if c.chat.input != "say hello BIG worl" {
		t.Fatalf("input after PasteText at cursor = %q", c.chat.input)
	}

	// Unicode rune movement.
	c.chat.input = ""
	keys(c, "привет<Left><Left>!")
	if c.chat.input != "прив!ет" {
		t.Fatalf("unicode input = %q, want %q", c.chat.input, "прив!ет")
	}

	// Multiline Up/Down moves cursor across input lines first, then scrolls transcript at edges.
	c.chat.input = ""
	keys(c, "first line<S-CR>second line")
	cur = c.Render(&g)
	bottomY := ty + th - 2
	if cur.Y != bottomY {
		t.Fatalf("cursor Y on line 2 = %d, want %d", cur.Y, bottomY)
	}
	topBefore := c.chat.top
	keys(c, "<Up>")
	cur = c.Render(&g)
	if cur.Y != bottomY-1 {
		t.Fatalf("cursor Y after Up = %d, want %d", cur.Y, bottomY-1)
	}
	if c.chat.top != topBefore {
		t.Fatalf("Up inside multiline input unexpectedly scrolled transcript: %d -> %d", topBefore, c.chat.top)
	}
	// Editing on line 1 after moving Up.
	keys(c, "!")
	if c.chat.input != "first line!\nsecond line" {
		t.Fatalf("input after Up + edit = %q", c.chat.input)
	}

	// Already on top row of input: Up scrolls transcript up.
	keys(c, "<Up>")
	if c.chat.top >= topBefore || c.chat.follow {
		t.Fatalf("Up at top of input did not scroll transcript: top=%d (was %d), follow=%v", c.chat.top, topBefore, c.chat.follow)
	}

	// Down moves back to line 2 of input.
	keys(c, "<Down>")
	cur = c.Render(&g)
	if cur.Y != bottomY {
		t.Fatalf("cursor Y after Down = %d, want %d", cur.Y, bottomY)
	}

	// Mouse click in input box positions cursor.
	c.Mouse(Mouse{X: tx + 3 + 2, Y: bottomY - 1, Action: Press})
	c.Mouse(Mouse{X: tx + 3 + 2, Y: bottomY - 1, Action: Release})
	keys(c, "X")
	if !strings.HasPrefix(c.chat.input, "fiXrst") {
		t.Fatalf("input after mouse click in input = %q", c.chat.input)
	}
}

func TestChatVimModeToggleEditingAndEscExit(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.Resize(90, 24)
	c.ShowChat("acp-1", "agent", []string{"agent: ready"}, false, "ready")

	keys(c, "one two three")
	// Toggle Vim mode ON with Ctrl-g.
	keys(c, "<C-g>")
	if !c.chat.vim.active {
		t.Fatal("Ctrl-g did not enable Vim mode in ACP chat")
	}
	var g ui.Grid
	cur := c.Render(&g)
	if cur.Shape != ui.CursorBlock {
		t.Fatalf("cursor shape in Vim Normal = %v, want CursorBlock", cur.Shape)
	}
	if !strings.Contains(gridText(&g), "VIM NORMAL") {
		t.Fatalf("status bar missing VIM NORMAL:\n%s", gridText(&g))
	}

	// Vim motion + operator: jump to start, next word, change word.
	keys(c, "0wciw")
	cur = c.Render(&g)
	if cur.Shape != ui.CursorBar {
		t.Fatalf("cursor shape in Vim Insert = %v, want CursorBar", cur.Shape)
	}
	if !strings.Contains(gridText(&g), "VIM INSERT") {
		t.Fatalf("status bar missing VIM INSERT:\n%s", gridText(&g))
	}
	keys(c, "TWO<Esc>")
	if !c.chat.vim.active {
		t.Fatal("first Esc from Vim Insert should return to Vim Normal, not exit Vim mode")
	}
	if c.chat.input != "one TWO three" {
		t.Fatalf("input after ciw = %q, want %q", c.chat.input, "one TWO three")
	}

	// Undo / Redo work in Vim mode.
	keys(c, "u")
	if c.chat.input != "one two three" {
		t.Fatalf("input after u = %q, want %q", c.chat.input, "one two three")
	}
	keys(c, "<C-r>")
	if c.chat.input != "one TWO three" {
		t.Fatalf("input after Ctrl-r = %q, want %q", c.chat.input, "one TWO three")
	}

	// Visual mode highlights selection and stays zero-alloc; Esc returns to Vim Normal.
	keys(c, "ve")
	c.Render(&g)
	if !c.chat.vim.hasSel {
		t.Fatal("Visual mode did not mark selection")
	}
	if !strings.Contains(gridText(&g), "VIM VISUAL") {
		t.Fatalf("status bar missing VIM VISUAL:\n%s", gridText(&g))
	}
	if n := testing.AllocsPerRun(20, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("chat in Vim Visual mode allocated %v times per frame", n)
	}
	keys(c, "<Esc>")
	if !c.chat.vim.active || c.chat.vim.hasSel {
		t.Fatalf("Esc from Visual should return to Vim Normal: active=%v hasSel=%v", c.chat.vim.active, c.chat.vim.hasSel)
	}

	// Pending operator cancelled by Esc without leaving Vim mode.
	keys(c, "d<Esc>")
	if !c.chat.vim.active {
		t.Fatal("Esc with pending operator should cancel operator and stay in Vim Normal")
	}

	// Clean Esc from Vim Normal exits Vim mode while keeping the chat open!
	keys(c, "<Esc>")
	if c.chat.vim.active {
		t.Fatal("Esc from Vim Normal did not exit Vim mode")
	}
	if !c.ChatActive() || !c.chatFocused() {
		t.Fatal("exiting Vim mode with Esc should keep chat open and focused")
	}

	// Next Esc (now outside Vim mode) collapses the chat tile as usual.
	keys(c, "<Esc>")
	if c.ChatActive() {
		t.Fatal("Esc outside Vim mode did not collapse chat tile")
	}

	// Reopen chat, click the status bar "Ctrl-g vim" hint, and submit with Enter in Vim Normal.
	c.ShowChat("acp-1", "agent", []string{"agent: ready"}, false, "ready")
	c.chat.input = "send from vim"
	c.Render(&g)
	var vimHint *panelHintHit
	for i := range c.panelHints {
		if c.panelHints[i].action == panelHintChatVim {
			vimHint = &c.panelHints[i]
			break
		}
	}
	if vimHint == nil {
		t.Fatalf("panelHintChatVim not rendered:\n%s", gridText(&g))
	}
	c.Mouse(Mouse{X: vimHint.x + 1, Y: vimHint.y, Action: Press})
	if !c.chat.vim.active {
		t.Fatal("clicking Ctrl-g vim hint did not toggle Vim mode on")
	}
	// Ctrl-g from Vim Insert immediately toggles Vim mode off.
	keys(c, "a!<C-g>")
	if c.chat.vim.active {
		t.Fatal("Ctrl-g from Vim Insert did not toggle Vim mode off")
	}
	// Toggle back on and send prompt with Enter in Vim Normal.
	keys(c, "<C-g><CR>")
	req, ok := c.TakeChatRequest()
	if !ok || req.Kind != ChatPrompt || req.Text != "send from vim!" {
		t.Fatalf("Enter in Vim Normal sent (%+v, %v)", req, ok)
	}
	if c.chat.input != "" || !c.chat.vim.active {
		t.Fatalf("after submit in Vim mode: input=%q vimActive=%v", c.chat.input, c.chat.vim.active)
	}
}

func TestChatUsageAllowedWhileBusyAndInVimMode(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "agent", []string{"agent: working"}, true, "compacting")

	var g ui.Grid
	c.Render(&g)
	if !strings.Contains(gridText(&g), "Compacting") {
		t.Fatalf("expected compacting hint in input:\n%s", gridText(&g))
	}

	// A regular prompt queues as a follow-up while busy; /usage is sent
	// immediately.
	keys(c, "wait<CR>")
	if req, ok := c.TakeChatRequest(); !ok || req.Kind != ChatPrompt || req.ID != "acp-1" || req.Text != "wait" {
		t.Fatalf("regular prompt while busy = (%+v, %v), want ChatPrompt follow-up", req, ok)
	}
	c.chat.input = ""
	keys(c, "/usage<CR>")
	req, ok := c.TakeChatRequest()
	if !ok || req.Kind != ChatUsage || req.ID != "acp-1" {
		t.Fatalf("/usage while busy = (%+v, %v), want ChatUsage", req, ok)
	}
	if !c.chat.busy {
		t.Fatal("/usage should not clear busy state")
	}

	// Also works from Vim mode while busy.
	keys(c, "<C-g>i/usage<Esc><CR>")
	req, ok = c.TakeChatRequest()
	if !ok || req.Kind != ChatUsage || req.ID != "acp-1" {
		t.Fatalf("/usage from Vim mode while busy = (%+v, %v), want ChatUsage", req, ok)
	}
}

func TestChatModelAndEffortCommands(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "agent", []string{"connected"}, false, "")

	keys(c, "/model carbon<CR>")
	req, ok := c.TakeChatRequest()
	if !ok || req.Kind != ChatConfig || req.ID != "acp-1" || req.Text != "/model carbon" {
		t.Fatalf("/model carbon = (%+v, %v), want ChatConfig", req, ok)
	}
	if len(c.chat.lines) != 1 {
		t.Fatalf("ChatConfig should not append local you: line, got %v", c.chat.lines)
	}

	keys(c, "<C-g>i/effort high<Esc><CR>")
	req, ok = c.TakeChatRequest()
	if !ok || req.Kind != ChatConfig || req.Text != "/effort high" {
		t.Fatalf("/effort from Vim mode = (%+v, %v), want ChatConfig", req, ok)
	}

	c.SetChatBusy("acp-1", true, "working")
	keys(c, "<Esc>/model<CR>")
	if _, ok := c.TakeChatRequest(); ok {
		t.Fatal("/model should not fire while busy")
	}

	// /thinking is an alias for /effort when idle.
	c.SetChatBusy("acp-1", false, "")
	c.chat.input = ""
	c.chat.cursor = 0
	keys(c, "/thinking max<CR>")
	req, ok = c.TakeChatRequest()
	if !ok || req.Kind != ChatConfig || req.Text != "/thinking max" {
		t.Fatalf("/thinking max = (%+v, %v), want ChatConfig", req, ok)
	}

	// /steer and /followup are sent immediately even while busy.
	c.SetChatBusy("acp-1", true, "working")
	keys(c, "/steer pivot<CR>")
	req, ok = c.TakeChatRequest()
	if !ok || req.Kind != ChatPrompt || req.Text != "/steer pivot" {
		t.Fatalf("/steer while busy = (%+v, %v), want ChatPrompt", req, ok)
	}
	keys(c, "/followup wrap up<CR>")
	req, ok = c.TakeChatRequest()
	if !ok || req.Kind != ChatPrompt || req.Text != "/followup wrap up" {
		t.Fatalf("/followup while busy = (%+v, %v), want ChatPrompt", req, ok)
	}
}
