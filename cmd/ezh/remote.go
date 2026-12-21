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

	"github.com/DmitriiTrifonov/ezh/internal/client"
	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/remote"
	"github.com/DmitriiTrifonov/ezh/internal/server"
)

// startPath resolves the path given to `ezh start` and `ezh ssh`. Unlike
// projectPath it accepts a directory, because a headless session may open a
// project without a file.
func startPath(path string) (abs, dir string, err error) {
	if path == "" {
		dir, err = os.Getwd()
		if err != nil {
			return "", "", err
		}
		return "", dir, nil
	}
	abs, err = filepath.Abs(path)
	if err != nil {
		return "", "", err
	}
	if fi, err := os.Stat(abs); err == nil && fi.IsDir() {
		return "", abs, nil
	}
	return abs, filepath.Dir(abs), nil
}

// startCmd creates a headless session without attaching a TUI. It is also the
// remote half of `ezh ssh`: --porcelain prints one machine-readable line.
func startCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	fs.SetOutput(stderr)
	nameFlag := fs.String("session", "", "session name (default: the project folder name)")
	keys := fs.String("keys", "", "keymap: vim or select (default: editor.keys in config.toml)")
	porcelain := fs.Bool("porcelain", false, "print only the session name")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 1 {
		fmt.Fprintln(stderr, "usage: ezh start [--session <s>] [--keys vim|select] [--porcelain] [path]")
		return 2
	}
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh start:", err)
		return 1
	}
	if _, err := config.Load(p.ConfigFile()); err != nil {
		fmt.Fprintln(stderr, "ezh start:", err)
		return 1
	}
	path := fs.Arg(0)
	abs, dir, err := startPath(path)
	if err != nil {
		fmt.Fprintln(stderr, "ezh start:", err)
		return 1
	}
	name := *nameFlag
	if name == "" {
		name = server.NameForDir(dir)
	}
	if err := server.ValidName(name); err != nil {
		fmt.Fprintln(stderr, "ezh start:", err)
		return 2
	}

	if nc, err := server.Dial(p, name, 300*time.Millisecond); err == nil {
		nc.Close()
		printStarted(stdout, name, *porcelain)
		return 0
	}
	if err := startServer(p, name, abs, dir, *keys); err != nil {
		fmt.Fprintln(stderr, "ezh start:", err)
		return 1
	}
	nc, err := server.WaitDial(p, name, 15*time.Second)
	if err != nil {
		fmt.Fprintf(stderr, "ezh start: session %q did not start; see %s\n", name, sessionLog(p, name))
		return 1
	}
	nc.Close()
	printStarted(stdout, name, *porcelain)
	return 0
}

func printStarted(w io.Writer, name string, porcelain bool) {
	if porcelain {
		fmt.Fprintf(w, "%s%s\n", remote.SessionPrefix, name)
		return
	}
	fmt.Fprintf(w, "session %s is running\n", name)
}

// bridgeCmd is the remote side of `ezh ssh`: it copies bytes between stdio
// and the session socket. It never starts or stops the session.
func bridgeCmd(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("bridge", flag.ContinueOnError)
	fs.SetOutput(stderr)
	nameFlag := fs.String("session", "", "session name (default: $EZH_SESSION or the project folder name)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: ezh bridge [--session <s>]")
		return 2
	}
	name, err := namedSession(*nameFlag)
	if err != nil {
		fmt.Fprintln(stderr, "ezh bridge:", err)
		return 2
	}
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh bridge:", err)
		return 1
	}
	if err := remote.Bridge(p, name, stdin, stdout); err != nil {
		fmt.Fprintln(stderr, "ezh bridge:", err)
		return 1
	}
	return 0
}

// sshCmd attaches the local TUI to a session on another host. The session is
// created there when needed and keeps running after detach.
func sshCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ssh", flag.ContinueOnError)
	fs.SetOutput(stderr)
	nameFlag := fs.String("session", "", "remote session name (default: the remote project folder name)")
	keys := fs.String("keys", "", "keymap: vim or select (overrides the session keymap)")
	noStart := fs.Bool("no-start", false, "attach to an existing session and do not create one")
	var extraArgs stringList
	fs.Var(&extraArgs, "ssh-arg", "extra argument passed to ssh (repeatable)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() < 1 || fs.NArg() > 2 {
		fmt.Fprintln(stderr, "usage: ezh ssh [--session <s>] [--keys vim|select] [--no-start] [--ssh-arg <arg>] host [path]")
		return 2
	}
	host := fs.Arg(0)
	if strings.TrimSpace(host) == "" || strings.HasPrefix(host, "-") || strings.ContainsAny(host, " \t\r\n") {
		fmt.Fprintf(stderr, "ezh ssh: invalid host %q\n", host)
		return 2
	}
	path := ""
	if fs.NArg() == 2 {
		path = fs.Arg(1)
	}
	if *noStart && *nameFlag == "" {
		fmt.Fprintln(stderr, "ezh ssh: --no-start needs --session <name>")
		return 2
	}
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh ssh:", err)
		return 1
	}
	cfg, err := config.Load(p.ConfigFile())
	if err != nil {
		fmt.Fprintln(stderr, "ezh ssh:", err)
		return 1
	}
	ssh := remote.SSH{
		Command: cfg.Remote.SSH,
		Args:    append(append([]string{}, cfg.Remote.Args...), extraArgs...),
		Binary:  cfg.Remote.Ezh,
	}
	name := *nameFlag
	if !*noStart {
		name, err = ssh.Ensure(context.Background(), host, remote.Start{Path: path, Session: name, Keys: *keys})
		if err != nil {
			fmt.Fprintln(stderr, "ezh ssh:", err)
			return 1
		}
	}
	conn, err := ssh.Conn(context.Background(), host, name)
	if err != nil {
		fmt.Fprintln(stderr, "ezh ssh:", err)
		return 1
	}
	for {
		err = client.Attach(conn, client.Options{Mouse: cfg.Editor.Mouse, Keys: *keys})
		_ = conn.Close()
		if !errors.Is(err, client.ErrRestart) {
			if err != nil {
				if detail := strings.TrimSpace(connStderr(conn)); detail != "" {
					fmt.Fprintf(stderr, "ezh ssh: %s\n", detail)
				}
				fmt.Fprintln(stderr, "ezh ssh:", err)
				return 1
			}
			return 0
		}
		deadline := time.Now().Add(15 * time.Second)
		for {
			conn, err = ssh.Conn(context.Background(), host, name)
			if err == nil {
				break
			}
			if time.Now().After(deadline) {
				fmt.Fprintln(stderr, "ezh ssh: reconnect after restart:", err)
				return 1
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
}

func connStderr(conn io.ReadWriteCloser) string {
	if c, ok := conn.(interface{ Stderr() string }); ok {
		return c.Stderr()
	}
	return ""
}

// stringList collects a repeatable string flag.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, " ") }

func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}
