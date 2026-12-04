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

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func waitGitStatus(t *testing.T, cli interface {
	Call(context.Context, string, any, any) error
}, want func(proto.GitStatusResult) bool) proto.GitStatusResult {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var last proto.GitStatusResult
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := cli.Call(ctx, proto.MethodGitStatus, proto.GitStatusParams{}, &last)
		cancel()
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
