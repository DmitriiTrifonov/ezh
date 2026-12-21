package client

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
	"github.com/DmitriiTrifonov/ezh/internal/server"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

func TestKeyName(t *testing.T) {
	for _, tc := range []struct {
		ev   *tcell.EventKey
		want string
	}{
		{tcell.NewEventKey(tcell.KeyRune, 'x', 0), "x"},
		{tcell.NewEventKey(tcell.KeyRune, 'ж', 0), "ж"},
		{tcell.NewEventKey(tcell.KeyRune, ' ', 0), " "},
		{tcell.NewEventKey(tcell.KeyRune, ';', tcell.ModAlt), "<A-;>"},
		{tcell.NewEventKey(tcell.KeyRune, 0x12, 0), "<C-r>"}, // raw control code
		{tcell.NewEventKey(tcell.KeyCtrlS, 0, tcell.ModCtrl), "<C-s>"},
		{tcell.NewEventKey(tcell.KeyRune, 'r', tcell.ModCtrl), "<C-r>"},
		{tcell.NewEventKey(tcell.KeyEsc, 0, 0), "<Esc>"},
		{tcell.NewEventKey(tcell.KeyEnter, 0, 0), "<CR>"},
		{tcell.NewEventKey(tcell.KeyCtrlJ, 0, tcell.ModCtrl), "<C-j>"},
		{tcell.NewEventKey(tcell.KeyLF, 0, 0), "<C-j>"},
		{tcell.NewEventKey(tcell.KeyBackspace2, 0, 0), "<BS>"},
		{tcell.NewEventKey(tcell.KeyBackspace, 0, 0), "<BS>"},
		{tcell.NewEventKey(tcell.KeyTab, 0, 0), "<Tab>"},
		{tcell.NewEventKey(tcell.KeyLeft, 0, 0), "<Left>"},
		{tcell.NewEventKey(tcell.KeyPgDn, 0, 0), "<PgDn>"},
		{tcell.NewEventKey(tcell.KeyPgUp, 0, tcell.ModShift), "<S-PgUp>"},
		{tcell.NewEventKey(tcell.KeyPgDn, 0, tcell.ModShift), "<S-PgDn>"},
		{tcell.NewEventKey(tcell.KeyF5, 0, 0), "<F5>"},
		{tcell.NewEventKey(tcell.KeyF5, 0, tcell.ModShift), "<S-F5>"},
		{tcell.NewEventKey(tcell.KeyF9, 0, 0), "<F9>"},
		{tcell.NewEventKey(tcell.KeyF10, 0, 0), "<F10>"},
		{tcell.NewEventKey(tcell.KeyF11, 0, 0), "<F11>"},
		{tcell.NewEventKey(tcell.KeyF11, 0, tcell.ModShift), "<S-F11>"},
		{tcell.NewEventKey(tcell.KeyF1, 0, 0), "<F1>"},
		{tcell.NewEventKey(tcell.KeyCtrlSpace, 0, 0), "<C-Space>"},
		{tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModAlt), "<A-CR>"},
		{tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModShift), "<S-CR>"},
		// Ghostty with a Russian layout sends the Cyrillic codepoint with
		// ModCtrl instead of a control byte.
		{tcell.NewEventKey(tcell.KeyRune, 'й', tcell.ModCtrl), "<C-q>"},
		{tcell.NewEventKey(tcell.KeyRune, 'в', tcell.ModCtrl), "<C-d>"},
		{tcell.NewEventKey(tcell.KeyRune, 'Й', tcell.ModCtrl), "<C-q>"},
		{tcell.NewEventKey(tcell.KeyRune, '.', tcell.ModCtrl), "."},
	} {
		if got := keyName(tc.ev); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.ev.Name(), got, tc.want)
		}
	}
}

func TestPlatformClipboardKey(t *testing.T) {
	for _, tc := range []struct {
		goos string
		r    rune
		mod  tcell.ModMask
		want string
	}{
		{"darwin", 'c', tcell.ModMeta, "<C-c>"},
		{"darwin", 'v', tcell.ModMeta, "<Paste>"},
		{"darwin", 'v', tcell.ModCtrl | tcell.ModShift, ""},
		{"linux", 'C', tcell.ModCtrl | tcell.ModShift, "<C-c>"},
		{"linux", 'V', tcell.ModCtrl | tcell.ModShift, "<Paste>"},
		{"linux", 'v', tcell.ModMeta, ""},
	} {
		ev := tcell.NewEventKey(tcell.KeyRune, tc.r, tc.mod)
		if got := platformClipboardKey(ev, tc.goos); got != tc.want {
			t.Errorf("%s %c %+v: got %q, want %q", tc.goos, tc.r, tc.mod, got, tc.want)
		}
	}
}

func clipboardModifier() tcell.ModMask {
	if runtime.GOOS == "darwin" {
		return tcell.ModMeta
	}
	return tcell.ModCtrl | tcell.ModShift
}

func TestSystemClipboardCopyAndPaste(t *testing.T) {
	s := start(t, "copy me\n")
	injectKeys(s.scr, "v")
	s.scr.InjectKey(tcell.KeyRight, 0, 0)
	s.scr.InjectKey(tcell.KeyRight, 0, 0)
	s.scr.InjectKey(tcell.KeyRight, 0, 0)
	s.scr.InjectKey(tcell.KeyRune, 'c', clipboardModifier())
	deadline := time.Now().Add(3 * time.Second)
	for string(s.scr.GetClipboardData()) != "copy" {
		if time.Now().After(deadline) {
			t.Fatalf("clipboard = %q\n%s", string(s.scr.GetClipboardData()), screenText(s.scr))
		}
		time.Sleep(15 * time.Millisecond)
	}
	s.typeKeys("<Esc>:wq<CR>")
	if err := <-s.done; err != nil {
		t.Fatal(err)
	}

	s = start(t, "")
	s.scr.SetClipboard([]byte("one\ntwo"))
	s.scr.InjectKey(tcell.KeyRune, 'v', clipboardModifier())
	s.typeKeys(":wq<CR>")
	if err := <-s.done; err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != "one\ntwo" {
		t.Fatalf("pasted file = %q", got)
	}
}

func TestMouseTranslate(t *testing.T) {
	var s mouseState
	ev := func(x, y int, b tcell.ButtonMask) *tcell.EventMouse { return tcell.NewEventMouse(x, y, b, 0) }
	steps := []struct {
		ev   *tcell.EventMouse
		want core.MouseAction
		ok   bool
	}{
		{ev(1, 1, tcell.ButtonPrimary), core.Press, true},
		{ev(1, 1, tcell.ButtonPrimary), 0, false}, // no movement
		{ev(2, 1, tcell.ButtonPrimary), core.Drag, true},
		{ev(2, 1, tcell.ButtonNone), core.Release, true},
		{ev(2, 1, tcell.ButtonNone), 0, false},
		{ev(2, 1, tcell.WheelDown), core.WheelDown, true},
		{ev(2, 1, tcell.ButtonSecondary), core.Context, true},
		{ev(2, 1, tcell.ButtonSecondary), 0, false}, // held right button
		{ev(2, 1, tcell.ButtonNone), 0, false},
		{ev(2, 1, tcell.ButtonMiddle), core.Middle, true},
		{ev(2, 1, tcell.ButtonMiddle), 0, false}, // held middle button
	}
	for i, st := range steps {
		m, ok := s.translate(st.ev)
		if ok != st.ok || (ok && m.Action != st.want) {
			t.Errorf("step %d: got %v %v, want %v %v", i, m.Action, ok, st.want, st.ok)
		}
	}
}

// session runs the real client loop on a simulated screen.
type session struct {
	t    *testing.T
	scr  tcell.SimulationScreen
	done chan error
	path string
}

func start(t *testing.T, content string) *session {
	t.Helper()
	path := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := core.New(config.Default().Editor, path)
	if err != nil {
		t.Fatal(err)
	}
	scr := tcell.NewSimulationScreen("UTF-8")
	s := &session{t: t, scr: scr, done: make(chan error, 1), path: path}
	go func() { s.done <- run(scr, c, Options{Mouse: true}) }()
	s.waitFor("NORMAL")
	return s
}

func (s *session) screen() string {
	cells, w, _ := s.scr.GetContents()
	var b strings.Builder
	for i, c := range cells {
		if i > 0 && i%w == 0 {
			b.WriteByte('\n')
		}
		b.WriteString(string(c.Runes))
	}
	return b.String()
}

func (s *session) waitFor(text string) {
	s.t.Helper()
	waitScreen(s.t, s.scr, text)
}

func waitScreen(t *testing.T, scr tcell.SimulationScreen, text string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(screenText(scr), text) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("screen never showed %q:\n%s", text, screenText(scr))
}

func screenText(scr tcell.SimulationScreen) string {
	cells, w, _ := scr.GetContents()
	var b strings.Builder
	for i, c := range cells {
		if i > 0 && i%w == 0 {
			b.WriteByte('\n')
		}
		b.WriteString(string(c.Runes))
	}
	return b.String()
}

// typeKeys injects keys in the keymaps' notation. (InjectKeyBytes loops
// forever on control bytes in tcell v2.13.10, so keys go in one by one.)
func (s *session) typeKeys(keys string) {
	s.t.Helper()
	injectKeys(s.scr, keys)
}

func injectKeys(scr tcell.SimulationScreen, keys string) {
	special := map[string]tcell.Key{"<Esc>": tcell.KeyEsc, "<CR>": tcell.KeyEnter, "<BS>": tcell.KeyBackspace2}
	for _, k := range vim.Keys(keys) {
		if sk, ok := special[k]; ok {
			scr.InjectKey(sk, 0, 0)
			continue
		}
		for _, r := range k {
			scr.InjectKey(tcell.KeyRune, r, 0)
		}
	}
}

func (s *session) wait() {
	s.t.Helper()
	select {
	case err := <-s.done:
		if err != nil {
			s.t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		s.t.Fatalf("editor did not quit:\n%s", s.screen())
	}
}

func TestSessionEditAndSave(t *testing.T) {
	s := start(t, "hello\n")
	s.typeKeys("Aworld<Esc>")
	s.waitFor("helloworld")
	s.typeKeys(":wq<CR>")
	s.wait()
	if b, _ := os.ReadFile(s.path); string(b) != "helloworld\n" {
		t.Fatalf("file %q", b)
	}
}

func TestSessionReloadsExternalChange(t *testing.T) {
	s := start(t, "before\n")
	// An agent rewrites the file the way Claude Code does: new file, rename.
	tmp := s.path + ".tmp"
	os.WriteFile(tmp, []byte("after an agent edit\n"), 0o644)
	if err := os.Rename(tmp, s.path); err != nil {
		t.Fatal(err)
	}
	s.waitFor("after an agent edit")
	s.waitFor("reloaded")
	// The watch survives the rename: a second change is seen too.
	os.WriteFile(s.path, []byte("second change\n"), 0o644)
	s.waitFor("second change")
	s.typeKeys(":q<CR>")
	s.wait()
}

func TestSessionMouse(t *testing.T) {
	s := start(t, "one two three\n")
	s.scr.InjectMouse(4+4+4, 0, tcell.Button1, 0) // tool strip (4) + gutter (4) + "t" of two
	s.scr.InjectMouse(4+4+4, 0, tcell.ButtonNone, 0)
	s.waitFor("1:5")
	s.typeKeys("dw:wq<CR>")
	s.wait()
	if b, _ := os.ReadFile(s.path); string(b) != "one three\n" {
		t.Fatalf("file %q", b)
	}
}

func TestAttachRemote(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(path, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sess, err := server.New(server.Options{
		Paths:  paths,
		Name:   "remote",
		Path:   path,
		Editor: config.Default().Editor,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = sess.Serve(context.Background()); close(done) }()
	defer func() {
		sess.Stop()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("session did not stop")
		}
	}()

	attachOnce := func(scr tcell.SimulationScreen) chan error {
		nc, err := server.WaitDial(paths, "remote", 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- attach(scr, nc, Options{Mouse: true}) }()
		return done
	}

	scr := tcell.NewSimulationScreen("UTF-8")
	attached := attachOnce(scr)
	select {
	case err := <-attached:
		t.Fatalf("attach failed: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	waitScreen(t, scr, "hello")
	injectKeys(scr, "A!<Esc>")
	waitScreen(t, scr, "hello!")
	injectKeys(scr, ":detach<CR>")
	select {
	case err := <-attached:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("client did not detach")
	}

	// Detach keeps the session; a new client sees the unsaved edit.
	scr2 := tcell.NewSimulationScreen("UTF-8")
	attached = attachOnce(scr2)
	waitScreen(t, scr2, "hello!")
	injectKeys(scr2, ":detach<CR>")
	select {
	case err := <-attached:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("second client did not detach")
	}
	if b, _ := os.ReadFile(path); string(b) != "hello\n" {
		t.Fatalf("detach must not save: %q", b)
	}

	scr3 := tcell.NewSimulationScreen("UTF-8")
	attached = attachOnce(scr3)
	waitScreen(t, scr3, "hello!")
	injectKeys(scr3, ":q!<CR>")
	select {
	case err := <-attached:
		if err != nil {
			t.Fatalf("clean quit returned an error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("client did not quit")
	}
}

func TestAttachReturnsRestart(t *testing.T) {
	bin := t.TempDir()
	curl := "#!/bin/sh\nprintf 'echo updated\\n'\n"
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(curl), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(path, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sess, err := server.New(server.Options{Paths: paths, Name: "remote", Path: path, Editor: config.Default().Editor})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = sess.Serve(context.Background()); close(done) }()
	defer func() {
		sess.Stop()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("session did not stop")
		}
	}()

	nc, err := server.WaitDial(paths, "remote", 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	scr := tcell.NewSimulationScreen("UTF-8")
	attached := make(chan error, 1)
	go func() { attached <- attach(scr, nc, Options{}) }()
	waitScreen(t, scr, "hello")
	injectKeys(scr, ":update<CR>")
	waitScreen(t, scr, "Update installed successfully.")
	injectKeys(scr, "<CR>")
	select {
	case err := <-attached:
		if !errors.Is(err, ErrRestart) {
			t.Fatalf("attach returned %v, want ErrRestart", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("client did not leave for restart")
	}
}

// TestAttachDoneClosesClient is the `ezh mergetool` path: another goroutine
// decides that the client has nothing left to show.
func TestAttachDoneClosesClient(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(path, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sess, err := server.New(server.Options{Paths: paths, Name: "done", Path: path, Editor: config.Default().Editor})
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan struct{})
	go func() { _ = sess.Serve(context.Background()); close(served) }()
	defer func() {
		sess.Stop()
		select {
		case <-served:
		case <-time.After(3 * time.Second):
			t.Error("session did not stop")
		}
	}()

	nc, err := server.WaitDial(paths, "done", 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	attached := make(chan error, 1)
	scr := tcell.NewSimulationScreen("UTF-8")
	go func() { attached <- attach(scr, nc, Options{Done: done}) }()
	time.Sleep(500 * time.Millisecond) // let the screen finish initializing
	waitScreen(t, scr, "hello")
	close(done)
	select {
	case err := <-attached:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("client did not close after Done")
	}
	check, err := server.Dial(paths, "done", time.Second)
	if err != nil {
		t.Fatalf("Done stopped the session: %v", err)
	}
	check.Close()
}

// TestAttachDetachesWhenAgentExits is the `ezh agent run` path: the client is
// attached only while its agent lives and must return to the shell when the
// agent exits.
func TestAttachDetachesWhenAgentExits(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(path, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sess, err := server.New(server.Options{
		Paths:  paths,
		Name:   "agentwatch",
		Path:   path,
		Editor: config.Default().Editor,
	})
	if err != nil {
		t.Fatal(err)
	}
	doneSession := make(chan struct{})
	go func() { _ = sess.Serve(context.Background()); close(doneSession) }()
	defer func() {
		sess.Stop()
		select {
		case <-doneSession:
		case <-time.After(3 * time.Second):
			t.Error("session did not stop")
		}
	}()

	nc, err := server.WaitDial(paths, "agentwatch", 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	cli := rpc.NewClient(nc)
	defer cli.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := cli.Call(ctx, proto.MethodInitialize, proto.InitializeParams{Protocol: proto.Version}, nil); err != nil {
		t.Fatal(err)
	}
	var started proto.AgentRunResult
	err = cli.Call(ctx, proto.MethodAgentRun, proto.AgentRunParams{Command: []string{
		"/bin/sh", "-c", `printf 'agent-ready\n'; while :; do sleep 1; done`,
	}}, &started)
	if err != nil {
		t.Fatal(err)
	}

	scr := tcell.NewSimulationScreen("UTF-8")
	nc2, err := server.WaitDial(paths, "agentwatch", 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	attached := make(chan error, 1)
	go func() { attached <- attach(scr, nc2, Options{Agent: started.Agent.ID}) }()
	waitScreen(t, scr, "agent-ready")

	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := cli.Call(ctx, proto.MethodAgentClose, proto.AgentParams{ID: started.Agent.ID}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-attached:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("agent-run client stayed attached:\n%s", screenText(scr))
	}
}

// TestPlayButtonRunAndCopyCommand exercises the full IDEA-style gutter play
// button flow through a real session socket and SimulationScreen:
// right-clicking ▶ copies the terminal command to the clipboard, and
// left-clicking ▶ runs the test and shows PASS in the Tests tool window.
func TestPlayButtonRunAndCopyCommand(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "go.mod"), []byte("module example.com/playdemo\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testPath := filepath.Join(project, "demo_test.go")
	testSrc := "package playdemo\n\nimport \"testing\"\n\nfunc TestHello(t *testing.T) {\n\tt.Log(\"hello from test\")\n}\n"
	if err := os.WriteFile(testPath, []byte(testSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	edCfg := config.Default().Editor
	edCfg.ToolStrip = false
	sess, err := server.New(server.Options{
		Paths:  paths,
		Name:   "playtest",
		Path:   testPath,
		Dir:    project,
		Editor: edCfg,
	})
	if err != nil {
		t.Fatal(err)
	}
	doneSession := make(chan struct{})
	go func() { _ = sess.Serve(context.Background()); close(doneSession) }()
	defer func() {
		sess.Stop()
		select {
		case <-doneSession:
		case <-time.After(5 * time.Second):
			t.Error("session did not stop")
		}
	}()

	nc, err := server.WaitDial(paths, "playtest", 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	scr := tcell.NewSimulationScreen("UTF-8")
	done := make(chan struct{})
	attached := make(chan error, 1)
	go func() { attached <- attach(scr, nc, Options{Mouse: true, Done: done}) }()
	defer func() {
		close(done)
		select {
		case <-attached:
		case <-time.After(3 * time.Second):
		}
	}()

	waitScreen(t, scr, "TestHello")

	// Find the ▶ play button cell on the TestHello row.
	playX, playY := -1, -1
	cells, w, h := scr.GetContents()
	for y := 0; y < h; y++ {
		var row strings.Builder
		for x := 0; x < w; x++ {
			if len(cells[y*w+x].Runes) > 0 {
				row.WriteRune(cells[y*w+x].Runes[0])
			}
		}
		if strings.Contains(row.String(), "func TestHello") {
			for x := 0; x < w; x++ {
				if len(cells[y*w+x].Runes) > 0 && cells[y*w+x].Runes[0] == '▶' {
					playX, playY = x, y
					break
				}
			}
			break
		}
	}
	if playX < 0 {
		t.Fatalf("could not find ▶ play button for TestHello:\n%s", screenText(scr))
	}

	// Right-click ▶ -> dropdown menu with "Copy command for terminal".
	scr.InjectMouse(playX, playY, tcell.ButtonSecondary, 0)
	scr.InjectMouse(playX, playY, tcell.ButtonNone, 0)
	waitScreen(t, scr, "Copy command for terminal")

	// Move down to "Copy command for terminal" and press Enter.
	scr.InjectKey(tcell.KeyDown, 0, 0)
	scr.InjectKey(tcell.KeyEnter, 0, 0)

	wantCmd := "go test -v -run '^TestHello$' ."
	deadline := time.Now().Add(3 * time.Second)
	for string(scr.GetClipboardData()) != wantCmd {
		if time.Now().After(deadline) {
			t.Fatalf("clipboard = %q, want %q\nscreen:\n%s", string(scr.GetClipboardData()), wantCmd, screenText(scr))
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Left-click ▶ -> runs `go test` and shows PASS in the Tests tool window.
	scr.InjectMouse(playX, playY, tcell.ButtonPrimary, 0)
	scr.InjectMouse(playX, playY, tcell.ButtonNone, 0)
	waitScreen(t, scr, "PASS TestHello")
	waitScreen(t, scr, "hello from test")
}

func TestBracketedPasteMultiline(t *testing.T) {
	s := start(t, "\n")

	// Terminals send LF (0x0a) as KeyCtrlJ inside bracketed paste, and CRLF as
	// KeyEnter followed by KeyCtrlJ. Both must produce single line breaks.
	s.scr.PostEventWait(tcell.NewEventPaste(true))
	for _, ev := range []*tcell.EventKey{
		tcell.NewEventKey(tcell.KeyRune, 'a', 0),
		tcell.NewEventKey(tcell.KeyCtrlJ, 0, tcell.ModCtrl),
		tcell.NewEventKey(tcell.KeyRune, 'b', 0),
		tcell.NewEventKey(tcell.KeyEnter, 0, 0),
		tcell.NewEventKey(tcell.KeyCtrlJ, 0, tcell.ModCtrl),
		tcell.NewEventKey(tcell.KeyRune, 'c', 0),
	} {
		s.scr.PostEventWait(ev)
	}
	s.scr.PostEventWait(tcell.NewEventPaste(false))

	s.typeKeys(":wq<CR>")
	if err := <-s.done; err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), "a\nb\nc\n"; got != want {
		t.Fatalf("saved file = %q, want %q", got, want)
	}
}

func TestProjectContextMenuOverSocket(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "go.mod"), []byte("module example.com/projdemo\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mainPath := filepath.Join(project, "main.go")
	if err := os.WriteFile(mainPath, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(project, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	nestedPath := filepath.Join(project, "pkg", "hello.go")
	if err := os.WriteFile(nestedPath, []byte("package pkg\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	edCfg := config.Default().Editor
	edCfg.ToolStrip = false
	sess, err := server.New(server.Options{
		Paths:  paths,
		Name:   "projctx",
		Path:   mainPath,
		Dir:    project,
		Editor: edCfg,
	})
	if err != nil {
		t.Fatal(err)
	}
	doneSession := make(chan struct{})
	go func() { _ = sess.Serve(context.Background()); close(doneSession) }()
	defer func() {
		sess.Stop()
		select {
		case <-doneSession:
		case <-time.After(5 * time.Second):
			t.Error("session did not stop")
		}
	}()

	nc, err := server.WaitDial(paths, "projctx", 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	scr := tcell.NewSimulationScreen("UTF-8")
	done := make(chan struct{})
	attached := make(chan error, 1)
	go func() { attached <- attach(scr, nc, Options{Mouse: true, Done: done}) }()
	defer func() {
		close(done)
		select {
		case <-attached:
		case <-time.After(3 * time.Second):
		}
	}()

	waitScreen(t, scr, "package main")

	// Open the project tile and expand pkg.
	injectKeys(scr, " e")
	waitScreen(t, scr, "PROJECT")
	waitScreen(t, scr, "pkg")

	findRow := func(needle string) (int, int) {
		t.Helper()
		waitScreen(t, scr, needle)
		cells, w, h := scr.GetContents()
		for y := 0; y < h; y++ {
			var row strings.Builder
			for x := 0; x < w; x++ {
				if len(cells[y*w+x].Runes) > 0 {
					row.WriteRune(cells[y*w+x].Runes[0])
				}
			}
			if idx := strings.Index(row.String(), needle); idx >= 0 {
				return idx, y
			}
		}
		t.Fatalf("could not find %q on screen:\n%s", needle, screenText(scr))
		return -1, -1
	}

	// Click pkg to expand it.
	px, py := findRow("▸ pkg")
	scr.InjectMouse(px, py, tcell.ButtonPrimary, 0)
	scr.InjectMouse(px, py, tcell.ButtonNone, 0)
	waitScreen(t, scr, "hello.go")

	// Right-click hello.go -> Copy Relative Path.
	hx, hy := findRow("hello.go")
	scr.InjectMouse(hx, hy, tcell.ButtonSecondary, 0)
	scr.InjectMouse(hx, hy, tcell.ButtonNone, 0)
	waitScreen(t, scr, "Copy Relative Path")
	for range 5 {
		scr.InjectKey(tcell.KeyDown, 0, 0)
	}
	scr.InjectKey(tcell.KeyEnter, 0, 0)

	deadline := time.Now().Add(3 * time.Second)
	for string(scr.GetClipboardData()) != "pkg/hello.go" {
		if time.Now().After(deadline) {
			t.Fatalf("clipboard = %q, want %q\nscreen:\n%s", string(scr.GetClipboardData()), "pkg/hello.go", screenText(scr))
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Right-click hello.go -> Rename… -> rename to world.go via keyboard!
	hx, hy = findRow("hello.go")
	scr.InjectMouse(hx, hy, tcell.ButtonSecondary, 0)
	scr.InjectMouse(hx, hy, tcell.ButtonNone, 0)
	waitScreen(t, scr, "Rename…")
	for range 3 {
		scr.InjectKey(tcell.KeyDown, 0, 0)
	}
	scr.InjectKey(tcell.KeyEnter, 0, 0)
	waitScreen(t, scr, "Rename: hello.go")
	scr.InjectKey(tcell.KeyCtrlU, 0, tcell.ModCtrl)
	injectKeys(scr, "world.go<CR>")
	waitScreen(t, scr, "renamed to pkg/world.go")
	if _, err := os.Stat(filepath.Join(project, "pkg", "world.go")); err != nil {
		t.Fatalf("renamed file missing: %v", err)
	}

	// Right-click pkg -> New File… -> create added.go!
	px, py = findRow("▾ pkg")
	scr.InjectMouse(px, py, tcell.ButtonSecondary, 0)
	scr.InjectMouse(px, py, tcell.ButtonNone, 0)
	waitScreen(t, scr, "New File…")
	scr.InjectKey(tcell.KeyEnter, 0, 0)
	waitScreen(t, scr, "New file: ")
	injectKeys(scr, "added.go<CR>")
	waitScreen(t, scr, "2:added.go")
	if _, err := os.Stat(filepath.Join(project, "pkg", "added.go")); err != nil {
		t.Fatalf("new file missing: %v", err)
	}

	// Right-click world.go -> Delete… -> confirm Delete!
	wx, wy := findRow("world.go")
	scr.InjectMouse(wx, wy, tcell.ButtonSecondary, 0)
	scr.InjectMouse(wx, wy, tcell.ButtonNone, 0)
	waitScreen(t, scr, "Delete…")
	for range 4 {
		scr.InjectKey(tcell.KeyDown, 0, 0)
	}
	scr.InjectKey(tcell.KeyEnter, 0, 0)
	waitScreen(t, scr, "Delete world.go?")
	scr.InjectKey(tcell.KeyUp, 0, 0)
	scr.InjectKey(tcell.KeyEnter, 0, 0)

	deadline = time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(project, "pkg", "world.go")); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("world.go was not deleted\nscreen:\n%s", screenText(scr))
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestPasteInGitBranchTileOverSocket(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = project
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGit("init", "-b", "main")
	mainPath := filepath.Join(project, "main.go")
	if err := os.WriteFile(mainPath, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "main.go")
	runGit("commit", "-m", "initial")

	edCfg := config.Default().Editor
	edCfg.ToolStrip = false
	sess, err := server.New(server.Options{
		Paths:  paths,
		Name:   "gitpaste",
		Path:   mainPath,
		Dir:    project,
		Editor: edCfg,
	})
	if err != nil {
		t.Fatal(err)
	}
	doneSession := make(chan struct{})
	go func() { _ = sess.Serve(context.Background()); close(doneSession) }()
	defer func() {
		sess.Stop()
		select {
		case <-doneSession:
		case <-time.After(5 * time.Second):
			t.Error("session did not stop")
		}
	}()

	nc, err := server.WaitDial(paths, "gitpaste", 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	scr := tcell.NewSimulationScreen("UTF-8")
	done := make(chan struct{})
	attached := make(chan error, 1)
	go func() { attached <- attach(scr, nc, Options{Mouse: true, Done: done}) }()
	defer func() {
		close(done)
		select {
		case <-attached:
		case <-time.After(3 * time.Second):
		}
	}()

	waitScreen(t, scr, "package main")

	// Open the Git tile and press 'n' to open the New Branch inline form.
	injectKeys(scr, " gl")
	waitScreen(t, scr, "+Branch")
	scr.InjectKey(tcell.KeyRune, 'n', 0)
	waitScreen(t, scr, "branch-name")

	// Simulate Cmd+V bracketed paste (with a trailing LF as macOS often sends).
	scr.PostEventWait(tcell.NewEventPaste(true))
	for _, r := range "feat/pasted-branch" {
		scr.PostEventWait(tcell.NewEventKey(tcell.KeyRune, r, 0))
	}
	scr.PostEventWait(tcell.NewEventKey(tcell.KeyCtrlJ, 0, tcell.ModCtrl))
	scr.PostEventWait(tcell.NewEventPaste(false))

	waitScreen(t, scr, "feat/pasted-branch")
	scr.InjectKey(tcell.KeyEnter, 0, 0)
	waitScreen(t, scr, "created branch feat/pasted-branch")

	if got := runGit("branch", "--show-current"); got != "feat/pasted-branch" {
		t.Fatalf("current branch = %q, want %q", got, "feat/pasted-branch")
	}

	scr.InjectKey(tcell.KeyRune, 'n', 0)
	waitScreen(t, scr, "branch-name")
	scr.SetClipboard([]byte("feat/system-clipboard"))
	scr.InjectKey(tcell.KeyRune, 'v', clipboardModifier())
	waitScreen(t, scr, "feat/system-clipboard")
	scr.InjectKey(tcell.KeyEnter, 0, 0)
	waitScreen(t, scr, "created branch feat/system-clipboard")
}

func TestShellScriptPlayButtonOverSocket(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "go.mod"), []byte("module example.com/shplay\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	scriptsDir := filepath.Join(project, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(scriptsDir, "greet.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\necho \"dir=$(basename \"$(pwd)\") args=$*\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	edCfg := config.Default().Editor
	edCfg.ToolStrip = false
	sess, err := server.New(server.Options{
		Paths:  paths,
		Name:   "shplay",
		Path:   scriptPath,
		Dir:    project,
		Editor: edCfg,
	})
	if err != nil {
		t.Fatal(err)
	}
	doneSession := make(chan struct{})
	go func() { _ = sess.Serve(context.Background()); close(doneSession) }()
	defer func() {
		sess.Stop()
		select {
		case <-doneSession:
		case <-time.After(5 * time.Second):
			t.Error("session did not stop")
		}
	}()

	nc, err := server.WaitDial(paths, "shplay", 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	scr := tcell.NewSimulationScreen("UTF-8")
	done := make(chan struct{})
	attached := make(chan error, 1)
	go func() { attached <- attach(scr, nc, Options{Mouse: true, Done: done}) }()
	defer func() {
		close(done)
		select {
		case <-attached:
		case <-time.After(3 * time.Second):
		}
	}()

	waitScreen(t, scr, "#!/bin/sh")
	waitScreen(t, scr, "▶")

	// Find ▶ on the first script line.
	cells, w, h := scr.GetContents()
	playX, playY := -1, -1
	for y := 0; y < h; y++ {
		var row strings.Builder
		for x := 0; x < w; x++ {
			if len(cells[y*w+x].Runes) > 0 {
				row.WriteRune(cells[y*w+x].Runes[0])
			}
		}
		if strings.Contains(row.String(), "#!/bin/sh") {
			for x := 0; x < w; x++ {
				if len(cells[y*w+x].Runes) > 0 && cells[y*w+x].Runes[0] == '▶' {
					playX, playY = x, y
					break
				}
			}
			break
		}
	}
	if playX < 0 {
		t.Fatalf("could not find ▶ play button on line 1:\n%s", screenText(scr))
	}

	// Left-click ▶ -> runs in scripts/ directory by default.
	scr.InjectMouse(playX, playY, tcell.ButtonPrimary, 0)
	scr.InjectMouse(playX, playY, tcell.ButtonNone, 0)
	waitScreen(t, scr, "dir=scripts args=")
	waitScreen(t, scr, "OK greet.sh")

	// Right-click ▶ -> Run from root with arguments…
	scr.InjectMouse(playX, playY, tcell.ButtonSecondary, 0)
	scr.InjectMouse(playX, playY, tcell.ButtonNone, 0)
	waitScreen(t, scr, "from root with arguments")
	for range 3 {
		scr.InjectKey(tcell.KeyDown, 0, 0)
	}
	scr.InjectKey(tcell.KeyEnter, 0, 0)
	waitScreen(t, scr, "Args (greet.sh · root): ")
	injectKeys(scr, `--flag "hi there"<CR>`)
	waitScreen(t, scr, "dir="+filepath.Base(project)+" args=--flag hi there")

	// Run an ad-hoc shell command via `:shell "..."` and verify output.
	injectKeys(scr, `:shell "echo adhoc-one && echo adhoc-two"<CR>`)
	waitScreen(t, scr, "adhoc-one")
	waitScreen(t, scr, "adhoc-two")
}

func TestMarkdownPreviewTableAndLinksOverSocket(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(project, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	targetPath := filepath.Join(project, "pkg", "target.go")
	if err := os.WriteFile(targetPath, []byte("package pkg\n\nconst Marker = \"OPENED_FROM_MD\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	readmePath := filepath.Join(project, "README.md")
	readme := strings.Join([]string{
		"# Project",
		"",
		"| Kind | Link |",
		"| --- | --- |",
		"| Repo | [TargetFile](pkg/target.go) |",
		"| Web | [ExternalDocs](https://example.com/docs) |",
	}, "\n") + "\n"
	if err := os.WriteFile(readmePath, []byte(readme), 0o644); err != nil {
		t.Fatal(err)
	}

	gotURL := make(chan string, 1)
	prevHook := openURLHook
	openURLHook = func(u string) { gotURL <- u }
	defer func() { openURLHook = prevHook }()

	edCfg := config.Default().Editor
	edCfg.ToolStrip = false
	sess, err := server.New(server.Options{
		Paths:  paths,
		Name:   "mdlinks",
		Path:   readmePath,
		Dir:    project,
		Editor: edCfg,
	})
	if err != nil {
		t.Fatal(err)
	}
	doneSession := make(chan struct{})
	go func() { _ = sess.Serve(context.Background()); close(doneSession) }()
	defer func() {
		sess.Stop()
		select {
		case <-doneSession:
		case <-time.After(5 * time.Second):
			t.Error("session did not stop")
		}
	}()

	nc, err := server.WaitDial(paths, "mdlinks", 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	scr := tcell.NewSimulationScreen("UTF-8")
	done := make(chan struct{})
	attached := make(chan error, 1)
	go func() { attached <- attach(scr, nc, Options{Mouse: true, Done: done}) }()
	defer func() {
		close(done)
		select {
		case <-attached:
		case <-time.After(3 * time.Second):
		}
	}()

	waitScreen(t, scr, "# Project")
	injectKeys(scr, " m")
	waitScreen(t, scr, "┌")
	waitScreen(t, scr, "TargetFile")
	waitScreen(t, scr, "ExternalDocs")

	findOnScreen := func(needle string) (int, int) {
		cells, w, h := scr.GetContents()
		for y := 0; y < h; y++ {
			var row strings.Builder
			for x := 0; x < w; x++ {
				if len(cells[y*w+x].Runes) > 0 {
					row.WriteRune(cells[y*w+x].Runes[0])
				} else {
					row.WriteByte(' ')
				}
			}
			if idx := strings.Index(row.String(), needle); idx >= 0 {
				return idx, y
			}
		}
		t.Fatalf("%q not found on screen:\n%s", needle, screenText(scr))
		return -1, -1
	}

	// Click external URL in table -> client receives ui.open_url notification.
	wx, wy := findOnScreen("ExternalDocs")
	scr.InjectMouse(wx, wy, tcell.ButtonPrimary, 0)
	scr.InjectMouse(wx, wy, tcell.ButtonNone, 0)
	select {
	case u := <-gotURL:
		if u != "https://example.com/docs" {
			t.Fatalf("opened URL = %q, want %q", u, "https://example.com/docs")
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for external URL open:\n%s", screenText(scr))
	}

	// Click repo file link in table -> opens pkg/target.go in editor.
	fx, fy := findOnScreen("TargetFile")
	scr.InjectMouse(fx, fy, tcell.ButtonPrimary, 0)
	scr.InjectMouse(fx, fy, tcell.ButtonNone, 0)
	waitScreen(t, scr, "OPENED_FROM_MD")
}
