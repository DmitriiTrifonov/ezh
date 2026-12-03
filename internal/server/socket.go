package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
)

// ErrRunning means another live session owns the name.
var ErrRunning = errors.New("session is already running")

var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ValidName reports whether name can be used as a session name and socket
// file name.
func ValidName(name string) error {
	if len(name) > 64 {
		return fmt.Errorf("session name %q is longer than 64 bytes", name)
	}
	if !nameRE.MatchString(name) {
		return fmt.Errorf("invalid session name %q: use letters, digits, '.', '_' and '-'", name)
	}
	return nil
}

// NameForDir names a session after its project folder, sanitized for a file
// name. It never returns an empty name.
func NameForDir(dir string) string {
	base := filepath.Base(filepath.Clean(dir))
	var b strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	name := strings.Trim(b.String(), ".-")
	if name == "" {
		name = "session"
	}
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

// SocketPath returns the path to dial for a session. A long path is stored in
// $TMPDIR and remembered by a pointer file under run/ (docs/ARCHITECTURE.md,
// section 11).
func SocketPath(p config.Paths, name string) (string, error) {
	if err := ValidName(name); err != nil {
		return "", err
	}
	path, _ := p.SocketPath(name)
	fi, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if fi.Mode()&os.ModeSocket != 0 {
		return path, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	target := strings.TrimSpace(string(data))
	if target == "" {
		return "", fmt.Errorf("%s is an empty socket pointer", path)
	}
	return target, nil
}

// socketFiles are the files one session owns under EZH_HOME.
type socketFiles struct {
	actual  string // the Unix socket
	pointer string // run/<name>.sock when actual lives in $TMPDIR
	pid     string
	ln      net.Listener
}

// listen binds the session socket and writes its pid file. A stale socket
// from a crashed session is replaced; a live one is reported as ErrRunning.
func listen(p config.Paths, name string) (*socketFiles, error) {
	if err := ValidName(name); err != nil {
		return nil, err
	}
	path, fallback := p.SocketPath(name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if fallback {
		if err := os.MkdirAll(p.Run, 0o700); err != nil {
			return nil, err
		}
	}
	if _, err := os.Lstat(path); err == nil {
		if c, err := net.DialTimeout("unix", path, 100*time.Millisecond); err == nil {
			c.Close()
			return nil, fmt.Errorf("%w: %s", ErrRunning, name)
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("remove stale socket %s: %w", path, err)
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		os.Remove(path)
		return nil, err
	}
	sf := &socketFiles{actual: path, pid: filepath.Join(p.Run, name+".pid"), ln: ln}
	if fallback {
		sf.pointer = filepath.Join(p.Run, name+".sock")
		if err := os.WriteFile(sf.pointer, []byte(path+"\n"), 0o600); err != nil {
			sf.close()
			return nil, err
		}
	}
	if err := os.WriteFile(sf.pid, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		sf.close()
		return nil, err
	}
	return sf, nil
}

func (s *socketFiles) close() {
	if s.ln != nil {
		_ = s.ln.Close()
	}
	if s.actual != "" {
		_ = os.Remove(s.actual)
	}
	if s.pointer != "" {
		_ = os.Remove(s.pointer)
	}
	if s.pid != "" {
		_ = os.Remove(s.pid)
	}
}

// SessionNames lists names that have a socket or pid file under run/.
func SessionNames(p config.Paths) ([]string, error) {
	ents, err := os.ReadDir(p.Run)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	for _, e := range ents {
		name, ok := strings.CutSuffix(e.Name(), ".sock")
		if !ok {
			if name, ok = strings.CutSuffix(e.Name(), ".pid"); !ok {
				continue
			}
		}
		if ValidName(name) == nil {
			seen[name] = true
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// Dial connects to a session socket, resolving the $TMPDIR pointer when
// needed.
func Dial(p config.Paths, name string, timeout time.Duration) (net.Conn, error) {
	path, err := SocketPath(p, name)
	if err != nil {
		return nil, err
	}
	return net.DialTimeout("unix", path, timeout)
}

// WaitDial retries Dial until the server is up or the timeout expires.
func WaitDial(p config.Paths, name string, timeout time.Duration) (net.Conn, error) {
	deadline := time.Now().Add(timeout)
	for {
		c, err := Dial(p, name, 200*time.Millisecond)
		if err == nil {
			return c, nil
		}
		if time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Listed is one row of `ezh ls`.
type Listed struct {
	Name  string
	Info  proto.SessionInfo
	Stale bool
	Err   error
}

// List connects to every session found under run/ and asks it for its state.
func List(p config.Paths) ([]Listed, error) {
	names, err := SessionNames(p)
	if err != nil {
		return nil, err
	}
	out := make([]Listed, 0, len(names))
	for _, name := range names {
		l := Listed{Name: name}
		c, err := Dial(p, name, 300*time.Millisecond)
		if err != nil {
			l.Stale, l.Err = true, err
			out = append(out, l)
			continue
		}
		cli := rpc.NewClient(c)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		var init proto.InitializeResult
		err = cli.Call(ctx, proto.MethodInitialize, proto.InitializeParams{Protocol: proto.Version, Client: "ls"}, &init)
		if err == nil {
			err = cli.Call(ctx, proto.MethodSessionInfo, nil, &l.Info)
		}
		cancel()
		cli.Close()
		if err != nil {
			l.Stale, l.Err = true, err
		}
		out = append(out, l)
	}
	return out, nil
}

// Kill asks a session to stop, or terminates its process when the socket is
// gone.
func Kill(p config.Paths, name string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	if c, err := Dial(p, name, 500*time.Millisecond); err == nil {
		cli := rpc.NewClient(c)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		var init proto.InitializeResult
		err = cli.Call(ctx, proto.MethodInitialize, proto.InitializeParams{Protocol: proto.Version, Client: "kill"}, &init)
		if err == nil {
			var ok bool
			err = cli.Call(ctx, proto.MethodSessionKill, nil, &ok)
		}
		cancel()
		cli.Close()
		if err != nil {
			return err
		}
		return nil
	}
	pid, err := readPid(p, name)
	if err != nil {
		removeStale(p, name)
		return fmt.Errorf("session %q is not running", name)
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	if err := proc.Signal(syscall.SIGTERM); err != nil {
		removeStale(p, name)
		return fmt.Errorf("session %q is not running", name)
	}
	return nil
}

func pidPath(p config.Paths, name string) string { return filepath.Join(p.Run, name+".pid") }

func readPid(p config.Paths, name string) (int, error) {
	data, err := os.ReadFile(pidPath(p, name))
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0, fmt.Errorf("invalid pid file %s", pidPath(p, name))
	}
	return pid, nil
}

func removeStale(p config.Paths, name string) {
	_ = os.Remove(pidPath(p, name))
	_ = os.Remove(filepath.Join(p.Run, name+".sock"))
}
