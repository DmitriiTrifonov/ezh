package core

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

// DebugState is the lifecycle phase of the DAP session shown in the editor.
type DebugState string

const (
	DebugIdle       DebugState = "idle"
	DebugStarting   DebugState = "starting"
	DebugRunning    DebugState = "running"
	DebugPaused     DebugState = "paused"
	DebugTerminated DebugState = "terminated"
)

// DebugFrame is one stack frame. Line and Column are 1-based, like DAP.
type DebugFrame struct {
	ID     int
	Name   string
	Path   string
	Line   int
	Column int
}

// DebugScope is one variable scope of a frame.
type DebugScope struct {
	Name      string
	Reference int
	Expensive bool
}

// DebugVariable is one value in a scope or a structured value's children.
type DebugVariable struct {
	Name      string
	Value     string
	Type      string
	Reference int
}

// DebugBreakpoint is one line marked in the editor.
type DebugBreakpoint struct {
	Path string
	Line int
}

// DebugSnapshot is everything the session learned when execution stopped.
type DebugSnapshot struct {
	Reason    string
	ThreadID  int
	Frames    []DebugFrame
	FrameID   int
	Scopes    []DebugScope
	Variables map[int][]DebugVariable
}

// DebugInfo is the Core API view of the debugger.
type DebugInfo struct {
	State       DebugState
	Reason      string
	ThreadID    int
	FrameID     int
	Frames      []DebugFrame
	Scopes      []DebugScope
	Variables   map[int][]DebugVariable
	Output      []string
	Breakpoints []DebugBreakpoint
}

// DebugRequestKind is what the editor asks the session-side adapter to do.
type DebugRequestKind uint8

const (
	DebugStart DebugRequestKind = iota + 1
	DebugStop
	DebugContinue
	DebugPause
	DebugStepOver
	DebugStepInto
	DebugStepOut
	DebugSetBreakpoints
	DebugSelectFrame
	DebugExpand
	DebugEvaluate
)

// DebugReply is the result of an evaluate request; the Core API uses it.
type DebugReply struct {
	Value string
	Err   string
}

// DebugRequest is one asynchronous debugger operation. The core records it;
// the session drains it with TakeDebugRequest and never blocks the core
// goroutine on an adapter.
type DebugRequest struct {
	Kind        DebugRequestKind
	Path        string
	Program     string
	Expr        string
	Lines       []int
	Clear       bool
	Breakpoints map[string][]int
	FrameID     int
	Reference   int
	Reply       chan DebugReply
	VarsReply   chan []DebugVariable
}

type debugRowKind uint8

const (
	debugRowFrame debugRowKind = iota + 1
	debugRowScope
	debugRowVariable
	debugRowHeader
)

type debugRow struct {
	kind       debugRowKind
	depth      int
	label      string
	frameID    int
	reference  int
	expandable bool
	expanded   bool
}

type debugState struct {
	state      DebugState
	reason     string
	message    string
	statusText string
	visible    bool
	focused    bool
	width      int

	selected int
	top      int
	rows     []debugRow

	threadID int
	frames   []DebugFrame
	frameID  int
	scopes   []DebugScope
	vars     map[int][]DebugVariable
	expanded map[int]bool

	breakpoints map[string][]int
	stopPath    string
	stopLine    int
	output      []string
	req         *DebugRequest
}

func (c *Core) debugActive() bool {
	switch c.debug.state {
	case DebugStarting, DebugRunning, DebugPaused:
		return true
	}
	return false
}

func (c *Core) debugPaused() bool { return c.debug.state == DebugPaused }

// TakeDebugRequest returns the pending debugger operation, if any.
func (c *Core) TakeDebugRequest() (DebugRequest, bool) {
	if c.debug.req == nil {
		return DebugRequest{}, false
	}
	req := *c.debug.req
	c.debug.req = nil
	return req, true
}

// DebugStarting records that an adapter is being launched.
func (c *Core) DebugStarting(name string) {
	c.debug.state = DebugStarting
	c.debug.statusText = "DBG starting"
	c.debug.reason, c.debug.message = "", ""
	c.debug.threadID, c.debug.frameID = 0, 0
	c.debug.frames = c.debug.frames[:0]
	c.debug.scopes = c.debug.scopes[:0]
	c.debug.vars = nil
	c.debug.expanded = nil
	c.debug.stopPath, c.debug.stopLine = "", 0
	c.debug.output = c.debug.output[:0]
	c.debug.visible = true
	c.debug.focused = false
	c.project.visible = false
	c.project.focused = false
	c.rebuildDebugRows()
	c.info("debug: starting " + name)
}

// DebugRunning records that the debuggee is running.
func (c *Core) DebugRunning() {
	c.debug.state = DebugRunning
	c.debug.statusText = "DBG running"
	c.debug.reason, c.debug.message = "", ""
	c.debug.frames = c.debug.frames[:0]
	c.debug.scopes = c.debug.scopes[:0]
	c.debug.vars = nil
	c.debug.expanded = nil
	c.debug.stopPath, c.debug.stopLine = "", 0
	c.debug.visible = true
	c.rebuildDebugRows()
}

// SetDebugPaused replaces the stack and variables after a stopped event.
func (c *Core) SetDebugPaused(s DebugSnapshot) {
	c.debug.state = DebugPaused
	c.debug.statusText = "DBG paused"
	c.debug.reason = s.Reason
	c.debug.message = ""
	c.debug.threadID = s.ThreadID
	c.debug.frames = append(c.debug.frames[:0], s.Frames...)
	c.debug.frameID = s.FrameID
	c.debug.scopes = append(c.debug.scopes[:0], s.Scopes...)
	c.debug.vars = s.Variables
	c.debug.expanded = make(map[int]bool, len(s.Scopes))
	for _, scope := range s.Scopes {
		c.debug.expanded[scope.Reference] = true
	}
	c.debug.visible = true
	c.debug.stopPath, c.debug.stopLine = "", 0
	for _, frame := range c.debug.frames {
		if frame.ID == s.FrameID {
			c.debug.stopPath, c.debug.stopLine = frame.Path, frame.Line
			break
		}
	}
	c.rebuildDebugRows()
	c.debug.selected = c.debugRowIndex(debugRowFrame, s.FrameID)
	c.debug.top = 0
	c.followDebugSelection()
	if c.debug.stopPath != "" && c.debug.stopLine > 0 {
		if err := c.RevealPath(c.debug.stopPath, c.debug.stopLine, 1); err != nil {
			c.fail(err.Error())
		}
	}
	reason := s.Reason
	if reason == "" {
		reason = "stopped"
	}
	c.debug.statusText = "DBG " + reason
	c.info("debug: paused (" + reason + ")")
}

// SetDebugFrameData replaces the scopes and variables of a selected frame.
func (c *Core) SetDebugFrameData(frameID int, scopes []DebugScope, variables map[int][]DebugVariable) {
	if c.debug.state != DebugPaused {
		return
	}
	c.debug.frameID = frameID
	c.debug.scopes = append(c.debug.scopes[:0], scopes...)
	c.debug.vars = variables
	if c.debug.expanded == nil {
		c.debug.expanded = make(map[int]bool, len(scopes))
	}
	for _, scope := range scopes {
		c.debug.expanded[scope.Reference] = true
	}
	c.rebuildDebugRows()
	c.debug.selected = c.debugRowIndex(debugRowFrame, frameID)
	c.followDebugSelection()
}

// SetDebugChildren replaces the children of an expanded value.
func (c *Core) SetDebugChildren(reference int, variables []DebugVariable) {
	if c.debug.vars == nil {
		c.debug.vars = make(map[int][]DebugVariable)
	}
	c.debug.vars[reference] = variables
	if c.debug.expanded == nil {
		c.debug.expanded = make(map[int]bool)
	}
	c.debug.expanded[reference] = true
	c.rebuildDebugRows()
}

// SetDebugExpanded collapses or marks a value as expanded without children.
func (c *Core) SetDebugExpanded(reference int, expanded bool) {
	if c.debug.expanded == nil {
		c.debug.expanded = make(map[int]bool)
	}
	if !expanded {
		delete(c.debug.expanded, reference)
	} else {
		c.debug.expanded[reference] = true
	}
	c.rebuildDebugRows()
}

// DebugContinued records that execution resumed.
func (c *Core) DebugContinued() {
	c.DebugRunning()
}

// DebugTerminated ends the session but keeps the panel visible with its
// final status.
func (c *Core) DebugTerminated(message string) {
	c.debug.state = DebugTerminated
	c.debug.statusText = "DBG stopped"
	if message != "" {
		c.debug.reason = message
	}
	c.debug.frames = c.debug.frames[:0]
	c.debug.scopes = c.debug.scopes[:0]
	c.debug.vars = nil
	c.debug.expanded = nil
	c.debug.frameID, c.debug.threadID = 0, 0
	c.debug.stopPath, c.debug.stopLine = "", 0
	c.rebuildDebugRows()
	if message == "" {
		message = "debug session ended"
	}
	c.info(message)
}

// DebugFailed ends the session and shows the problem.
func (c *Core) DebugFailed(message string) {
	c.DebugTerminated("")
	c.debug.message = message
	c.fail("debug: " + message)
}

// AppendDebugOutput keeps program output for :debug output.
func (c *Core) AppendDebugOutput(text string) {
	if text == "" {
		return
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	c.debug.output = append(c.debug.output, lines...)
	if len(c.debug.output) > 2000 {
		c.debug.output = append(c.debug.output[:0], c.debug.output[len(c.debug.output)-2000:]...)
	}
}

// DebugInfo returns a deep copy of the debugger state for the Core API.
func (c *Core) DebugInfo() DebugInfo {
	info := DebugInfo{
		State: c.debug.state, Reason: c.debug.reason, ThreadID: c.debug.threadID,
		FrameID: c.debug.frameID,
		Frames:  append([]DebugFrame(nil), c.debug.frames...),
		Scopes:  append([]DebugScope(nil), c.debug.scopes...),
		Output:  append([]string(nil), c.debug.output...),
	}
	if info.State == "" {
		info.State = DebugIdle
	}
	if len(c.debug.vars) > 0 {
		info.Variables = make(map[int][]DebugVariable, len(c.debug.vars))
		for ref, vars := range c.debug.vars {
			info.Variables[ref] = append([]DebugVariable(nil), vars...)
		}
	}
	for path, lines := range c.debug.breakpoints {
		for _, line := range lines {
			info.Breakpoints = append(info.Breakpoints, DebugBreakpoint{Path: path, Line: line})
		}
	}
	sort.Slice(info.Breakpoints, func(i, j int) bool {
		if info.Breakpoints[i].Path != info.Breakpoints[j].Path {
			return info.Breakpoints[i].Path < info.Breakpoints[j].Path
		}
		return info.Breakpoints[i].Line < info.Breakpoints[j].Line
	})
	return info
}

// DebugVariables returns the loaded children of one reference.
func (c *Core) DebugVariables(reference int) []DebugVariable {
	return append([]DebugVariable(nil), c.debug.vars[reference]...)
}

// DebugScopes returns the scopes of the current frame.
func (c *Core) DebugScopes() []DebugScope {
	return append([]DebugScope(nil), c.debug.scopes...)
}

// SetDebugBreakpoints replaces the breakpoints of path. An empty path applies
// to the active buffer. Lines are 1-based; invalid lines are ignored.
func (c *Core) SetDebugBreakpoints(path string, lines []int) error {
	if path == "" {
		path = c.doc.Path
	}
	if path == "" {
		return fmt.Errorf("no buffer to set breakpoints in")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	clean := normalizeLines(lines)
	if c.debug.breakpoints == nil {
		c.debug.breakpoints = make(map[string][]int)
	}
	if len(clean) == 0 {
		delete(c.debug.breakpoints, abs)
	} else {
		c.debug.breakpoints[abs] = clean
	}
	if c.debugActive() {
		c.debug.req = &DebugRequest{
			Kind: DebugSetBreakpoints, Path: abs, Lines: append([]int(nil), clean...),
		}
	}
	return nil
}

// ToggleBreakpoint toggles a breakpoint on the cursor line and reports it.
func (c *Core) ToggleBreakpoint() {
	if c.doc.Path == "" {
		c.fail("save the buffer before setting a breakpoint")
		return
	}
	line := edit.LineOf(c.text(), c.primary().Head) + 1
	lines := append([]int(nil), c.debug.breakpoints[c.doc.Path]...)
	on := true
	for i, candidate := range lines {
		if candidate == line {
			lines = append(lines[:i], lines[i+1:]...)
			on = false
			break
		}
	}
	if on {
		lines = append(lines, line)
	}
	sort.Ints(lines)
	if c.debug.breakpoints == nil {
		c.debug.breakpoints = make(map[string][]int)
	}
	if len(lines) == 0 {
		delete(c.debug.breakpoints, c.doc.Path)
	} else {
		c.debug.breakpoints[c.doc.Path] = lines
	}
	if c.debugActive() {
		c.debug.req = &DebugRequest{
			Kind: DebugSetBreakpoints, Path: c.doc.Path, Lines: append([]int(nil), lines...),
		}
	}
	if on {
		c.info(fmt.Sprintf("breakpoint at %s:%d", filepath.Base(c.doc.Path), line))
	} else {
		c.info(fmt.Sprintf("breakpoint removed at %s:%d", filepath.Base(c.doc.Path), line))
	}
}

func normalizeLines(lines []int) []int {
	out := make([]int, 0, len(lines))
	for _, line := range lines {
		if line > 0 {
			out = append(out, line)
		}
	}
	sort.Ints(out)
	unique := out[:0]
	for _, line := range out {
		if len(unique) == 0 || unique[len(unique)-1] != line {
			unique = append(unique, line)
		}
	}
	return unique
}

func (c *Core) breakpointAt(line int) bool {
	if c.doc.Path == "" {
		return false
	}
	lines := c.debug.breakpoints[c.doc.Path]
	i := sort.SearchInts(lines, line+1)
	return i < len(lines) && lines[i] == line+1
}

func (c *Core) debugMark(line int) (rune, ui.Style) {
	if c.debugPaused() && c.debug.stopPath == c.doc.Path && c.debug.stopLine == line+1 {
		return '▶', c.theme.DiagnosticInfo
	}
	if c.breakpointAt(line) {
		return '●', c.theme.Error
	}
	return 0, ui.Style{}
}

func (c *Core) debugStatusText() string { return c.debug.statusText }

func (c *Core) startDebug(program string) {
	if c.debugActive() {
		if c.debugPaused() {
			c.debugContinue()
		} else {
			c.info("debug: already running")
		}
		return
	}
	if c.doc.Path == "" {
		c.fail("open a file to debug")
		return
	}
	c.debug.state = DebugStarting
	c.debug.statusText = "DBG starting"
	c.debug.output = c.debug.output[:0]
	c.debug.visible = true
	c.debug.focused = false
	c.project.visible = false
	c.project.focused = false
	c.debug.req = &DebugRequest{
		Kind: DebugStart, Path: c.doc.Path, Program: program,
		Breakpoints: c.breakpointsCopy(),
	}
	c.info("debug: starting")
}

func (c *Core) breakpointsCopy() map[string][]int {
	if len(c.debug.breakpoints) == 0 {
		return nil
	}
	out := make(map[string][]int, len(c.debug.breakpoints))
	for path, lines := range c.debug.breakpoints {
		out[path] = append([]int(nil), lines...)
	}
	return out
}

func (c *Core) debugContinue() {
	if !c.debugActive() {
		c.info("debug: not running")
		return
	}
	c.debug.req = &DebugRequest{Kind: DebugContinue}
	c.debug.state = DebugRunning
	c.debug.statusText = "DBG running"
	c.info("debug: continuing")
}

func (c *Core) debugPause() {
	if c.debug.state != DebugRunning {
		c.info("debug: only a running program can be paused")
		return
	}
	c.debug.req = &DebugRequest{Kind: DebugPause}
	c.info("debug: pausing")
}

func (c *Core) debugStep(kind DebugRequestKind) {
	if !c.debugPaused() {
		c.info("debug: the program is not paused")
		return
	}
	req := &DebugRequest{Kind: kind, FrameID: c.debug.frameID}
	switch kind {
	case DebugStepOver:
		c.debug.req = req
		c.info("debug: step over")
	case DebugStepInto:
		c.debug.req = req
		c.info("debug: step into")
	case DebugStepOut:
		c.debug.req = req
		c.info("debug: step out")
	}
}

func (c *Core) debugStop() {
	if !c.debugActive() && c.debug.state != DebugStarting {
		c.info("debug: no session")
		return
	}
	if c.debug.req != nil && c.debug.req.Kind == DebugStop {
		return
	}
	c.debug.req = &DebugRequest{Kind: DebugStop}
	c.info("debug: stopping")
}

func (c *Core) debugSelectFrame(frameID int) {
	if !c.debugPaused() {
		return
	}
	c.debug.req = &DebugRequest{Kind: DebugSelectFrame, FrameID: frameID}
	c.info("debug: loading frame")
}

func (c *Core) debugEvaluate(expr string) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		c.fail("usage: :debug eval <expression>")
		return
	}
	if !c.debugPaused() {
		c.fail("debug: the program is not paused")
		return
	}
	c.debug.req = &DebugRequest{Kind: DebugEvaluate, Expr: expr, FrameID: c.debug.frameID}
	c.info("debug: evaluating " + expr)
}

// StartDebug begins a session for the active buffer. It returns an error
// only for an invalid editor state; the adapter is started asynchronously.
func (c *Core) StartDebug(program string) error {
	if c.doc.Path == "" {
		return fmt.Errorf("open a file to debug")
	}
	if c.debugActive() {
		return fmt.Errorf("debug session is already running")
	}
	c.startDebug(strings.TrimSpace(program))
	return nil
}

// StopDebug ends the current session.
func (c *Core) StopDebug() error {
	if !c.debugActive() && c.debug.state != DebugStarting {
		return fmt.Errorf("no debug session")
	}
	c.debugStop()
	return nil
}

// ContinueDebug resumes a paused program.
func (c *Core) ContinueDebug() error {
	if !c.debugActive() {
		return fmt.Errorf("no debug session")
	}
	if c.debug.state != DebugPaused {
		return fmt.Errorf("the program is not paused")
	}
	c.debugContinue()
	return nil
}

// PauseDebug pauses a running program.
func (c *Core) PauseDebug() error {
	if c.debug.state != DebugRunning {
		return fmt.Errorf("the program is not running")
	}
	c.debugPause()
	return nil
}

// StepDebug executes one step: "over", "into" or "out".
func (c *Core) StepDebug(kind string) error {
	if !c.debugPaused() {
		return fmt.Errorf("the program is not paused")
	}
	switch kind {
	case "over", "next":
		c.debugStep(DebugStepOver)
	case "into", "in", "step":
		c.debugStep(DebugStepInto)
	case "out", "finish":
		c.debugStep(DebugStepOut)
	default:
		return fmt.Errorf("unknown step %q, want over, into or out", kind)
	}
	return nil
}

// SelectDebugFrame loads the scopes and variables of one frame.
func (c *Core) SelectDebugFrame(frameID int) error {
	if !c.debugPaused() {
		return fmt.Errorf("the program is not paused")
	}
	if _, ok := c.debugFrame(frameID); !ok {
		return fmt.Errorf("no stack frame %d", frameID)
	}
	c.debugSelectFrame(frameID)
	return nil
}

// QueueDebugEvaluate asks the adapter to evaluate expr. The session sends
// exactly one reply on the returned channel, or none when the request is
// dropped on shutdown.
func (c *Core) QueueDebugEvaluate(expr string) (<-chan DebugReply, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, fmt.Errorf("empty expression")
	}
	if !c.debugPaused() {
		return nil, fmt.Errorf("the program is not paused")
	}
	reply := make(chan DebugReply, 1)
	c.debug.req = &DebugRequest{
		Kind: DebugEvaluate, Expr: expr, FrameID: c.debug.frameID, Reply: reply,
	}
	return reply, nil
}

// QueueDebugVariables asks the adapter for the children of reference. The
// session sends the result on the returned channel. Already loaded values are
// answered from the editor state without waking the adapter.
func (c *Core) QueueDebugVariables(reference int) (<-chan []DebugVariable, error) {
	if reference <= 0 {
		return nil, fmt.Errorf("invalid variable reference %d", reference)
	}
	if vars, ok := c.debug.vars[reference]; ok && len(vars) > 0 {
		ch := make(chan []DebugVariable, 1)
		ch <- append([]DebugVariable(nil), vars...)
		return ch, nil
	}
	if !c.debugPaused() {
		return nil, fmt.Errorf("the program is not paused")
	}
	reply := make(chan []DebugVariable, 1)
	c.debug.req = &DebugRequest{Kind: DebugExpand, Reference: reference, VarsReply: reply}
	return reply, nil
}

// ShowDebugValue reports an evaluated expression.
func (c *Core) ShowDebugValue(expr, value string) {
	c.info(expr + " = " + value)
}

// debugFramePath maps a canonical adapter path back to the path of an open
// buffer, so gutter marks and reveal work through symlinks (for example /tmp
// on macOS). A file that is not open keeps the adapter's path.
func (c *Core) debugFramePath(path string) string {
	if path == "" {
		return ""
	}
	canonical := path
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		canonical = resolved
	}
	for _, tab := range c.tabs {
		candidate := tab.doc.Path
		if candidate == path {
			return path
		}
		if candidate == "" {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(candidate); err == nil && resolved == canonical {
			return candidate
		}
	}
	return path
}

// debugRowIndex finds the first row of kind with the given frame or
// reference. It returns 0 when no row matches.
func (c *Core) debugRowIndex(kind debugRowKind, id int) int {
	for i, row := range c.debug.rows {
		if row.kind != kind {
			continue
		}
		if kind == debugRowFrame && row.frameID == id {
			return i
		}
		if kind != debugRowFrame && row.reference == id {
			return i
		}
	}
	return 0
}

func (c *Core) rebuildDebugRows() {
	rows := c.debug.rows[:0]
	if len(c.debug.frames) > 0 {
		rows = append(rows, debugRow{kind: debugRowHeader, label: "Frames"})
		for i, frame := range c.debug.frames {
			label := "#" + strconv.Itoa(i) + " " + frame.Name
			if frame.Path != "" {
				label += "  " + filepath.Base(frame.Path) + ":" + strconv.Itoa(frame.Line)
			}
			rows = append(rows, debugRow{kind: debugRowFrame, label: label, frameID: frame.ID})
		}
	}
	if c.debugPaused() {
		rows = append(rows, debugRow{kind: debugRowHeader, label: "Variables"})
		for _, scope := range c.debug.scopes {
			expanded := c.debug.expanded[scope.Reference]
			rows = append(rows, debugRow{
				kind: debugRowScope, label: scope.Name, reference: scope.Reference,
				expandable: true, expanded: expanded,
			})
			if expanded {
				rows = c.appendDebugVariables(rows, scope.Reference, 1, 0)
			}
		}
	}
	c.debug.rows = rows
	if len(rows) == 0 {
		c.debug.selected, c.debug.top = 0, 0
		return
	}
	c.debug.selected = min(max(c.debug.selected, 0), len(rows)-1)
	if c.debug.rows[c.debug.selected].kind == debugRowHeader {
		c.debug.selected = c.debugNextSelectable(c.debug.selected, 1)
	}
	c.debug.top = min(max(c.debug.top, 0), len(rows)-1)
}

func (c *Core) appendDebugVariables(rows []debugRow, reference, depth, level int) []debugRow {
	if level > 8 {
		return rows
	}
	for _, variable := range c.debug.vars[reference] {
		label := variable.Name + " = " + variable.Value
		expandable := variable.Reference != 0
		expanded := expandable && c.debug.expanded[variable.Reference]
		rows = append(rows, debugRow{
			kind: debugRowVariable, depth: depth, label: label, reference: variable.Reference,
			expandable: expandable, expanded: expanded,
		})
		if expanded {
			rows = c.appendDebugVariables(rows, variable.Reference, depth+1, level+1)
		}
	}
	return rows
}

func (c *Core) debugNextSelectable(from, delta int) int {
	if len(c.debug.rows) == 0 {
		return 0
	}
	index := from
	for {
		index += delta
		if index < 0 || index >= len(c.debug.rows) {
			return from
		}
		if c.debug.rows[index].kind != debugRowHeader {
			return index
		}
	}
}

func (c *Core) debugMove(delta int) {
	if len(c.debug.rows) == 0 {
		return
	}
	step := 1
	if delta < 0 {
		step = -1
	}
	index := c.debug.selected
	for n := 0; n < delta*step; n++ {
		next := c.debugNextSelectable(index, step)
		if next == index {
			break
		}
		index = next
	}
	c.debug.selected = index
	c.followDebugSelection()
}

func (c *Core) followDebugSelection() {
	_, _, _, height := c.editorArea()
	rows := max(height-3, 1)
	if c.debug.selected < c.debug.top {
		c.debug.top = c.debug.selected
	}
	if c.debug.selected >= c.debug.top+rows {
		c.debug.top = c.debug.selected - rows + 1
	}
}

func (c *Core) debugActivate() {
	if c.debug.selected < 0 || c.debug.selected >= len(c.debug.rows) {
		return
	}
	row := c.debug.rows[c.debug.selected]
	switch row.kind {
	case debugRowFrame:
		if row.frameID != c.debug.frameID {
			c.debugSelectFrame(row.frameID)
		}
		if frame, ok := c.debugFrame(row.frameID); ok && frame.Path != "" {
			if err := c.RevealPath(frame.Path, frame.Line, frame.Column); err != nil {
				c.fail(err.Error())
			}
		}
	case debugRowScope, debugRowVariable:
		if !row.expandable {
			return
		}
		if row.expanded {
			c.SetDebugExpanded(row.reference, false)
			return
		}
		if _, ok := c.debug.vars[row.reference]; ok {
			c.SetDebugExpanded(row.reference, true)
			return
		}
		c.debug.req = &DebugRequest{Kind: DebugExpand, Reference: row.reference}
		c.info("debug: loading variables")
	}
}

func (c *Core) debugCollapse() {
	if c.debug.selected < 0 || c.debug.selected >= len(c.debug.rows) {
		return
	}
	row := c.debug.rows[c.debug.selected]
	if row.kind != debugRowScope && row.kind != debugRowVariable {
		return
	}
	if row.expanded {
		c.SetDebugExpanded(row.reference, false)
	}
}

func (c *Core) debugFrame(id int) (DebugFrame, bool) {
	for _, frame := range c.debug.frames {
		if frame.ID == id {
			return frame, true
		}
	}
	return DebugFrame{}, false
}

// debugKey handles keys while the debug sidebar is focused.
func (c *Core) debugKey(key string) {
	switch key {
	case "<Esc>", "<F10>":
		c.debug.focused = false
	case "j", "<Down>":
		c.debugMove(1)
	case "k", "<Up>":
		c.debugMove(-1)
	case "<PgDn>":
		c.debugMove(max(c.textRows()-3, 1))
	case "<PgUp>":
		c.debugMove(-max(c.textRows()-3, 1))
	case "<CR>", "l":
		c.debugActivate()
	case "h":
		c.debugCollapse()
	case "r":
		if c.debugPaused() && c.debug.frameID != 0 {
			c.debugSelectFrame(c.debug.frameID)
		}
	case "q", " ":
		c.debug.visible = false
		c.debug.focused = false
	}
}

func (c *Core) toggleDebugPanel() {
	if c.debug.visible && c.debug.focused {
		c.debug.visible = false
		c.debug.focused = false
		return
	}
	if c.debug.visible {
		c.debug.focused = true
		c.project.focused = false
		return
	}
	c.debug.visible = true
	c.debug.focused = true
	c.project.visible = false
	c.project.focused = false
}

func (c *Core) debugCommand(arg string) {
	f := strings.Fields(arg)
	name := ""
	if len(f) > 0 {
		name = f[0]
	}
	switch name {
	case "", "status":
		if !c.debugActive() && c.debug.state != DebugTerminated {
			c.info("debug: no session")
			return
		}
		c.info(c.debugSummary())
	case "start", "launch":
		program := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(arg), name))
		c.startDebug(program)
	case "stop", "quit":
		c.debugStop()
	case "continue", "c", "resume":
		c.debugContinue()
	case "pause", "p":
		c.debugPause()
	case "over", "next":
		c.debugStep(DebugStepOver)
	case "into", "step":
		c.debugStep(DebugStepInto)
	case "out":
		c.debugStep(DebugStepOut)
	case "breakpoints", "breaks":
		c.info(c.breakpointSummary())
	case "output", "console":
		c.openDebugOutput()
	case "eval", "evaluate":
		c.debugEvaluate(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(arg), name)))
	case "panel", "show":
		c.debug.visible = true
		c.debug.focused = true
		c.project.visible = false
		c.project.focused = false
	case "hide":
		c.debug.visible = false
		c.debug.focused = false
	case "restart":
		if c.debugActive() {
			c.fail("debug: stop the session before restarting")
			return
		}
		c.startDebug("")
	default:
		c.fail("usage: :debug [start [program]|stop|continue|pause|over|into|out|breakpoints|output|eval <expr>|panel|hide]")
	}
}

func (c *Core) debugSummary() string {
	parts := []string{"debug: " + string(c.debug.state)}
	if c.debug.reason != "" {
		parts = append(parts, c.debug.reason)
	}
	if c.debug.frameID != 0 {
		if frame, ok := c.debugFrame(c.debug.frameID); ok {
			parts = append(parts, fmt.Sprintf("%s at %s:%d", frame.Name, filepath.Base(frame.Path), frame.Line))
		}
	}
	return strings.Join(parts, " · ")
}

func (c *Core) breakpointSummary() string {
	total := 0
	var b strings.Builder
	for _, path := range sortedKeys(c.debug.breakpoints) {
		for _, line := range c.debug.breakpoints[path] {
			total++
			if b.Len() > 0 {
				b.WriteString(" · ")
			}
			fmt.Fprintf(&b, "%s:%d", filepath.Base(path), line)
		}
	}
	if total == 0 {
		return "no breakpoints"
	}
	return fmt.Sprintf("%d breakpoint(s): %s", total, b.String())
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (c *Core) openDebugOutput() {
	if len(c.debug.output) == 0 {
		c.info("debug: no program output")
		return
	}
	d, _, err := openDoc("")
	if err != nil {
		c.fail(err.Error())
		return
	}
	d.Name = "[debug output]"
	body := strings.Join(c.debug.output, "\n")
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	if err := d.reload([]byte(body)); err != nil {
		c.fail(err.Error())
		return
	}
	d.syncSyntax()
	km, err := vim.New(c.cfg.Keys, d.ed)
	if err != nil {
		c.fail(err.Error())
		return
	}
	c.syncTab()
	c.tabs = append(c.tabs, &tabState{doc: d, km: km, scratch: true})
	c.loadTab(len(c.tabs) - 1)
	c.info("debug output: :q closes")
}

// breakCommand handles :break.
func (c *Core) breakCommand(arg string) {
	f := strings.Fields(arg)
	action := "toggle"
	if len(f) > 0 {
		action = f[0]
	}
	line := 0
	if n, err := strconv.Atoi(action); err == nil && n > 0 {
		line = n
		action = "toggle"
	} else if len(f) > 1 {
		n, err := strconv.Atoi(f[1])
		if err != nil || n <= 0 {
			c.fail("usage: :break [list|clear|add|delete] [line]")
			return
		}
		line = n
	}
	if action == "list" {
		c.info(c.breakpointSummary())
		return
	}
	if action == "clear" {
		c.debug.breakpoints = nil
		if c.debugActive() {
			c.debug.req = &DebugRequest{Kind: DebugSetBreakpoints, Clear: true}
		}
		c.info("all breakpoints cleared")
		return
	}
	if c.doc.Path == "" {
		c.fail("save the buffer before setting a breakpoint")
		return
	}
	if line == 0 {
		line = edit.LineOf(c.text(), c.primary().Head) + 1
	}
	lines := append([]int(nil), c.debug.breakpoints[c.doc.Path]...)
	found := -1
	for i, candidate := range lines {
		if candidate == line {
			found = i
			break
		}
	}
	switch action {
	case "toggle":
		if found >= 0 {
			lines = append(lines[:found], lines[found+1:]...)
		} else {
			lines = append(lines, line)
		}
	case "add":
		if found < 0 {
			lines = append(lines, line)
		}
	case "delete", "remove", "rm":
		if found < 0 {
			c.info("no breakpoint there")
			return
		}
		lines = append(lines[:found], lines[found+1:]...)
	default:
		c.fail("usage: :break [list|clear|add|delete] [line]")
		return
	}
	_ = c.SetDebugBreakpoints(c.doc.Path, lines)
	state := "removed"
	if c.breakpointAt(line - 1) {
		state = "set"
	}
	c.info(fmt.Sprintf("breakpoint %s at %s:%d", state, filepath.Base(c.doc.Path), line))
}
