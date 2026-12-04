// Package remote connects the TUI to an ezh session on another machine.
//
// The session stays on the remote host: `ezh start` creates a normal detached
// headless session there, and `ezh bridge` forwards one connection between its
// stdin/stdout and that session's Unix socket. Locally we run
//
//	ssh <host> ezh bridge --session <name>
//
// and attach the ordinary client to the resulting byte stream, so detach and
// reattach remain server-side (docs/ARCHITECTURE.md, section 13).
package remote

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/server"
)

// SessionPrefix is the machine-readable line printed by `ezh start
// --porcelain`; Ensure scans for it so shell banners do not confuse us.
const SessionPrefix = "ezh-session: "

// Start describes the remote session to create or reuse.
type Start struct {
	Path    string // remote path; empty means the remote home directory
	Session string // explicit session name; empty lets the remote choose
	Keys    string // keymap used when the session is created
}

// SSH runs ezh commands on another host. Command defaults to "ssh"; Args are
// inserted before -T and the host, so `-p 2222` and `-i key` work. Binary is
// the ezh executable searched on the remote host (default "ezh").
type SSH struct {
	Command string
	Args    []string
	Binary  string
}

func (s SSH) command() string {
	if strings.TrimSpace(s.Command) == "" {
		return "ssh"
	}
	return s.Command
}

func (s SSH) binary() string {
	if strings.TrimSpace(s.Binary) == "" {
		return "ezh"
	}
	return strings.TrimSpace(s.Binary)
}

func (s SSH) sshArgs(host, command string) []string {
	args := make([]string, 0, len(s.Args)+3)
	args = append(args, s.Args...)
	args = append(args, "-T", host, command)
	return args
}

// Ensure starts a headless session on host and returns its name. An existing
// session is reused. The remote command prints the name with --porcelain.
func (s SSH) Ensure(ctx context.Context, host string, start Start) (string, error) {
	if strings.TrimSpace(host) == "" {
		return "", fmt.Errorf("empty host")
	}
	args := []string{"start", "--porcelain"}
	if start.Session != "" {
		args = append(args, "--session", start.Session)
	}
	if start.Keys != "" {
		args = append(args, "--keys", start.Keys)
	}
	if start.Path != "" {
		args = append(args, "--", start.Path)
	}
	remote := shellCommand(s.binary(), args...)

	cmd := exec.CommandContext(ctx, s.command(), s.sshArgs(host, remote)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		if detail != "" {
			return "", fmt.Errorf("start a session on %s: %w: %s", host, err, detail)
		}
		return "", fmt.Errorf("start a session on %s: %w", host, err)
	}
	name := parseSession(stdout.String())
	if name == "" {
		return "", fmt.Errorf("start a session on %s: no session name in %q", host, strings.TrimSpace(stdout.String()))
	}
	if err := server.ValidName(name); err != nil {
		return "", fmt.Errorf("start a session on %s: %w", host, err)
	}
	return name, nil
}

// parseSession returns the last name printed with SessionPrefix.
func parseSession(out string) string {
	name := ""
	for _, line := range strings.Split(out, "\n") {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), SessionPrefix)
		if ok {
			name = strings.TrimSpace(value)
		}
	}
	return name
}

// Conn starts `ezh bridge` on host and returns the byte stream of one client
// connection. Closing it stops the SSH process; the remote session keeps
// running.
func (s SSH) Conn(ctx context.Context, host, session string) (io.ReadWriteCloser, error) {
	if strings.TrimSpace(host) == "" {
		return nil, fmt.Errorf("empty host")
	}
	if err := server.ValidName(session); err != nil {
		return nil, err
	}
	remote := shellCommand(s.binary(), "bridge", "--session", session)
	cmd := exec.CommandContext(ctx, s.command(), s.sshArgs(host, remote)...)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return nil, err
	}
	stderr := &syncBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		_ = in.Close()
		_ = out.Close()
		return nil, err
	}
	return &conn{cmd: cmd, in: in, out: out, stderr: stderr}, nil
}

type conn struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    io.ReadCloser
	stderr *syncBuffer
	once   sync.Once
}

func (c *conn) Read(p []byte) (int, error)  { return c.out.Read(p) }
func (c *conn) Write(p []byte) (int, error) { return c.in.Write(p) }

// Close ends the client side and reaps ssh. It waits briefly for the remote
// bridge to notice EOF, then kills the process so a stuck network cannot keep
// the TUI from exiting.
func (c *conn) Close() error {
	c.once.Do(func() {
		_ = c.in.Close()
		done := make(chan struct{})
		go func() {
			_ = c.cmd.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			if c.cmd.Process != nil {
				_ = c.cmd.Process.Kill()
			}
			<-done
		}
		_ = c.out.Close()
	})
	return nil
}

// Stderr returns what ssh printed, for reporting after attach fails.
func (c *conn) Stderr() string { return c.stderr.String() }

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// Bridge connects a remote `ezh bridge` to the session socket. It is the
// remote half of the transport and is not meant to be called by the TUI.
func Bridge(p config.Paths, session string, in io.Reader, out io.Writer) error {
	if err := server.ValidName(session); err != nil {
		return err
	}
	nc, err := server.WaitDial(p, session, 2*time.Second)
	if err != nil {
		return fmt.Errorf("no session %q is running: %w", session, err)
	}
	done := make(chan error, 2)
	go func() {
		_, err := io.Copy(nc, in)
		if cw, ok := nc.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
		done <- err
	}()
	go func() {
		_, err := io.Copy(out, nc)
		done <- err
	}()
	err = <-done
	_ = nc.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
	}
	return err
}

// shellCommand quotes each word for a POSIX remote shell. ssh concatenates
// its command arguments with spaces, so paths with spaces must survive.
func shellCommand(binary string, args ...string) string {
	words := make([]string, 0, len(args)+1)
	words = append(words, shellQuote(binary))
	for _, arg := range args {
		words = append(words, shellQuote(arg))
	}
	return strings.Join(words, " ")
}

func shellQuote(s string) string {
	if s != "" && safeWord(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func safeWord(s string) bool {
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("._-/:@%+,=", r):
		default:
			return false
		}
	}
	return true
}
