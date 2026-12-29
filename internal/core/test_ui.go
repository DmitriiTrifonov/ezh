package core

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/task"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// testPanelID is the tile id of the test runner tool window.
const testPanelID = "tests"

// TestAction is what a gutter play click or :test command asks the server to do.
type TestAction uint8

const (
	TestRun TestAction = iota + 1
	TestStop
)

// TestRequest is one pending test execution request drained by the server.
type TestRequest struct {
	Action TestAction
	Path   string
	Case   task.TestCase
	Update bool
}

// TakeTestRequest returns the pending test request, if any.
func (c *Core) TakeTestRequest() (TestRequest, bool) {
	if c.test.req == nil {
		return TestRequest{}, false
	}
	req := *c.test.req
	c.test.req = nil
	return req, true
}

// TakeClipboard returns pending text to place on the client's system clipboard.
func (c *Core) TakeClipboard() (string, bool) {
	if !c.hasClipboard {
		return "", false
	}
	text := c.clipboardReq
	c.clipboardReq = ""
	c.hasClipboard = false
	return text, true
}

func (c *Core) copyToClipboard(text string) {
	if text == "" {
		return
	}
	c.clipboardReq = text
	c.hasClipboard = true
	if c.doc != nil && c.doc.ed != nil {
		c.doc.ed.SetRegister('+', edit.Register{Values: []string{text}})
	}
	c.info("copied: " + text)
}

type testStatus uint8

const (
	testIdle testStatus = iota
	testRunning
	testPassed
	testFailed
)

type testKey struct {
	path string
	name string
}

type testLineKind uint8

const (
	testLineNormal testLineKind = iota
	testLineHeader
	testLinePass
	testLineFail
	testLineDim
)

type testOutputLine struct {
	text string
	kind testLineKind
	file string
	line int
}

const (
	testMenuRun = iota + 1
	testMenuRunArgs
	testMenuRunRoot
	testMenuRunRootArgs
	testMenuCopy
	testMenuCopyRoot
	testMenuStop
)

type scriptArgPrompt struct {
	active  bool
	path    string
	workDir string
	prompt  string
	tc      task.TestCase
}

type testState struct {
	activeRunID string
	running     bool
	exitCode    int
	duration    time.Duration
	currentPath string
	current     task.TestCase
	hasCurrent  bool
	results     map[testKey]testStatus

	lines        []testOutputLine
	selected     int
	top          int
	followBottom bool
	statusText   string

	menuCase  task.TestCase
	menuPath  string
	argPrompt scriptArgPrompt
	lastArgs  map[string]string
	req       *TestRequest
}

// testRoot is the project root used to format relative test commands.
func (c *Core) testRoot() string {
	if c.project.root != "" {
		return c.project.root
	}
	if c.git.root != "" {
		return c.git.root
	}
	if c.doc != nil && c.doc.Path != "" {
		return filepath.Dir(c.doc.Path)
	}
	return ""
}

func (c *Core) syncAllTests() {
	root := c.testRoot()
	for _, t := range c.tabs {
		if t.doc != nil {
			t.doc.syncTests(root)
		}
	}
	if c.doc != nil {
		c.doc.syncTests(root)
	}
}

// testSigns reports whether the active document has any gutter play buttons.
func (c *Core) testSigns() bool {
	return c.doc != nil && len(c.doc.tests) > 0
}

// testGutterCol returns the 0-based column of the play button in the active
// editor pane, matching gutterWidth and renderEditor.
func (c *Core) testGutterCol(s edit.Text) (int, bool) {
	if !c.cfg.LineNumbers || !c.testSigns() {
		return 0, false
	}
	gw := c.gutterWidth(s)
	// The play button sits immediately before the trailing separator/debug cell (gw-1).
	col := gw - 2
	if col < 0 {
		return 0, false
	}
	return col, true
}

// testAtLine returns the test case on 0-based line, using binary search so
// steady-state rendering never allocates.
func (c *Core) testAtLine(line int) (task.TestCase, bool) {
	if c.doc == nil || len(c.doc.tests) == 0 {
		return task.TestCase{}, false
	}
	tests := c.doc.tests
	i := sort.Search(len(tests), func(i int) bool { return tests[i].Line >= line })
	if i < len(tests) && tests[i].Line == line {
		return tests[i], true
	}
	return task.TestCase{}, false
}

// testMark returns the gutter glyph and style for a runnable test on line.
// It runs on the render path and must not allocate.
func (c *Core) testMark(line int) (rune, ui.Style) {
	tc, ok := c.testAtLine(line)
	if !ok {
		return 0, ui.Style{}
	}
	if c.test.results != nil {
		switch c.test.results[testKey{path: c.doc.Path, name: tc.Name}] {
		case testRunning:
			return '▶', c.theme.TestRunning
		case testPassed:
			return '▶', c.theme.TestPass
		case testFailed:
			return '▶', c.theme.TestFail
		}
	}
	return '▶', c.theme.TestRun
}

// testCaseAt maps an editor-pane cell (x relative to active pane, y relative
// to editorArea) to the test whose gutter play button was clicked.
func (c *Core) testCaseAt(x, y int) (task.TestCase, bool) {
	if x < 0 || y < c.tabRows()+c.breadcrumbRows() {
		return task.TestCase{}, false
	}
	row := y - c.tabRows() - c.breadcrumbRows()
	if row >= c.textRows() {
		return task.TestCase{}, false
	}
	s := c.text()
	col, ok := c.testGutterCol(s)
	if !ok || x != col {
		return task.TestCase{}, false
	}
	line, sub, ok := c.visualRowToLine(s, row, c.editorWidth())
	if !ok || sub != 0 {
		return task.TestCase{}, false
	}
	return c.testAtLine(line)
}

// testAtCursor returns the test on the cursor line, or the nearest preceding
// test in the active buffer so :test works anywhere inside a test function.
func (c *Core) testAtCursor() (task.TestCase, bool) {
	if c.doc == nil || len(c.doc.tests) == 0 {
		return task.TestCase{}, false
	}
	line := edit.LineOf(c.text(), c.primary().Head)
	if tc, ok := c.testAtLine(line); ok {
		return tc, true
	}
	var best task.TestCase
	found := false
	for _, tc := range c.doc.tests {
		if tc.Line > line {
			break
		}
		best = tc
		found = true
	}
	if found {
		return best, true
	}
	return c.doc.tests[0], true
}

// openTestContext opens the right-click dropdown menu for a gutter play button
// (or the test output tile).
func (c *Core) openTestContext(tc task.TestCase, path string, x, y int) {
	c.test.menuCase = tc
	c.test.menuPath = path
	runLabel := "▶ Run " + tc.Name
	copyLabel := "Copy command for terminal"
	title := " " + tc.Name + " "
	var items []paletteItem
	items = append(items, paletteItem{label: runLabel, action: testMenuRun})
	if tc.Kind == "script" {
		items = append(items, paletteItem{label: "▶ Run " + tc.Name + " with arguments…", action: testMenuRunArgs})
		root := c.testRoot()
		if root != "" && path != "" && filepath.Clean(root) != filepath.Clean(filepath.Dir(path)) {
			items = append(items,
				paletteItem{label: "▶ Run " + tc.Name + " from project root", action: testMenuRunRoot},
				paletteItem{label: "▶ Run " + tc.Name + " from root with arguments…", action: testMenuRunRootArgs},
			)
		}
		items = append(items, paletteItem{label: copyLabel, action: testMenuCopy})
		if root != "" && path != "" && filepath.Clean(root) != filepath.Clean(filepath.Dir(path)) {
			items = append(items, paletteItem{label: "Copy command (project root)", action: testMenuCopyRoot})
		}
	} else {
		items = append(items, paletteItem{label: copyLabel, action: testMenuCopy})
	}
	if c.test.running {
		stopLabel := "Stop running test"
		if c.test.current.Kind == "script" {
			stopLabel = "Stop running script"
		}
		items = append(items, paletteItem{label: stopLabel, action: testMenuStop})
	}
	width := ui.TextWidth(title)
	for _, it := range items {
		width = max(width, ui.TextWidth(it.label)+2)
	}
	if tc.Shell != "" {
		width = max(width, min(ui.TextWidth("$ "+tc.Shell)+2, 64))
	}
	width = min(max(width, 30), max(c.w-2, 16))
	c.palette = paletteState{
		kind:   paletteTest,
		title:  title,
		detail: "$ " + tc.Shell,
		x:      x,
		y:      y,
		width:  width,
	}
	c.palette.all = append(c.palette.all, items...)
	c.palette.items = append(c.palette.items, c.palette.all...)
}

func (c *Core) shellCaseFor(tc task.TestCase, path, workDir string, extraArgs []string) task.TestCase {
	var src []byte
	if c.doc != nil && c.doc.Path == path && c.doc.buf != nil {
		src = c.doc.buf.Snapshot().Bytes()
	} else if path != "" {
		src, _ = os.ReadFile(path)
	}
	if built, ok := task.ShellScriptCase(path, c.testRoot(), workDir, src, extraArgs); ok {
		return built
	}
	return tc
}

func (c *Core) openScriptArgsPrompt(tc task.TestCase, path, workDir string, fromRoot bool) {
	c.cancelCmd()
	prompt := "Args (" + tc.Name + "): "
	if fromRoot {
		prompt = "Args (" + tc.Name + " · root): "
	}
	c.test.argPrompt = scriptArgPrompt{
		active:  true,
		path:    path,
		workDir: workDir,
		prompt:  prompt,
		tc:      tc,
	}
	c.inCmd = true
	prev := ""
	if c.test.lastArgs != nil {
		prev = c.test.lastArgs[path]
	}
	c.cmd = append(c.cmd[:0], []rune(prev)...)
}

func (c *Core) applyScriptArgsInput(raw string) {
	ap := c.test.argPrompt
	c.test.argPrompt = scriptArgPrompt{}
	if !ap.active {
		return
	}
	args, err := task.SplitShellArgs(raw)
	if err != nil {
		c.fail("args: " + err.Error())
		return
	}
	if c.test.lastArgs == nil {
		c.test.lastArgs = make(map[string]string)
	}
	c.test.lastArgs[ap.path] = strings.TrimSpace(raw)
	tc := c.shellCaseFor(ap.tc, ap.path, ap.workDir, args)
	c.runTestCaseForPath(tc, ap.path)
}

func (c *Core) testContextAction(item paletteItem) {
	tc := c.test.menuCase
	path := c.test.menuPath
	switch item.action {
	case testMenuRun:
		c.runTestCaseForPath(tc, path)
	case testMenuRunArgs:
		c.openScriptArgsPrompt(tc, path, filepath.Dir(path), false)
	case testMenuRunRoot:
		c.runTestCaseForPath(c.shellCaseFor(tc, path, c.testRoot(), nil), path)
	case testMenuRunRootArgs:
		c.openScriptArgsPrompt(tc, path, c.testRoot(), true)
	case testMenuCopy:
		c.copyToClipboard(tc.Shell)
	case testMenuCopyRoot:
		c.copyToClipboard(c.shellCaseFor(tc, path, c.testRoot(), nil).Shell)
	case testMenuStop:
		c.stopTest()
	}
}

func (c *Core) runTestCase(tc task.TestCase) {
	path := ""
	if c.doc != nil {
		path = c.doc.Path
	}
	c.runTestCaseForPath(tc, path)
}

func (c *Core) runTestCaseForPath(tc task.TestCase, path string) {
	if len(tc.Command) == 0 {
		c.fail("test: empty command")
		return
	}
	// Auto-save the active buffer when it belongs to this test and has no conflict,
	// matching IDEA's play button behavior.
	if c.doc != nil && c.doc.Path != "" && c.doc.Path == path && c.doc.Dirty() && !c.doc.conflict {
		if !c.write("", false) {
			return
		}
	}
	if c.test.results == nil {
		c.test.results = make(map[testKey]testStatus)
	}
	c.test.running = true
	c.test.exitCode = 0
	c.test.duration = 0
	c.test.currentPath = path
	c.test.current = tc
	c.test.hasCurrent = true
	c.test.followBottom = true
	c.test.results[testKey{path: path, name: tc.Name}] = testRunning
	prefix := " TESTS · "
	if tc.Kind == "script" {
		prefix = " RUN · "
	}
	c.test.statusText = prefix + "running " + tc.Name + " "
	c.test.lines = []testOutputLine{
		{text: "$ " + tc.Shell, kind: testLineHeader},
		{text: "running…", kind: testLineDim},
	}
	c.test.selected = 0
	c.test.top = 0
	c.ensureTestPanel()
	c.test.req = &TestRequest{Action: TestRun, Path: path, Case: tc}
	c.info("running " + tc.Name + "…")
}

func (c *Core) stopTest() {
	if !c.test.running {
		c.info("no running test")
		return
	}
	c.test.req = &TestRequest{Action: TestStop}
	c.info("stopping test…")
}

// TestStarted records the task run ID assigned by the server.
func (c *Core) TestStarted(runID, path string, tc task.TestCase) {
	c.test.activeRunID = runID
	c.test.running = true
	c.test.currentPath = path
	c.test.current = tc
	c.test.hasCurrent = true
	if c.test.results == nil {
		c.test.results = make(map[testKey]testStatus)
	}
	c.test.results[testKey{path: path, name: tc.Name}] = testRunning
	prefix := " TESTS · "
	if tc.Kind == "script" {
		prefix = " RUN · "
	}
	c.test.statusText = prefix + "running " + tc.Name + " "
	c.ensureTestPanel()
}

// SetTestOutput updates the live output of the active test run.
func (c *Core) SetTestOutput(runID, output string) {
	if runID == "" || runID != c.test.activeRunID {
		return
	}
	c.setTestLines(output, "")
}

// TestFinished installs the final test result and updates gutter status icons.
func (c *Core) TestFinished(runID, path, name string, exitCode int, dur time.Duration, output, errText string) {
	if c.test.results == nil {
		c.test.results = make(map[testKey]testStatus)
	}
	status := testFailed
	if exitCode == 0 && errText == "" {
		status = testPassed
	}
	c.test.results[testKey{path: path, name: name}] = status
	c.updateParsedSubResults(path, output)

	if runID != "" && c.test.activeRunID != "" && runID != c.test.activeRunID {
		return
	}
	c.test.running = false
	c.test.exitCode = exitCode
	c.test.duration = dur
	durStr := formatTestDuration(dur)
	isScript := c.test.hasCurrent && c.test.current.Kind == "script" && c.test.currentPath == path && c.test.current.Name == name
	if status == testPassed {
		if isScript {
			c.test.statusText = fmt.Sprintf(" RUN · OK %s (%s) ", name, durStr)
			c.info(fmt.Sprintf("OK %s (%s)", name, durStr))
		} else {
			c.test.statusText = fmt.Sprintf(" TESTS · PASS %s (%s) ", name, durStr)
			c.info(fmt.Sprintf("PASS %s (%s)", name, durStr))
		}
	} else {
		if exitCode >= 0 {
			if isScript {
				c.test.statusText = fmt.Sprintf(" RUN · FAIL %s (exit %d, %s) ", name, exitCode, durStr)
			} else {
				c.test.statusText = fmt.Sprintf(" TESTS · FAIL %s (exit %d, %s) ", name, exitCode, durStr)
			}
			c.fail(fmt.Sprintf("FAIL %s (exit %d, %s)", name, exitCode, durStr))
		} else {
			if isScript {
				c.test.statusText = fmt.Sprintf(" RUN · STOPPED %s ", name)
			} else {
				c.test.statusText = fmt.Sprintf(" TESTS · STOPPED %s ", name)
			}
			c.info(fmt.Sprintf("stopped %s", name))
		}
	}
	c.setTestLines(output, errText)
}

func (c *Core) setTestLines(output, errText string) {
	baseDir := c.test.current.Dir
	if baseDir == "" {
		baseDir = c.testRoot()
	}
	fileDir := ""
	if c.test.currentPath != "" {
		fileDir = filepath.Dir(c.test.currentPath)
	}
	lines := make([]testOutputLine, 0, 32)
	if c.test.hasCurrent {
		lines = append(lines, testOutputLine{text: "$ " + c.test.current.Shell, kind: testLineHeader})
	}
	if errText != "" {
		lines = append(lines, testOutputLine{text: "error: " + errText, kind: testLineFail})
	}
	trimmed := strings.TrimRight(output, "\r\n")
	if trimmed != "" {
		for _, raw := range strings.Split(trimmed, "\n") {
			line := strings.TrimRight(raw, "\r")
			f, ln := parseTestFileRef(line, baseDir, fileDir)
			lines = append(lines, testOutputLine{
				text: line,
				kind: classifyTestLine(line),
				file: f,
				line: ln,
			})
		}
	} else if c.test.running {
		lines = append(lines, testOutputLine{text: "running…", kind: testLineDim})
	} else if errText == "" {
		lines = append(lines, testOutputLine{text: "(no output)", kind: testLineDim})
	}
	c.test.lines = lines
	if c.test.selected >= len(c.test.lines) {
		c.test.selected = max(len(c.test.lines)-1, 0)
	}
	if c.test.followBottom {
		rows := c.testRows()
		if len(c.test.lines) > rows {
			c.test.top = len(c.test.lines) - rows
		} else {
			c.test.top = 0
		}
	}
}

// updateParsedSubResults reads Go `--- PASS:` / `--- FAIL:` lines so running a
// package or parent test also updates individual test gutter icons in that file.
func (c *Core) updateParsedSubResults(path, output string) {
	if path == "" || output == "" {
		return
	}
	for _, raw := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(trimmed, "--- PASS: "):
			rest := strings.TrimPrefix(trimmed, "--- PASS: ")
			if fields := strings.Fields(rest); len(fields) > 0 {
				c.test.results[testKey{path: path, name: fields[0]}] = testPassed
			}
		case strings.HasPrefix(trimmed, "--- FAIL: "):
			rest := strings.TrimPrefix(trimmed, "--- FAIL: ")
			if fields := strings.Fields(rest); len(fields) > 0 {
				c.test.results[testKey{path: path, name: fields[0]}] = testFailed
			}
		}
	}
}

func classifyTestLine(line string) testLineKind {
	t := strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(t, "--- PASS:"), t == "PASS", strings.HasPrefix(t, "ok "), strings.HasPrefix(t, "ok\t"),
		strings.HasPrefix(t, "test ") && strings.HasSuffix(t, "... ok"),
		strings.Contains(t, " passed"):
		return testLinePass
	case strings.HasPrefix(t, "--- FAIL:"), t == "FAIL", strings.HasPrefix(t, "FAIL\t"), strings.HasPrefix(t, "FAIL "),
		strings.HasPrefix(t, "test ") && strings.HasSuffix(t, "... FAILED"),
		strings.HasPrefix(t, "FAILED "), strings.HasPrefix(t, "error:"):
		return testLineFail
	case strings.HasPrefix(t, "=== RUN"), strings.HasPrefix(t, "=== PAUSE"), strings.HasPrefix(t, "=== CONT"),
		strings.HasPrefix(t, "running "):
		return testLineDim
	default:
		return testLineNormal
	}
}

// parseTestFileRef extracts the first existing `file:line` reference on a test
// output line (such as Go's `core_test.go:42: ...`).
func parseTestFileRef(line, baseDir, fileDir string) (string, int) {
	for _, tok := range strings.Fields(line) {
		tok = strings.Trim(tok, "()[]\"',")
		colon := strings.IndexByte(tok, ':')
		if colon <= 0 || colon+1 >= len(tok) {
			continue
		}
		filePart := tok[:colon]
		if !strings.Contains(filePart, ".") {
			continue
		}
		rest := tok[colon+1:]
		end := 0
		for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
			end++
		}
		if end == 0 {
			continue
		}
		ln, err := strconv.Atoi(rest[:end])
		if err != nil || ln <= 0 {
			continue
		}
		if resolved := resolveTestPath(filePart, baseDir, fileDir); resolved != "" {
			return resolved, ln
		}
	}
	return "", 0
}

func resolveTestPath(candidate, baseDir, fileDir string) string {
	if filepath.IsAbs(candidate) {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		return ""
	}
	for _, dir := range []string{fileDir, baseDir} {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, candidate)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func formatTestDuration(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.2fs", d.Seconds())
}

// --- :test command ---

const testUsage = ":test [run|copy|rerun|stop|list|panel]"

func (c *Core) testCommand(arg string) {
	f := strings.Fields(arg)
	sub := "run"
	if len(f) > 0 {
		sub = f[0]
	}
	switch sub {
	case "run":
		tc, ok := c.testAtCursor()
		if !ok {
			c.fail("no runnable tests in this file")
			return
		}
		c.runTestCase(tc)
	case "copy":
		tc, ok := c.testAtCursor()
		if !ok {
			if c.test.hasCurrent {
				c.copyToClipboard(c.test.current.Shell)
				return
			}
			c.fail("no runnable tests in this file")
			return
		}
		c.copyToClipboard(tc.Shell)
	case "rerun":
		if !c.test.hasCurrent {
			c.fail("no previous test to rerun")
			return
		}
		c.runTestCaseForPath(c.test.current, c.test.currentPath)
	case "stop":
		c.stopTest()
	case "panel", "output":
		c.showTestPanel(true)
	case "list":
		c.openTestList()
	case "help", "?":
		c.info(testUsage)
	default:
		c.fail("usage: " + testUsage)
	}
}

// shellCommand executes an arbitrary POSIX shell command (e.g. `:shell "ls -la"`
// or `:shell echo hi`) in the project root and streams its output into the
// bottom runner tile.
func (c *Core) shellCommand(arg string) {
	cmd := unwrapShellCommand(arg)
	if cmd == "" {
		c.fail("usage: :shell <command>")
		return
	}
	name := cmd
	if runes := []rune(name); len(runes) > 40 {
		name = string(runes[:39]) + "…"
	}
	tc := task.TestCase{
		Name:    name,
		Kind:    "script",
		Command: []string{"sh", "-c", cmd},
		Dir:     c.testRoot(),
		Shell:   cmd,
	}
	c.runTestCaseForPath(tc, "")
}

func (c *Core) updateCommand(arg string) {
	name := "update"
	cmd := "curl -fsSL https://raw.githubusercontent.com/DmitriiTrifonov/ezh/main/install.sh | sh"
	fields := strings.Fields(arg)
	switch {
	case len(fields) == 0:
	case fields[0] == "go" && len(fields) == 1:
		name = "update (go)"
		cmd = "go install github.com/DmitriiTrifonov/ezh/cmd/ezh@latest"
	case fields[0] == "go" && len(fields) == 2:
		tag := fields[1]
		if !isSafeGoTag(tag) {
			c.fail("invalid release tag: " + tag)
			return
		}
		name = "update (go " + tag + ")"
		cmd = "go install github.com/DmitriiTrifonov/ezh/cmd/ezh@" + tag
	default:
		c.fail("usage: :update [go [tag]]")
		return
	}
	tc := task.TestCase{
		Name:    name,
		Kind:    "script",
		Command: []string{"sh", "-c", cmd},
		Dir:     c.testRoot(),
		Shell:   cmd,
	}
	c.runTestCaseForPath(tc, "")
	if c.test.req != nil {
		c.test.req.Update = true
	}
}

func isSafeGoTag(tag string) bool {
	if tag == "" || tag[0] == '-' {
		return false
	}
	for i := 0; i < len(tag); i++ {
		ch := tag[i]
		isAlpha := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
		isDigit := ch >= '0' && ch <= '9'
		if !isAlpha && !isDigit && ch != '.' && ch != '_' && ch != '+' && ch != '-' {
			return false
		}
	}
	return true
}

// unwrapShellCommand strips a single pair of outer matching quotes when the
// whole argument is wrapped (such as `:shell "echo hi && pwd"`), while leaving
// unquoted commands or commands with multiple quoted segments intact.
func unwrapShellCommand(arg string) string {
	s := strings.TrimSpace(arg)
	if len(s) < 2 {
		return s
	}
	q := s[0]
	if (q != '"' && q != '\'') || s[len(s)-1] != q {
		return s
	}
	if q == '\'' {
		if strings.IndexByte(s[1:len(s)-1], '\'') >= 0 {
			return s
		}
		return s[1 : len(s)-1]
	}
	var b strings.Builder
	for i := 1; i < len(s)-1; i++ {
		if s[i] == '\\' && i+1 < len(s)-1 {
			next := s[i+1]
			if next == '"' || next == '\\' {
				b.WriteByte(next)
				i++
				continue
			}
		}
		if s[i] == '"' {
			return s
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func (c *Core) openTestList() {
	if c.doc == nil || len(c.doc.tests) == 0 {
		c.info("no runnable tests in this file")
		return
	}
	c.palette = paletteState{kind: paletteTestList, title: " Tests ", width: 64}
	for i, tc := range c.doc.tests {
		c.palette.all = append(c.palette.all, paletteItem{
			label:  tc.Name,
			detail: tc.Kind,
			line:   tc.Line + 1,
			action: i,
		})
	}
	c.filterPalette()
}

func (c *Core) testListActivate(item paletteItem) {
	if c.doc == nil || item.action < 0 || item.action >= len(c.doc.tests) {
		return
	}
	c.runTestCase(c.doc.tests[item.action])
}

// --- Test tool window (panelTest) ---

func (c *Core) testOpen() bool    { return c.terminalIndex(testPanelID) >= 0 }
func (c *Core) testFocused() bool { return c.terminal.id == testPanelID }

func (c *Core) testStatusLine() string {
	if c.test.statusText != "" {
		return c.test.statusText
	}
	return " TESTS "
}

func (c *Core) testRows() int {
	if index := c.terminalIndex(testPanelID); index >= 0 {
		_, _, _, h := c.terminalRect(index)
		return max(h-1, 1)
	}
	return max(c.h/3-1, 1)
}

func (c *Core) showTestPanel(focus bool) {
	c.showPanel(terminalState{id: testPanelID, title: "Tests", status: c.testStatusLine(), kind: panelTest})
	if !focus {
		c.FocusEditor()
	}
}

func (c *Core) ensureTestPanel() {
	if !c.testOpen() {
		c.showTestPanel(false)
	}
}

func (c *Core) testKey(key string) {
	switch key {
	case "<Esc>", "<F10>":
		c.FocusEditor()
	case "j", "<Down>":
		c.testMove(1)
	case "k", "<Up>":
		c.testMove(-1)
	case "<PgDn>":
		c.testMove(c.testRows())
	case "<PgUp>":
		c.testMove(-c.testRows())
	case "g", "<Home>":
		c.test.selected = 0
		c.test.top = 0
		c.test.followBottom = false
	case "G", "<End>":
		if len(c.test.lines) > 0 {
			c.test.selected = len(c.test.lines) - 1
			rows := c.testRows()
			c.test.top = max(len(c.test.lines)-rows, 0)
			c.test.followBottom = true
		}
	case "<CR>":
		c.testActivateSelected()
	case "r":
		if c.test.hasCurrent {
			c.runTestCaseForPath(c.test.current, c.test.currentPath)
		}
	case "c", "y":
		if c.test.hasCurrent {
			c.copyToClipboard(c.test.current.Shell)
		}
	case "s", "<C-c>":
		c.stopTest()
	case "q":
		c.collapseTerminal(testPanelID)
	}
}

func (c *Core) testMove(delta int) {
	if len(c.test.lines) == 0 {
		return
	}
	c.test.selected = min(max(c.test.selected+delta, 0), len(c.test.lines)-1)
	rows := c.testRows()
	if c.test.selected < c.test.top {
		c.test.top = c.test.selected
	}
	if c.test.selected >= c.test.top+rows {
		c.test.top = c.test.selected - rows + 1
	}
	c.test.followBottom = c.test.top+rows >= len(c.test.lines)
}

func (c *Core) testActivateSelected() {
	if c.test.selected < 0 || c.test.selected >= len(c.test.lines) {
		return
	}
	ln := c.test.lines[c.test.selected]
	if ln.file == "" || ln.line <= 0 {
		return
	}
	if err := c.RevealPath(ln.file, ln.line, 1); err != nil {
		c.fail(err.Error())
		return
	}
	c.FocusEditor()
}

func (c *Core) testTileMouse(panel *terminalState, x, y, w, h int, m Mouse) {
	if m.Action == Press || m.Action == Context {
		c.FocusTerminal(panel.id)
	}
	switch m.Action {
	case WheelUp:
		c.test.top = max(c.test.top-wheelStep, 0)
		c.test.followBottom = false
	case WheelDown:
		rows := max(h-1, 1)
		maxTop := max(len(c.test.lines)-rows, 0)
		c.test.top = min(c.test.top+wheelStep, maxTop)
		c.test.followBottom = c.test.top >= maxTop
	case Press:
		row := m.Y - y
		index := c.test.top + row
		if row >= 0 && row < max(h-1, 0) && index >= 0 && index < len(c.test.lines) {
			c.test.selected = index
			c.testActivateSelected()
		}
	case Context:
		if c.test.hasCurrent {
			c.openTestContext(c.test.current, c.test.currentPath, m.X, m.Y)
		}
	}
}

// renderTestTile draws the test runner output inside the tile content rect.
// It runs on the render path and must not allocate.
func (c *Core) renderTestTile(g *ui.Grid, x, y, w, h int, focused bool) {
	th := &c.theme
	if len(c.test.lines) == 0 {
		g.Text(x+1, y, x+w, "Click ▶ in the gutter or run :test", th.StatusDim)
		return
	}
	for row := 0; row < h; row++ {
		index := c.test.top + row
		if index >= len(c.test.lines) {
			break
		}
		item := &c.test.lines[index]
		st := th.Text
		switch item.kind {
		case testLineHeader, testLineDim:
			st = th.StatusDim
		case testLinePass:
			st = th.TestPass
		case testLineFail:
			st = th.TestFail
		}
		if index == c.test.selected && focused {
			st = th.Selection
			st.Attr |= ui.Reverse
		}
		g.Fill(x, y+row, w, 1, ' ', st)
		g.Text(x+1, y+row, x+w, item.text, st)
	}
}
