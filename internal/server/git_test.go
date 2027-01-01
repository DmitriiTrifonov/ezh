package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

func newGitTestSession(t *testing.T) (Options, *Session, func()) {
	t.Helper()
	return newGitTestSessionWith(t, nil)
}

// newGitTestSessionWith is newGitTestSession with a hook to change Options
// (shared MCP config, agents, ...) before the session starts.
func newGitTestSessionWith(t *testing.T, mutate func(*Options)) (Options, *Session, func()) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	runGit(t, repo, "init", "-q", "-b", "main")
	configPath := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(configPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", configPath)
	t.Setenv("GIT_CONFIG_SYSTEM", configPath)
	t.Setenv("GIT_AUTHOR_NAME", "Test Author")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test Author")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")

	path := filepath.Join(repo, "main.go")
	if err := os.WriteFile(path, []byte("package main\n\nfunc a() {}\n\nfunc b() {}\n\nfunc c() {}\n\nfunc d() {}\n\nfunc e() {}\n\nfunc f() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "main.go")
	runGit(t, repo, "commit", "-q", "-m", "initial")

	opt := Options{
		Paths: paths, Name: "test", Path: path, Dir: repo,
		Editor: config.Default().Editor,
	}
	if mutate != nil {
		mutate(&opt)
	}
	s, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = s.Serve(context.Background()); close(done) }()
	cleanup := func() {
		s.Stop()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("session did not stop")
		}
	}
	return opt, s, cleanup
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func waitGitStatus(t *testing.T, cli interface {
	Call(context.Context, string, any, any) error
}, want func(proto.GitStatusResult) bool) proto.GitStatusResult {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var last proto.GitStatusResult
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		var current proto.GitStatusResult
		err := cli.Call(ctx, proto.MethodGitStatus, proto.GitStatusParams{}, &current)
		cancel()
		last = current
		if err == nil && want(last) {
			return last
		}
		if time.Now().After(deadline) {
			t.Fatalf("git status = %+v, err=%v", last, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestGitAPISeesEditorSavesAndStagesHunk(t *testing.T) {
	opt, sess, cleanup := newGitTestSession(t)
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	status := waitGitStatus(t, cli, func(s proto.GitStatusResult) bool { return s.Branch == "main" })
	if len(status.Files) != 0 || status.Root != sess.git.Root {
		t.Fatalf("clean status = %+v, root %q", status, sess.git.Root)
	}

	read := callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
	callT[proto.BufferEditResult](t, cli, proto.MethodBufferEdit, proto.BufferEditParams{
		Version: read.Buffer.Version, Start: 0, End: 0, Text: "// changed\n",
	})
	callT[proto.BufferSaveResult](t, cli, proto.MethodBufferSave, proto.BufferSaveParams{})

	status = waitGitStatus(t, cli, func(s proto.GitStatusResult) bool {
		return len(s.Files) == 1 && s.Files[0].Path == "main.go" && s.Files[0].Unstaged
	})
	diff := callT[proto.GitDiffResult](t, cli, proto.MethodGitDiff, proto.GitDiffParams{Path: "main.go"})
	if len(diff.Hunks) != 1 || len(diff.Files) != 1 {
		t.Fatalf("diff = %+v", diff)
	}
	hunk := diff.Hunks[0]
	if !strings.Contains(hunk.Patch, "diff --git a/main.go b/main.go") || hunk.NewStart != 1 {
		t.Fatalf("hunk = %+v", hunk)
	}

	callT[bool](t, cli, proto.MethodGitStage, proto.GitStageParams{Path: "main.go", Hunk: &hunk})
	waitGitStatus(t, cli, func(s proto.GitStatusResult) bool {
		return len(s.Files) == 1 && s.Files[0].Staged && !s.Files[0].Unstaged
	})

	commit := callT[proto.GitCommitResult](t, cli, proto.MethodGitCommit, proto.GitCommitParams{
		Message: "record the change", Paths: []string{"main.go"},
	})
	if len(commit.Commit) != 40 {
		t.Fatalf("commit = %+v", commit)
	}
	waitGitStatus(t, cli, func(s proto.GitStatusResult) bool { return len(s.Files) == 0 })

	// The editor's own view follows the API operations.
	deadline := time.Now().Add(3 * time.Second)
	for {
		branch, files := "", []core.GitFile{}
		if sess.run(func(c *core.Core) { branch, files = c.GitStatus() }) && branch == "main" && len(files) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("editor git status = %q %+v", branch, files)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestMergeConflictResolutionStagesFile(t *testing.T) {
	opt, sess, cleanup := newGitTestSession(t)
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	repo := opt.Dir
	writeRepoFile := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGitRetry(t, repo, "checkout", "-q", "-b", "feature")
	writeRepoFile("package main\n\nfunc feature() {}\n")
	runGitRetry(t, repo, "add", "main.go")
	runGitRetry(t, repo, "commit", "-q", "-m", "feature side")
	runGitRetry(t, repo, "checkout", "-q", "main")
	writeRepoFile("package main\n\nfunc mainline() {}\n")
	runGitRetry(t, repo, "add", "main.go")
	runGitRetry(t, repo, "commit", "-q", "-m", "main side")
	if out := runGitConflict(t, repo, "merge", "feature"); !strings.Contains(out, "CONFLICT") {
		t.Fatalf("git merge did not conflict:\n%s", out)
	}
	// Reload explicitly so this test checks merge-conflict resolution instead
	// of racing the background file watcher on unlink/rename under CI load.
	sess.run(func(c *core.Core) {
		for _, key := range []string{":", "e", "!", "<CR>"} {
			c.Key(key)
		}
	})

	deadline := time.Now().Add(5 * time.Second)
	for {
		value, ok := sess.call(func(c *core.Core) any {
			text, _ := c.BufferText()
			return text
		})
		text, _ := value.(string)
		if ok && strings.Contains(text, "<<<<<<<") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("editor did not reload the conflict markers: %q", text)
		}
		time.Sleep(20 * time.Millisecond)
	}

	sess.run(func(c *core.Core) {
		for _, key := range []string{":", "g", "i", "t", " ", "m", "e", "r", "g", "e", "<CR>"} {
			c.Key(key)
		}
		c.Key("t")
		c.Key("<C-s>")
	})

	status := waitGitStatus(t, cli, func(s proto.GitStatusResult) bool {
		return len(s.Files) == 1 && s.Files[0].Path == "main.go" && s.Files[0].Staged && !s.Files[0].Conflicted
	})
	if status.Files[0].Status != "M." {
		t.Fatalf("status after merge = %+v", status.Files[0])
	}
	body, err := os.ReadFile(filepath.Join(repo, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "package main\n\nfunc feature() {}\n" {
		t.Fatalf("resolved file = %q", body)
	}
}

func runGitFail(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// runGitRetry retries while the session's status refresh holds the index
// lock. The editor is already running by the time a test arranges a merge.
func runGitRetry(t *testing.T, dir string, args ...string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		out, err := runGitFail(t, dir, args...)
		if err == nil {
			return out
		}
		if !strings.Contains(out, "index.lock") || time.Now().After(deadline) {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// runGitConflict runs a command that is expected to fail, retrying only when
// the failure is git's transient index lock.
func runGitConflict(t *testing.T, dir string, args ...string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		out, err := runGitFail(t, dir, args...)
		if err != nil && !strings.Contains(out, "index.lock") {
			return out
		}
		if err == nil {
			t.Fatalf("git %s unexpectedly succeeded:\n%s", strings.Join(args, " "), out)
		}
		if time.Now().After(deadline) {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestGitStageHunkOnly(t *testing.T) {
	opt, _, cleanup := newGitTestSession(t)
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	waitGitStatus(t, cli, func(s proto.GitStatusResult) bool { return s.Branch == "main" })

	path := filepath.Join(opt.Dir, "main.go")
	if err := os.WriteFile(path, []byte("package main\n\nfunc a() { println(1) }\n\nfunc b() {}\n\nfunc c() {}\n\nfunc d() {}\n\nfunc e() {}\n\nfunc f() { println(6) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The watcher reloads the clean buffer and asks git for a new diff.
	waitGitStatus(t, cli, func(s proto.GitStatusResult) bool { return len(s.Files) == 1 })
	var diff proto.GitDiffResult
	deadline := time.Now().Add(5 * time.Second)
	for {
		diff = callT[proto.GitDiffResult](t, cli, proto.MethodGitDiff, proto.GitDiffParams{Path: "main.go"})
		if len(diff.Hunks) >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected two hunks, got %+v", diff)
		}
		time.Sleep(20 * time.Millisecond)
	}
	hunk := diff.Hunks[0]
	callT[bool](t, cli, proto.MethodGitStage, proto.GitStageParams{Path: "main.go", Hunk: &hunk})
	status := waitGitStatus(t, cli, func(s proto.GitStatusResult) bool {
		return len(s.Files) == 1 && s.Files[0].Staged && s.Files[0].Unstaged
	})
	if status.Files[0].Status != "MM" {
		t.Fatalf("partially staged status = %q", status.Files[0].Status)
	}
}

func TestServerGitFetchAndCreateBranchFromOriginMain(t *testing.T) {
	opt, sess, cleanup := newGitTestSession(t)
	defer cleanup()
	repo := opt.Dir

	// Attach a local bare remote and push main, then advance main from another clone.
	remoteDir := t.TempDir()
	runGit(t, remoteDir, "init", "--bare", "-q", "-b", "main")
	runGit(t, repo, "remote", "add", "origin", remoteDir)
	runGit(t, repo, "push", "-q", "-u", "origin", "main")
	runGit(t, repo, "checkout", "-q", "-b", "work")

	other := t.TempDir()
	runGit(t, other, "clone", "-q", remoteDir, ".")
	if err := os.WriteFile(filepath.Join(other, "remote.txt"), []byte("fresh from remote\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, other, "add", "remote.txt")
	runGit(t, other, "commit", "-q", "-m", "remote main advance")
	runGit(t, other, "push", "-q", "origin", "main")

	// Run :git fetch through core and wait for origin/main to arrive.
	sess.run(func(c *core.Core) {
		for _, r := range ":git fetch" {
			c.Key(string(r))
		}
		c.Key("<CR>")
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		out := runGit(t, repo, "log", "-1", "--format=%s", "origin/main")
		if strings.TrimSpace(out) == "remote main advance" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("origin/main was not fetched: %q", out)
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Create a new branch starting at origin/main via :git branch.
	sess.run(func(c *core.Core) {
		for _, r := range ":git branch feat/from-origin origin/main" {
			c.Key(string(r))
		}
		c.Key("<CR>")
	})
	deadline = time.Now().Add(5 * time.Second)
	for {
		branch := ""
		sess.run(func(c *core.Core) { branch, _ = c.GitStatus() })
		if branch == "feat/from-origin" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("editor did not switch to feat/from-origin, branch=%q", branch)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(repo, "remote.txt")); err != nil {
		t.Fatalf("remote.txt missing on branch created from origin/main: %v", err)
	}
}
