package remote

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
	"github.com/DmitriiTrifonov/ezh/internal/server"
)

func script(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ssh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestShellCommandQuotesPaths(t *testing.T) {
	got := shellCommand("/usr/local/bin/ezh", "start", "with space", "it's", "safe-value")
	want := `/usr/local/bin/ezh start 'with space' 'it'\''s' safe-value`
	if got != want {
		t.Fatalf("command = %q, want %q", got, want)
	}
}

func TestParseSessionIgnoresBanners(t *testing.T) {
	out := "Welcome\nsome noise\nezh-session: first\nezh-session: demo\n"
	if got := parseSession(out); got != "demo" {
		t.Fatalf("session %q", got)
	}
}

func TestEnsureStartsRemoteSession(t *testing.T) {
	log := filepath.Join(t.TempDir(), "args")
	ssh := script(t, `printf '%s\n' "$@" > "$FAKE_SSH_LOG"
printf 'banner\nezh-session: demo\n'
`)
	t.Setenv("FAKE_SSH_LOG", log)
	s := SSH{Command: ssh, Binary: "ezh", Args: []string{"-p", "2222"}}
	name, err := s.Ensure(context.Background(), "dev@example.test", Start{
		Path: "/srv/project with space", Session: "proj", Keys: "select",
	})
	if err != nil {
		t.Fatal(err)
	}
	if name != "demo" {
		t.Fatalf("session %q", name)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(args) != 5 {
		t.Fatalf("ssh args = %q", args)
	}
	for i, want := range []string{"-p", "2222", "-T", "dev@example.test"} {
		if args[i] != want {
			t.Fatalf("arg %d = %q, want %q", i, args[i], want)
		}
	}
	want := "ezh start --porcelain --session proj --keys select -- '/srv/project with space'"
	if args[4] != want {
		t.Fatalf("remote command = %q, want %q", args[4], want)
	}
}

func TestEnsureReportsRemoteFailure(t *testing.T) {
	ssh := script(t, "echo 'ezh: command not found' >&2\nexit 127\n")
	s := SSH{Command: ssh}
	_, err := s.Ensure(context.Background(), "host", Start{})
	if err == nil || !strings.Contains(err.Error(), "command not found") {
		t.Fatalf("error %v", err)
	}
}

func TestConnCopiesBytes(t *testing.T) {
	ssh := script(t, "exec cat\n")
	s := SSH{Command: ssh}
	c, err := s.Conn(context.Background(), "host", "demo")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 5)
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "hello" {
		t.Fatalf("read %q", buf)
	}
}

func TestBridgeRoundTrip(t *testing.T) {
	paths, name, cleanup := startTestSession(t, "package main\n")
	defer cleanup()

	clientToBridgeR, clientToBridgeW := io.Pipe()
	bridgeToClientR, bridgeToClientW := io.Pipe()
	conn := &pipeConn{r: bridgeToClientR, w: clientToBridgeW}
	done := make(chan error, 1)
	go func() { done <- Bridge(paths, name, clientToBridgeR, bridgeToClientW) }()

	cli := rpc.NewClient(conn)
	var init proto.InitializeResult
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	err := cli.Call(ctx, proto.MethodInitialize, proto.InitializeParams{Protocol: proto.Version, Client: "test"}, &init)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	if init.Session.Name != name {
		t.Fatalf("session %q", init.Session.Name)
	}
	cli.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("bridge: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("bridge did not stop")
	}
}

func TestBridgeRequiresRunningSession(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	if err := Bridge(paths, "missing", strings.NewReader(""), io.Discard); err == nil {
		t.Fatal("bridge connected to a missing session")
	}
}

type pipeConn struct {
	r *io.PipeReader
	w *io.PipeWriter
}

func (c *pipeConn) Read(p []byte) (int, error)  { return c.r.Read(p) }
func (c *pipeConn) Write(p []byte) (int, error) { return c.w.Write(p) }
func (c *pipeConn) Close() error {
	_ = c.w.Close()
	return c.r.Close()
}

func startTestSession(t *testing.T, content string) (config.Paths, string, func()) {
	t.Helper()
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := server.New(server.Options{
		Paths:  paths,
		Name:   "remote",
		Path:   path,
		Dir:    dir,
		Editor: config.Default().Editor,
	})
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	go func() {
		_ = s.Serve(context.Background())
		close(stop)
	}()
	cleanup := func() {
		s.Stop()
		select {
		case <-stop:
		case <-time.After(3 * time.Second):
			t.Error("session did not stop")
		}
	}
	return paths, "remote", cleanup
}
