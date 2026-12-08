package core

import (
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func TestDebugBreakpointsAndPause(t *testing.T) {
	c, path := newCore(t, "package main\n\nfunc main() {\n\tx := 42\n\t_ = x\n}\n")
	c.Resize(60, 24)
	keys(c, "jj")
	c.ToggleBreakpoint()
	if !c.breakpointAt(2) {
		t.Fatalf("breakpoint not at line 3: %+v", c.debug.breakpoints)
	}
	if _, ok := c.TakeDebugRequest(); ok {
		t.Fatal("an idle breakpoint toggle queued a debugger request")
	}

	c.SetDebugPaused(DebugSnapshot{
		Reason: "breakpoint", ThreadID: 1, FrameID: 11,
		Frames: []DebugFrame{
			{ID: 11, Name: "main.main", Path: path, Line: 3, Column: 2},
			{ID: 12, Name: "runtime.main", Path: path, Line: 1, Column: 1},
		},
		Scopes: []DebugScope{{Name: "Locals", Reference: 21}},
		Variables: map[int][]DebugVariable{
			21: {
				{Name: "x", Value: "42", Type: "int"},
				{Name: "s", Value: `"hi"`},
			},
		},
	})
	if c.debug.state != DebugPaused || !c.debugOpen() || c.debug.frameID != 11 {
		t.Fatalf("state %+v", c.debug)
	}
	if c.debug.stopPath != path || c.debug.stopLine != 3 {
		t.Fatalf("stop %q:%d", c.debug.stopPath, c.debug.stopLine)
	}
	text, _ := rows(c)
	joined := strings.Join(text, "\n")
	for _, want := range []string{"DEBUG · paused", "Frames", "main.main", "Locals", "x = 42"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("frame does not contain %q:\n%s", want, joined)
		}
	}
	if !strings.Contains(text[2], "▶") && !strings.Contains(text[2], "●") {
		t.Fatalf("gutter does not show the stop line: %q", text[2])
	}

	c.SetDebugExpanded(21, false)
	text, _ = rows(c)
	if strings.Contains(strings.Join(text, "\n"), "x = 42") {
		t.Fatal("collapsed scope still shows variables")
	}
	c.SetDebugExpanded(21, true)

	info := c.DebugInfo()
	if info.State != DebugPaused || info.ThreadID != 1 || len(info.Frames) != 2 {
		t.Fatalf("info %+v", info)
	}
	info.Frames[0].Name = "changed"
	if c.debug.frames[0].Name != "main.main" {
		t.Fatal("DebugInfo shares the frame slice with the core")
	}
	if len(info.Breakpoints) != 1 || info.Breakpoints[0].Path != path || info.Breakpoints[0].Line != 3 {
		t.Fatalf("breakpoints %+v", info.Breakpoints)
	}

	c.DebugRunning()
	if c.debug.state != DebugRunning || len(c.debug.frames) != 0 {
		t.Fatalf("running state %+v", c.debug)
	}
	c.DebugTerminated("exited")
	if c.debug.state != DebugTerminated {
		t.Fatalf("terminated state %q", c.debug.state)
	}
}

func TestDebugRequests(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	if err := c.StartDebug("./cmd/app"); err != nil {
		t.Fatal(err)
	}
	req, ok := c.TakeDebugRequest()
	if !ok || req.Kind != DebugStart || req.Program != "./cmd/app" || req.Path == "" {
		t.Fatalf("start request %+v, %v", req, ok)
	}
	c.DebugRunning()
	if err := c.PauseDebug(); err != nil {
		t.Fatal(err)
	}
	if req, ok := c.TakeDebugRequest(); !ok || req.Kind != DebugPause {
		t.Fatalf("pause request %+v", req)
	}
	c.SetDebugPaused(DebugSnapshot{Reason: "pause", ThreadID: 3, FrameID: 31, Frames: []DebugFrame{{ID: 31, Name: "main", Line: 1}}})
	if err := c.StepDebug("over"); err != nil {
		t.Fatal(err)
	}
	if req, ok := c.TakeDebugRequest(); !ok || req.Kind != DebugStepOver {
		t.Fatalf("step request %+v", req)
	}
	if err := c.StepDebug("sideways"); err == nil {
		t.Fatal("unknown step accepted")
	}
	reply, err := c.QueueDebugEvaluate("x + 1")
	if err != nil {
		t.Fatal(err)
	}
	req, ok = c.TakeDebugRequest()
	if !ok || req.Kind != DebugEvaluate || req.Expr != "x + 1" || req.Reply == nil {
		t.Fatalf("evaluate request %+v", req)
	}
	req.Reply <- DebugReply{Value: "43"}
	if got := <-reply; got.Value != "43" {
		t.Fatalf("reply %+v", got)
	}
	if err := c.ContinueDebug(); err != nil {
		t.Fatal(err)
	}
	if req, ok := c.TakeDebugRequest(); !ok || req.Kind != DebugContinue {
		t.Fatalf("continue request %+v", req)
	}
	c.DebugRunning()
	if err := c.StopDebug(); err != nil {
		t.Fatal(err)
	}
	if req, ok := c.TakeDebugRequest(); !ok || req.Kind != DebugStop {
		t.Fatalf("stop request %+v", req)
	}
}

func TestDebugCommandsAndBreakCommand(t *testing.T) {
	c, path := newCore(t, "package main\n\nfunc main() {}\n")
	keys(c, ":break 2<CR>")
	if !c.breakpointAt(1) {
		t.Fatalf("break 2 not set: %+v", c.debug.breakpoints)
	}
	keys(c, ":break delete 2<CR>")
	if c.breakpointAt(1) {
		t.Fatal("break delete did not remove the breakpoint")
	}
	keys(c, ":break<CR>")
	if !c.breakpointAt(0) {
		t.Fatal(":break did not toggle the cursor line")
	}
	keys(c, ":debug start<CR>")
	if c.debug.state != DebugStarting {
		t.Fatalf("state %q", c.debug.state)
	}
	req, ok := c.TakeDebugRequest()
	if !ok || req.Kind != DebugStart || len(req.Breakpoints[path]) != 1 {
		t.Fatalf("start request %+v", req)
	}
	keys(c, ":debug breakpoints<CR>")
	if msg, _ := c.Message(); !strings.Contains(msg, "main.go:1") {
		t.Fatalf("breakpoints message %q", msg)
	}
	keys(c, ":debug stop<CR>")
	if req, ok := c.TakeDebugRequest(); !ok || req.Kind != DebugStop {
		t.Fatalf("stop request %+v", req)
	}
}

func TestDebugRenderDoesNotAllocate(t *testing.T) {
	c, path := newCore(t, "package main\n\nfunc main() {\n\tx := 42\n}\n")
	c.SetDebugPaused(DebugSnapshot{
		Reason: "breakpoint", ThreadID: 1, FrameID: 1,
		Frames: []DebugFrame{{ID: 1, Name: "main.main", Path: path, Line: 3, Column: 2}},
		Scopes: []DebugScope{{Name: "Locals", Reference: 10}},
		Variables: map[int][]DebugVariable{
			10: {{Name: "x", Value: "42", Type: "int"}},
		},
	})
	c.FocusTerminal(debugPanelID)
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("%v allocations per frame with the debug panel", n)
	}
}

func TestDebugKeys(t *testing.T) {
	c, _ := newCore(t, "package main\n\nfunc main() {}\n")
	c.Key("<F9>")
	if !c.breakpointAt(0) {
		t.Fatal("F9 did not set a breakpoint")
	}
	c.Key("<F5>")
	if req, ok := c.TakeDebugRequest(); !ok || req.Kind != DebugStart {
		t.Fatalf("F5 request %+v, %v", req, ok)
	}
	c.SetDebugPaused(DebugSnapshot{Reason: "step", ThreadID: 1, FrameID: 7, Frames: []DebugFrame{{ID: 7, Name: "main", Line: 1}}})
	c.Key("<F10>")
	if req, ok := c.TakeDebugRequest(); !ok || req.Kind != DebugStepOver {
		t.Fatalf("F10 request %+v, %v", req, ok)
	}
	c.Key("<F11>")
	if req, ok := c.TakeDebugRequest(); !ok || req.Kind != DebugStepInto {
		t.Fatalf("F11 request %+v, %v", req, ok)
	}
	c.Key("<S-F11>")
	if req, ok := c.TakeDebugRequest(); !ok || req.Kind != DebugStepOut {
		t.Fatalf("S-F11 request %+v, %v", req, ok)
	}
	c.Key("<S-F5>")
	if req, ok := c.TakeDebugRequest(); !ok || req.Kind != DebugStop {
		t.Fatalf("S-F5 request %+v, %v", req, ok)
	}
	keys(c, " b")
	if !c.debugOpen() || !c.debugFocused() {
		t.Fatal("Space b did not focus the debug panel")
	}
	c.Key("q")
	if c.debugOpen() {
		t.Fatal("q did not hide the debug panel")
	}
}

func TestTileCommandOpensAndClosesDebug(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	keys(c, ":tile debug<CR>")
	if !c.debugOpen() || !c.debugFocused() {
		t.Fatal(":tile debug did not open the debug tile")
	}
	c.FocusEditor()
	keys(c, ":tile close debug<CR>")
	if c.debugOpen() {
		t.Fatal(":tile close debug did not close the tile")
	}
}

func TestDebugCollapsedChipReopens(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.showDebugPanel(true)
	c.FocusEditor()
	c.collapseTerminal(debugPanelID)
	var g ui.Grid
	c.Render(&g)
	if len(c.collapsedHits) != 1 || c.collapsedHits[0].id != debugPanelID {
		t.Fatalf("collapsed hits = %#v", c.collapsedHits)
	}
	hit := c.collapsedHits[0]
	c.Mouse(Mouse{X: hit.start, Y: c.h - 2, Action: Press})
	if !c.debugOpen() || !c.debugFocused() {
		t.Fatal("clicking the collapsed debug chip did not reopen it")
	}
}
