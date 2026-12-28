package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/DmitriiTrifonov/ezh/internal/client"
	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/git"
	"github.com/DmitriiTrifonov/ezh/internal/merge"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
	"github.com/DmitriiTrifonov/ezh/internal/server"
)

// attachTUI is client.Attach in production. Tests replace it with a session
// driver that does not need a terminal.
var attachTUI = client.Attach

// mergetoolCmd opens the 3-way merge view for one conflicted file. It accepts
// either the merged file alone or git's mergetool argument order (local,
// base, remote, merged). It exits 0 only when the file has no conflict
// markers left and is staged, so git can use trustExitCode.
func mergetoolCmd(args []string, _ io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("mergetool", flag.ContinueOnError)
	fs.SetOutput(stderr)
	keys := fs.String("keys", "", "keymap: vim or select (default: editor.keys in config.toml)")
	session := fs.String("session", "", "session name (default: the project folder name)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	file, err := mergetoolFile(fs.Args())
	if err != nil {
		fmt.Fprintln(stderr, "ezh mergetool:", err)
		return 2
	}
	abs, dir, err := projectPath(file)
	if err != nil {
		fmt.Fprintln(stderr, "ezh mergetool:", err)
		return 1
	}
	if _, err := os.Stat(abs); err != nil {
		fmt.Fprintln(stderr, "ezh mergetool:", err)
		return 1
	}
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh mergetool:", err)
		return 1
	}
	cfg, err := config.Load(p.ConfigFile())
	if err != nil {
		fmt.Fprintln(stderr, "ezh mergetool:", err)
		return 1
	}
	name := *session
	if name == "" {
		name = server.NameForDir(dir)
	}
	if err := server.ValidName(name); err != nil {
		fmt.Fprintln(stderr, "ezh mergetool:", err)
		return 2
	}

	nc, err := server.Dial(p, name, 300*time.Millisecond)
	if err != nil {
		if err := startServer(p, name, abs, dir, *keys); err != nil {
			fmt.Fprintln(stderr, "ezh mergetool:", err)
			return 1
		}
		nc, err = server.WaitDial(p, name, 5*time.Second)
		if err != nil {
			fmt.Fprintf(stderr, "ezh mergetool: session %q did not start: %v (log: %s)\n", name, err, sessionLog(p, name))
			return 1
		}
	}
	// A separate short-lived connection asks the session to show the merge
	// view; the TUI then attaches normally.
	helper := rpc.NewClient(nc)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	err = helper.Call(ctx, proto.MethodUIMerge, proto.UIMergeParams{Path: abs}, nil)
	cancel()
	helper.Close()
	if err != nil {
		fmt.Fprintln(stderr, "ezh mergetool:", err)
		return 1
	}

	tui, err := server.Dial(p, name, time.Second)
	if err != nil {
		fmt.Fprintln(stderr, "ezh mergetool:", err)
		return 1
	}
	defer tui.Close()
	done := make(chan struct{})
	stop := make(chan struct{})
	go watchMergeResolved(abs, done, stop)
	attachErr := attachTUI(tui, client.Options{Mouse: cfg.Editor.Mouse, Keys: *keys, Done: done})
	close(stop)
	if attachErr != nil {
		fmt.Fprintln(stderr, "ezh mergetool:", attachErr)
		return 1
	}
	resolved, err := merge.Resolved(abs)
	if err != nil {
		fmt.Fprintln(stderr, "ezh mergetool:", err)
		return 1
	}
	if !resolved {
		fmt.Fprintf(stderr, "ezh mergetool: conflicts remain in %s\n", abs)
		return 1
	}
	if err := stageMerge(abs); err != nil {
		// The file is resolved. Never report failure here: git mergetool
		// would restore its backup over the user's work. It stages the file
		// itself after a successful exit, so only direct use misses the
		// `git add`.
		fmt.Fprintf(stderr, "ezh mergetool: resolved %s but could not stage it: %v\n", abs, err)
	}
	return 0
}

// mergetoolFile picks the merged file from the two accepted argument shapes.
func mergetoolFile(args []string) (string, error) {
	if len(args) != 1 && len(args) != 4 {
		return "", errors.New("usage: ezh mergetool [--session <s>] [--keys vim|select] <merged> | <local> <base> <remote> <merged>")
	}
	for _, arg := range args {
		if strings.TrimSpace(arg) == "" {
			return "", errors.New("empty file path")
		}
	}
	return args[len(args)-1], nil
}

// watchMergeResolved closes done once path is saved without conflict markers.
// It watches the directory so atomic writes and editor renames are seen.
func watchMergeResolved(path string, done chan<- struct{}, stop <-chan struct{}) {
	check := func() bool {
		resolved, err := merge.Resolved(path)
		return err == nil && resolved
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		if check() {
			close(done)
		}
		return
	}
	defer w.Close()
	watchPath := path
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		watchPath = resolved
	}
	watchPath = filepath.Clean(watchPath)
	if err := w.Add(filepath.Dir(watchPath)); err != nil {
		if check() {
			close(done)
		}
		return
	}
	// Check after the watch is in place: a write that landed between the
	// first check and w.Add would otherwise never emit an event.
	if check() {
		close(done)
		return
	}
	var timer *time.Timer
	var reload <-chan time.Time
	for {
		select {
		case <-stop:
			return
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			if filepath.Clean(ev.Name) != watchPath {
				continue
			}
			if ev.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) == 0 {
				continue
			}
			if timer == nil {
				timer = time.NewTimer(30 * time.Millisecond)
			} else {
				timer.Reset(30 * time.Millisecond)
			}
			reload = timer.C
		case <-reload:
			reload = nil
			if check() {
				close(done)
				return
			}
		case _, ok := <-w.Errors:
			if !ok {
				return
			}
		}
	}
}

// stageMerge adds a resolved path to the index. The stage retries briefly
// because the session may be doing the same `git add` at that moment.
func stageMerge(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	root, err := git.Discover(ctx, filepath.Dir(path))
	if err != nil {
		return err
	}
	repo := git.Open(root)
	rel, ok := repo.Relative(path)
	if !ok {
		return fmt.Errorf("%s is outside %s", path, root)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		err = repo.StageFile(ctx, rel)
		if err == nil {
			return nil
		}
		if !strings.Contains(err.Error(), "index.lock") || time.Now().After(deadline) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
}
