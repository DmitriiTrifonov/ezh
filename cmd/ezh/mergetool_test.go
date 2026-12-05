package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/client"
	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/server"
)

func TestMergetoolFile(t *testing.T) {
	cases := []struct {
		args []string
		want string
		ok   bool
	}{
		{[]string{"merged.txt"}, "merged.txt", true},
		{[]string{"local.txt", "base.txt", "remote.txt", "merged.txt"}, "merged.txt", true},
		{[]string{}, "", false},
		{[]string{"one", "two"}, "", false},
		{[]string{"a", "b", "c", "d", "e"}, "", false},
		{[]string{""}, "", false},
		{[]string{"a", "b", "c", "  "}, "", false},
	}
	for _, tc := range cases {
		got, err := mergetoolFile(tc.args)
		if tc.ok && (err != nil || got != tc.want) {
			t.Errorf("mergetoolFile(%q) = %q, %v", tc.args, got, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("mergetoolFile(%q) succeeded", tc.args)
		}
	}
}

// startMergeSession serves a real session for the mergetool command tests.
func startMergeSession(t *testing.T, name, repo, path string) (config.Paths, func()) {
	t.Helper()
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	s, err := server.New(server.Options{
		Paths:  paths,
		Name:   name,
		Path:   path,
		Dir:    repo,
		Editor: config.Default().Editor,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = s.Serve(context.Background()); close(done) }()
	cleanup := func() {
		s.Stop()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("session did not stop")
		}
	}
	return paths, cleanup
}

func initMergeRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	repo := t.TempDir()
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
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(), "LC_ALL=C")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("start\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "main.go")
	run("commit", "-q", "-m", "initial")
	return repo
}

// useFakeAttach replaces the terminal client for one test.
func useFakeAttach(t *testing.T, fake func(io.ReadWriteCloser, client.Options) error) {
	t.Helper()
	old := attachTUI
	attachTUI = fake
	t.Cleanup(func() { attachTUI = old })
}

func TestMergetoolResolvesAndStages(t *testing.T) {
	repo := initMergeRepo(t)
	path := filepath.Join(repo, "main.go")
	conflict := "start\n<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> feature\n"
	if err := os.WriteFile(path, []byte(conflict), 0o644); err != nil {
		t.Fatal(err)
	}
	_, cleanup := startMergeSession(t, "merge-test", repo, path)
	defer cleanup()

	useFakeAttach(t, func(rw io.ReadWriteCloser, opt client.Options) error {
		if err := os.WriteFile(path, []byte("start\nours\n"), 0o644); err != nil {
			return err
		}
		select {
		case <-opt.Done:
			return nil
		case <-time.After(3 * time.Second):
			return errors.New("mergetool kept the editor open after the file was resolved")
		}
	})
	var stdout, stderr bytes.Buffer
	if code := run([]string{"mergetool", "--session", "merge-test", path}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %q", stderr.String())
	}
	status := gitStatus(t, repo)
	if !strings.Contains(status, "M  main.go") {
		t.Fatalf("resolved file is not staged:\n%s", status)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "start\nours\n" {
		t.Fatalf("resolved file = %q", body)
	}
}

func TestMergetoolUnresolvedExitsOne(t *testing.T) {
	repo := initMergeRepo(t)
	path := filepath.Join(repo, "main.go")
	conflict := "start\n<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> feature\n"
	if err := os.WriteFile(path, []byte(conflict), 0o644); err != nil {
		t.Fatal(err)
	}
	_, cleanup := startMergeSession(t, "merge-test", repo, path)
	defer cleanup()

	// The user detaches without resolving: no Done signal, markers remain.
	useFakeAttach(t, func(io.ReadWriteCloser, client.Options) error { return nil })
	var stdout, stderr bytes.Buffer
	if code := run([]string{"mergetool", "--session", "merge-test", path}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit %d, want 1; stderr %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "conflicts remain") {
		t.Fatalf("stderr = %q", stderr.String())
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "<<<<<<<") {
		t.Fatalf("unresolved file lost its markers: %q", body)
	}
}

func gitStatus(t *testing.T, repo string) string {
	t.Helper()
	cmd := exec.Command("git", "-C", repo, "status", "--porcelain")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// TestUIMergeRejectsPlainFile checks the API error path used when git's
// mergetool is invoked on a file that no longer needs merging.
func TestUIMergeRejectsPlainFile(t *testing.T) {
	repo := initMergeRepo(t)
	path := filepath.Join(repo, "main.go")
	_, cleanup := startMergeSession(t, "merge-test", repo, path)
	defer cleanup()

	useFakeAttach(t, func(io.ReadWriteCloser, client.Options) error {
		t.Error("attached although the file has no conflicts")
		return nil
	})
	var stdout, stderr bytes.Buffer
	if code := run([]string{"mergetool", "--session", "merge-test", path}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit %d, want 1; stderr %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "no conflict markers") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

// TestMergetoolUsesGitArgumentOrder exercises the four-argument form used by
// mergetool.<tool>.cmd.
func TestMergetoolUsesGitArgumentOrder(t *testing.T) {
	repo := initMergeRepo(t)
	path := filepath.Join(repo, "main.go")
	conflict := "start\n<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> feature\n"
	if err := os.WriteFile(path, []byte(conflict), 0o644); err != nil {
		t.Fatal(err)
	}
	_, cleanup := startMergeSession(t, "merge-test", repo, path)
	defer cleanup()

	useFakeAttach(t, func(rw io.ReadWriteCloser, opt client.Options) error {
		if err := os.WriteFile(path, []byte("start\ntheirs\n"), 0o644); err != nil {
			return err
		}
		select {
		case <-opt.Done:
			return nil
		case <-time.After(3 * time.Second):
			return errors.New("no Done signal")
		}
	})
	var stdout, stderr bytes.Buffer
	local, base, remote := filepath.Join(repo, "local"), filepath.Join(repo, "base"), filepath.Join(repo, "remote")
	if code := run([]string{"mergetool", "--session", "merge-test", local, base, remote, path}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(gitStatus(t, repo), "M  main.go") {
		t.Fatalf("resolved file is not staged:\n%s", gitStatus(t, repo))
	}
}
