package server

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func initAgent(t *testing.T, cli *rpc.Client, name string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := cli.Call(ctx, proto.MethodInitialize, proto.InitializeParams{
		Protocol: proto.Version, Client: "mcp", Agent: name,
	}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestAgentPolicyDeniesMethod(t *testing.T) {
	opt, _, _, cleanup := newTestSessionWith(t, "one\n", func(o *Options) {
		o.Agents.Mode = "direct"
		o.Agents.Allow = []string{"buffer.*"}
		o.Agents.Deny = []string{"buffer.edit"}
	})
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initAgent(t, cli, "kimi")

	read := callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := cli.Call(ctx, proto.MethodBufferEdit, proto.BufferEditParams{
		Version: read.Buffer.Version, Start: 0, End: 0, Text: "x",
	}, nil)
	var rerr *rpc.Error
	if !errors.As(err, &rerr) || rerr.Code != proto.CodeDenied {
		t.Fatalf("edit error = %v", err)
	}
	if !strings.Contains(read.Text, "one") {
		t.Fatalf("initial text %q", read.Text)
	}
	read = callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
	if read.Text != "one\n" {
		t.Fatalf("denied edit changed the buffer: %q", read.Text)
	}
}

func TestAgentPolicyAsksHuman(t *testing.T) {
	opt, sess, _, cleanup := newTestSessionWith(t, "one\n", func(o *Options) {
		o.Agents.Allow = []string{"buffer.*"}
		o.Agents.Ask = []string{"buffer.edit"}
	})
	defer cleanup()
	agent := dialSession(t, opt.Paths, opt.Name)
	defer agent.Close()
	initAgent(t, agent, "kimi")

	tui := dialSession(t, opt.Paths, opt.Name)
	defer tui.Close()
	initialize(t, tui)
	frames := attachTUI(t, tui, 100, 14, "")
	read := callT[proto.BufferReadResult](t, agent, proto.MethodBufferRead, proto.BufferReadParams{})

	result := make(chan rpc.Error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := agent.Call(ctx, proto.MethodBufferEdit, proto.BufferEditParams{
			Version: read.Buffer.Version, Start: 0, End: 0, Text: "// yes\n",
		}, nil)
		var rerr *rpc.Error
		if err != nil && errors.As(err, &rerr) {
			result <- *rerr
			return
		}
		result <- rpc.Error{}
	}()
	waitForFrame(t, frames, "Agents waiting (1)")
	notify(t, tui, proto.MethodInputKey, proto.InputKey{Key: "y"})
	select {
	case err := <-result:
		if err.Message != "" {
			t.Fatalf("approved edit failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("approved edit did not return")
	}
	waitForFrame(t, frames, "// yes")
	text, _ := readText(t, sess)
	if text != "// yes\none\n" {
		t.Fatalf("approved text %q", text)
	}
}

func TestChangesetReviewFromEditor(t *testing.T) {
	opt, _, _, cleanup := newTestSessionWith(t, "a\nb\n", nil)
	defer cleanup()
	agent := dialSession(t, opt.Paths, opt.Name)
	defer agent.Close()
	initAgent(t, agent, "kimi")
	read := callT[proto.BufferReadResult](t, agent, proto.MethodBufferRead, proto.BufferReadParams{})
	callT[proto.BufferEditResult](t, agent, proto.MethodBufferEdit, proto.BufferEditParams{
		Version: read.Buffer.Version, Start: 0, End: len(read.Text), Text: "a\nB\n",
	})

	tui := dialSession(t, opt.Paths, opt.Name)
	defer tui.Close()
	initialize(t, tui)
	frames := attachTUI(t, tui, 100, 14, "")
	waitForFrame(t, frames, "hunk 1/1")
	notify(t, tui, proto.MethodInputKey, proto.InputKey{Key: "n"})
	waitForFrame(t, frames, "NORMAL")
	read = callT[proto.BufferReadResult](t, agent, proto.MethodBufferRead, proto.BufferReadParams{})
	if read.Text != "a\nb\n" {
		t.Fatalf("reject did not restore the baseline: %q", read.Text)
	}
}

func TestPTYExternalEditOpensReview(t *testing.T) {
	opt, sess, _, cleanup := newTestSessionWith(t, "a\nb\n", nil)
	defer cleanup()
	started, err := sess.startAgent([]string{"sh", "-c", "sleep 30"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if p, _, ok := sess.agents.Get(started.ID); ok {
			_ = p.Close()
		}
	}()

	tui := dialSession(t, opt.Paths, opt.Name)
	defer tui.Close()
	initialize(t, tui)
	frames := attachTUI(t, tui, 100, 14, "")
	read := callT[proto.BufferReadResult](t, tui, proto.MethodBufferRead, proto.BufferReadParams{})
	if err := os.WriteFile(read.Buffer.Path, []byte("a\nB\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "hunk 1/1")
	notify(t, tui, proto.MethodInputKey, proto.InputKey{Key: "N"})
	waitForFrame(t, frames, "NORMAL")
	data, err := os.ReadFile(read.Buffer.Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "a\nb\n" {
		t.Fatalf("decline did not restore the external edit: %q", data)
	}
}

func TestPTYExternalEditUnopenedAndNewFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	t.Setenv("GIT_AUTHOR_NAME", "Test Author")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test Author")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	mainPath := filepath.Join(dir, "main.go")
	otherPath := filepath.Join(dir, "other.go")
	if err := os.WriteFile(mainPath, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherPath, []byte("package main\nvar x = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("ignored.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "initial")

	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	opt := Options{Paths: paths, Name: "test", Path: mainPath, Dir: dir, Editor: config.Default().Editor}
	sess, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = sess.Serve(context.Background()); close(done) }()
	defer func() {
		sess.Stop()
		<-done
	}()

	started, err := sess.startAgent([]string{"sh", "-c", "sleep 30"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if p, _, ok := sess.agents.Get(started.ID); ok {
			_ = p.Close()
		}
	}()

	tui := dialSession(t, opt.Paths, opt.Name)
	defer tui.Close()
	initialize(t, tui)
	frames := attachTUI(t, tui, 120, 18, "")

	// 1. Agent edits an unopened tracked file -> diff tab opens with HEAD baseline; N reverts to HEAD.
	if err := os.WriteFile(otherPath, []byte("package main\nvar x = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "REVIEW other.go  hunk 1/1")
	notify(t, tui, proto.MethodInputKey, proto.InputKey{Key: "N"})
	waitForFrame(t, frames, "NORMAL")
	if got, err := os.ReadFile(otherPath); err != nil || string(got) != "package main\nvar x = 1\n" {
		t.Fatalf("declined unopened tracked file = %q, err=%v", got, err)
	}

	// 2. Agent creates a brand-new file in a new subdirectory -> diff tab opens; N removes it from disk.
	newDir := filepath.Join(dir, "pkg", "newpkg")
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		t.Fatal(err)
	}
	createdPath := filepath.Join(newDir, "created.go")
	if err := os.WriteFile(createdPath, []byte("package newpkg\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "REVIEW created.go")
	notify(t, tui, proto.MethodInputKey, proto.InputKey{Key: "N"})
	waitForFrame(t, frames, "NORMAL")
	if _, err := os.Stat(createdPath); !os.IsNotExist(err) {
		t.Fatalf("declined newly created file still exists: err=%v", err)
	}

	// 3. Agent creates another new file -> Y accepts and keeps it on disk.
	acceptedPath := filepath.Join(dir, "accepted.go")
	if err := os.WriteFile(acceptedPath, []byte("package main\n// ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "REVIEW accepted.go")
	notify(t, tui, proto.MethodInputKey, proto.InputKey{Key: "Y"})
	waitForFrame(t, frames, "NORMAL")
	if got, err := os.ReadFile(acceptedPath); err != nil || string(got) != "package main\n// ok\n" {
		t.Fatalf("accepted new file = %q, err=%v", got, err)
	}

	// 4. Git-ignored and binary files must NOT open a review.
	if err := os.WriteFile(filepath.Join(dir, "ignored.log"), []byte("noise\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "binary.bin"), []byte{0x7f, 'E', 'L', 'F', 0, 1, 2}, 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	active, _ := sess.call(func(c *core.Core) any { _, ok := c.ActiveReview(); return ok })
	if active.(bool) {
		t.Fatal("git-ignored or binary file unexpectedly opened a review")
	}
}

func readText(t *testing.T, s *Session) (string, uint64) {
	t.Helper()
	var text string
	var version uint64
	if !s.run(func(c *core.Core) { text, version = c.BufferText() }) {
		t.Fatal("session stopped")
	}
	return text, version
}

func TestPTYAutoAcceptsSessionDiffs(t *testing.T) {
	opt, sess, _, cleanup := newTestSessionWith(t, "a\nb\n", nil)
	defer cleanup()
	started, err := sess.startAgent([]string{"sh", "-c", "sleep 30"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if p, _, ok := sess.agents.Get(started.ID); ok {
			_ = p.Close()
		}
	}()

	tui := dialSession(t, opt.Paths, opt.Name)
	defer tui.Close()
	initialize(t, tui)
	attachTUI(t, tui, 100, 14, "")
	read := callT[proto.BufferReadResult](t, tui, proto.MethodBufferRead, proto.BufferReadParams{})
	sess.run(func(c *core.Core) {
		c.NoteAgentEdit(started.ID, read.Buffer.Path, "a\nb\n", 0, read.Buffer.Version)
		_, _ = c.OpenChangeset(started.ID)
	})
	callT[bool](t, tui, proto.MethodAgentPermissions, proto.AgentPermissionsParams{ID: started.ID, Permissions: config.ACPAuto})
	if got := sess.externalReviewAgent(); got != "" {
		t.Fatalf("auto PTY is still selected for review: %q", got)
	}
	list := callT[proto.AgentListResult](t, tui, proto.MethodAgentList, struct{}{})
	found := false
	for _, info := range list.Agents {
		if info.ID == started.ID && info.Permissions == config.ACPAuto {
			found = true
		}
	}
	if !found {
		t.Fatalf("PTY auto mode is not visible in agent list: %+v", list.Agents)
	}
	sess.run(func(c *core.Core) {
		if c.ChangesetPending(started.ID) {
			t.Error("PTY auto mode left pending changes")
		}
		if _, active := c.ActiveReview(); active {
			t.Error("PTY auto mode left review open")
		}
	})

	if err := os.WriteFile(read.Buffer.Path, []byte("a\nauto\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		updated := callT[proto.BufferReadResult](t, tui, proto.MethodBufferRead, proto.BufferReadParams{})
		if updated.Text == "a\nauto\n" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("auto PTY edit was not reloaded: %q", updated.Text)
		}
		time.Sleep(10 * time.Millisecond)
	}
	sess.run(func(c *core.Core) {
		if c.ChangesetPending(started.ID) {
			t.Error("new auto PTY edit opened a changeset")
		}
	})
}

func TestPTYDiffAutoConfirmFromScreen(t *testing.T) {
	opt, sess, _, cleanup := newTestSessionWith(t, "a\nb\n", nil)
	defer cleanup()
	started, err := sess.startAgent([]string{"sh", "-c", "sleep 30"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if p, _, ok := sess.agents.Get(started.ID); ok {
			_ = p.Close()
		}
	}()

	tui := dialSession(t, opt.Paths, opt.Name)
	defer tui.Close()
	initialize(t, tui)
	frames := attachTUI(t, tui, 110, 14, "")
	read := callT[proto.BufferReadResult](t, tui, proto.MethodBufferRead, proto.BufferReadParams{})

	// 1. Disk edit by running PTY opens a diff with [Auto session] and `a auto`.
	if err := os.WriteFile(read.Buffer.Path, []byte("a\nfirst\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "[Auto session]")
	sess.run(func(c *core.Core) {
		var g ui.Grid
		c.Render(&g)
		var b strings.Builder
		for y := 0; y < g.H; y++ {
			for x := 0; x < g.W; x++ {
				if ch := g.At(x, y).Ch; ch != 0 {
					b.WriteRune(ch)
				}
			}
			b.WriteByte('\n')
		}
		if screen := b.String(); !strings.Contains(screen, "a auto") || !strings.Contains(screen, "[Auto session]") {
			t.Errorf("PTY diff screen missing auto option:\n%s", screen)
		}
	})

	// Pressing 'a' accepts the diff and enables session-scoped auto-accept.
	notify(t, tui, proto.MethodInputKey, proto.InputKey{Key: "a"})
	waitForFrame(t, frames, "auto-accepting diffs for this session")
	if !sess.agentAuto(started.ID) {
		t.Fatal("PTY agent was not switched to auto after pressing 'a'")
	}
	if err := os.WriteFile(read.Buffer.Path, []byte("a\nsecond\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		updated := callT[proto.BufferReadResult](t, tui, proto.MethodBufferRead, proto.BufferReadParams{})
		if updated.Text == "a\nsecond\n" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("auto PTY edit was not reloaded: %q", updated.Text)
		}
		time.Sleep(10 * time.Millisecond)
	}
	sess.run(func(c *core.Core) {
		if _, active := c.ActiveReview(); active {
			t.Error("subsequent edit opened a review while PTY auto was active")
		}
	})

	// 2. Switching back to ask and clicking [Auto session] enables auto again.
	callT[bool](t, tui, proto.MethodAgentPermissions, proto.AgentPermissionsParams{ID: started.ID, Permissions: config.ACPAsk})
	if err := os.WriteFile(read.Buffer.Path, []byte("a\nthird\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "[Auto session]")
	var clickX, clickY int
	sess.run(func(c *core.Core) {
		var g ui.Grid
		c.Render(&g)
		for y := 0; y < g.H; y++ {
			var row strings.Builder
			for x := 0; x < g.W; x++ {
				if ch := g.At(x, y).Ch; ch != 0 {
					row.WriteRune(ch)
				}
			}
			if idx := strings.Index(row.String(), "[Auto session]"); idx >= 0 {
				clickX, clickY = idx+1, y
				break
			}
		}
	})
	if clickY == 0 {
		t.Fatal("[Auto session] button was not found on screen")
	}
	notify(t, tui, proto.MethodInputMouse, proto.InputMouse{X: clickX, Y: clickY, Action: "press"})
	waitForFrame(t, frames, "auto-accepting diffs for this session")
	if !sess.agentAuto(started.ID) {
		t.Fatal("PTY agent was not switched to auto after clicking [Auto session]")
	}
}
