package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// renderCoreText paints the core into a grid and returns the visible text,
// used to assert the general diff view end to end.
func renderCoreText(c *core.Core) string {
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
	return b.String()
}

// feedCommand types a : command key by key the way a client would.
func feedCommand(c *core.Core, command string) {
	c.Key(":")
	for _, r := range command {
		c.Key(string(r))
	}
	c.Key("<CR>")
}

// diffSnapshot is the review state read off the core goroutine.
type diffSnapshot struct {
	title  string
	active bool
	screen string
}

func TestDiffRefsEndToEnd(t *testing.T) {
	opt, sess, cleanup := newGitTestSession(t)
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	repo := opt.Dir

	// Add a file on a feature branch without touching the open buffer.
	runGitRetry(t, repo, "checkout", "-q", "-b", "feature")
	if err := os.WriteFile(filepath.Join(repo, "feature.txt"), []byte("package feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitRetry(t, repo, "add", "feature.txt")
	runGitRetry(t, repo, "commit", "-q", "-m", "feature side")

	// Queue :diff main feature; the git worker runs it off the core goroutine.
	sess.run(func(c *core.Core) { feedCommand(c, "diff main feature") })

	deadline := time.Now().Add(5 * time.Second)
	var snap diffSnapshot
	for {
		value, ok := sess.call(func(c *core.Core) any {
			title, active := c.ActiveReview()
			return diffSnapshot{title: title, active: active, screen: renderCoreText(c)}
		})
		if ok {
			snap = value.(diffSnapshot)
			if snap.active && strings.Contains(snap.title, "main → feature") &&
				strings.Contains(snap.screen, "feature.txt") && strings.Contains(snap.screen, "package feature") {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("diff view never showed feature.txt (title %q);\n%s", snap.title, snap.screen)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestDiffThisEndToEnd(t *testing.T) {
	opt, sess, cleanup := newGitTestSession(t)
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	// Edit the buffer without saving so it differs from the file on disk.
	read := callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
	callT[proto.BufferEditResult](t, cli, proto.MethodBufferEdit, proto.BufferEditParams{
		Version: read.Buffer.Version, Start: 0, End: 0, Text: "// marker\n",
	})

	sess.run(func(c *core.Core) { feedCommand(c, "diffthis") })

	deadline := time.Now().Add(5 * time.Second)
	var snap diffSnapshot
	for {
		value, ok := sess.call(func(c *core.Core) any {
			title, active := c.ActiveReview()
			return diffSnapshot{title: title, active: active, screen: renderCoreText(c)}
		})
		if ok {
			snap = value.(diffSnapshot)
			if snap.active && strings.Contains(snap.title, "disk → buffer") &&
				strings.Contains(snap.screen, "// marker") {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("diffthis view never appeared (title %q);\n%s", snap.title, snap.screen)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// The comparison must not save or revert the buffer.
	value, _ := sess.call(func(c *core.Core) any {
		s, _ := c.BufferText()
		return s
	})
	text, _ := value.(string)
	if !strings.Contains(text, "// marker") {
		t.Fatalf("buffer lost the unsaved edit: %q", text)
	}
	if body, err := os.ReadFile(filepath.Join(opt.Dir, "main.go")); err == nil && strings.Contains(string(body), "// marker") {
		t.Fatal(":diffthis saved the buffer to disk")
	}
}

func TestDiffFilesOutsideGitRepo(t *testing.T) {
	opt, sess, _, cleanup := newTestSession(t, "hello\n")
	defer cleanup()
	if sess.git != nil {
		t.Fatal("expected non-git test session (s.git == nil)")
	}
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	dir := t.TempDir()
	fileA := filepath.Join(dir, "a.txt")
	fileB := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(fileA, []byte("alpha\nold\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("alpha\nnew\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	sess.run(func(c *core.Core) { feedCommand(c, "diff "+fileA+" "+fileB) })

	deadline := time.Now().Add(5 * time.Second)
	var snap diffSnapshot
	for {
		value, ok := sess.call(func(c *core.Core) any {
			title, active := c.ActiveReview()
			return diffSnapshot{title: title, active: active, screen: renderCoreText(c)}
		})
		if ok {
			snap = value.(diffSnapshot)
			if snap.active && strings.Contains(snap.title, "a.txt → b.txt") && strings.Contains(snap.screen, "new") {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("non-git diff view never loaded (title %q);\n%s", snap.title, snap.screen)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestReadDiffFileRejectsBinaryAndOversize(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "bin.dat")
	if err := os.WriteFile(binPath, []byte("abc\x00def"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readDiffFile(binPath); err == nil {
		t.Fatal("expected error for binary file")
	}
	bigPath := filepath.Join(dir, "big.txt")
	if err := os.WriteFile(bigPath, make([]byte, maxDiffBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readDiffFile(bigPath); err == nil {
		t.Fatal("expected error for oversized file")
	}
	if _, err := readDiffFile(dir); err == nil {
		t.Fatal("expected error for non-regular file (directory)")
	}
}
