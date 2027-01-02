package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/fsnotify/fsnotify"
)

func TestShouldWatchProjectRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if shouldWatchProjectRoot("") {
		t.Fatal("empty dir should not be watched")
	}
	if shouldWatchProjectRoot(string(filepath.Separator)) {
		t.Fatal("filesystem root should not be watched")
	}
	if shouldWatchProjectRoot(home) {
		t.Fatalf("$HOME (%s) should not be watched as a project root", home)
	}
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if !shouldWatchProjectRoot(proj) {
		t.Fatalf("project subdir under $HOME (%s) should be watched", proj)
	}
}

func TestSkipWatchDirsAndRoots(t *testing.T) {
	for _, dir := range []string{".local", ".config", ".state", ".spannercg", ".cache", ".ezh", ".git"} {
		if !skipWatchDir(dir) {
			t.Errorf("skipWatchDir(%q) = false, want true", dir)
		}
	}
	for _, dir := range []string{".github", "src", "internal"} {
		if skipWatchDir(dir) {
			t.Errorf("skipWatchDir(%q) = true, want false", dir)
		}
	}

	root := t.TempDir()
	customHome := filepath.Join(root, "custom-ezh-home")
	localLogDir := filepath.Join(root, ".local", "share", "opencode", "log")
	srcDir := filepath.Join(root, "src")
	for _, d := range []string{customHome, localLogDir, srcDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	w, err := newWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	w.setSkipRoots(customHome)
	w.sync(nil, root)

	resolvedCustom := resolveWatchPath(customHome)
	resolvedLocal := resolveWatchPath(filepath.Join(root, ".local"))
	resolvedSrc := resolveWatchPath(srcDir)
	if _, ok := w.projDirs[resolvedCustom]; ok {
		t.Fatalf("skipRoot %s was added to projDirs", resolvedCustom)
	}
	if _, ok := w.projDirs[resolvedLocal]; ok {
		t.Fatalf(".local dir %s was added to projDirs", resolvedLocal)
	}
	if _, ok := w.projDirs[resolvedSrc]; !ok {
		t.Fatalf("src dir %s was not added to projDirs", resolvedSrc)
	}

	// Events inside skipped dirs or skipRoots produce no projectPaths.
	for _, p := range []string{
		filepath.Join(localLogDir, "opencode.log"),
		filepath.Join(customHome, "state", "agent.log"),
	} {
		openPath, projPaths := w.handleEvent(fsnotify.Event{Name: resolveWatchPath(p), Op: fsnotify.Write})
		if openPath != "" || len(projPaths) != 0 {
			t.Fatalf("handleEvent(%s) = (%q, %v), want ignored", p, openPath, projPaths)
		}
	}
	// Normal project file events are still reported.
	srcFile := filepath.Join(srcDir, "main.go")
	_, projPaths := w.handleEvent(fsnotify.Event{Name: resolveWatchPath(srcFile), Op: fsnotify.Write})
	if len(projPaths) != 1 || filepath.Clean(projPaths[0]) != filepath.Clean(srcFile) {
		t.Fatalf("handleEvent(%s) = %v, want [%s]", srcFile, projPaths, srcFile)
	}
}

func TestHomeDirDoesNotAutoDiffUnopenedLogs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	openFile := filepath.Join(home, "notes.txt")
	if err := os.WriteFile(openFile, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	logDir := filepath.Join(home, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(logDir, "opencode.log")

	opt := Options{
		Paths:  paths,
		Name:   "test",
		Path:   openFile,
		Dir:    home,
		Editor: config.Default().Editor,
	}
	sess, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = sess.Serve(t.Context()); close(done) }()
	defer func() {
		sess.Stop()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("session did not stop")
		}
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
	attachTUI(t, tui, 100, 14, "")

	// Force syncWatch on the core loop and verify project watching stayed off.
	sess.run(func(*core.Core) {})
	if sess.w.projOrig != "" {
		t.Fatalf("projOrig = %q in $HOME, want empty", sess.w.projOrig)
	}

	// Writing an unopened file under $HOME must not open a buffer or diff.
	if err := os.WriteFile(logFile, []byte("log line 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	sess.run(func(c *core.Core) {
		if _, _, err := c.BufferTextPath(logFile); err == nil {
			t.Fatalf("unopened $HOME file %s was auto-opened", logFile)
		}
		if _, active := c.ActiveReview(); active {
			t.Fatal("unopened $HOME write opened a diff review")
		}
	})

	// Explicitly opened files in $HOME are still watched normally.
	if err := os.WriteFile(openFile, []byte("hello\nworld\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		read := callT[proto.BufferReadResult](t, tui, proto.MethodBufferRead, proto.BufferReadParams{})
		if read.Text == "hello\nworld\n" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("explicitly opened file in $HOME did not reload: %q", read.Text)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
