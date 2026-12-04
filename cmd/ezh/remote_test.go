package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/server"
)

func TestStartReusesRunningSession(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	name := server.NameForDir(dir)
	s, err := server.New(server.Options{
		Paths:  paths,
		Name:   name,
		Dir:    dir,
		Editor: config.Default().Editor,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = s.Serve(context.Background())
		close(done)
	}()
	defer func() {
		s.Stop()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("session did not stop")
		}
	}()

	var stdout, stderr bytes.Buffer
	if code := run([]string{"start", "--session", name, "--porcelain", dir}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if got, want := stdout.String(), "ezh-session: "+name+"\n"; got != want {
		t.Fatalf("output %q, want %q", got, want)
	}
}

func TestStartPathAcceptsDirectory(t *testing.T) {
	dir := t.TempDir()
	abs, gotDir, err := startPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	if abs != "" || gotDir != dir {
		t.Fatalf("startPath(%q) = %q, %q", dir, abs, gotDir)
	}
	file := filepath.Join(dir, "main.go")
	if err := os.WriteFile(file, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	abs, gotDir, err = startPath(file)
	if err != nil {
		t.Fatal(err)
	}
	if abs != file || gotDir != dir {
		t.Fatalf("startPath(file) = %q, %q", abs, gotDir)
	}
}

func TestSSHUsage(t *testing.T) {
	for _, args := range [][]string{
		{"ssh"},
		{"ssh", "host", "path", "extra"},
		{"ssh", "--no-start", "host"},
		{"ssh", "-bad", "host"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 2 {
			t.Errorf("%v: exit %d, stderr %q", args, code, stderr.String())
		}
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"ssh", "--no-start", "host"}, &stdout, &stderr); code != 2 ||
		!strings.Contains(stderr.String(), "--no-start needs --session") {
		t.Fatalf("missing --session hint: exit %d, %q", code, stderr.String())
	}
}

func TestBridgeMissingSession(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	var stdout, stderr bytes.Buffer
	if code := bridgeCmd([]string{"--session", "missing"}, strings.NewReader(""), &stdout, &stderr); code != 1 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "no session") {
		t.Fatalf("stderr %q", stderr.String())
	}
}
