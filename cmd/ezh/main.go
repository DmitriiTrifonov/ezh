// Command ezh is a TUI IDE with vim keys, IDEA-style tooling and a
// client-server core that keeps running for AI agents after you detach.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/client"
	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
)

// version is set at build time: -ldflags "-X main.version=..."
var version = "dev"

// planned maps not-yet-implemented subcommands to the roadmap milestone
// (docs/ARCHITECTURE.md, section 14) that delivers them.
var planned = map[string]string{
	"attach":  "M1",
	"ls":      "M1",
	"kill":    "M1",
	"serve":   "M1",
	"doctor":  "M1",
	"clean":   "M1",
	"mcp":     "M2",
	"agent":   "M2",
	"grammar": "M3",
	"lsp":     "M4",
	"plugin":  "M7",
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return editor(args, stderr)
	}

	switch cmd := args[0]; cmd {
	case "help", "-h", "--help":
		usage(stdout)
		return 0
	case "version", "-v", "--version":
		fmt.Fprintln(stdout, "ezh", version)
		return 0
	case "where":
		return where(stdout, stderr)
	default:
		if m, ok := planned[cmd]; ok {
			fmt.Fprintf(stderr, "ezh %s: not implemented yet (milestone %s)\n", cmd, m)
			return 2
		}
		// Anything else is a path to open (./help opens a file called help).
		return editor(args, stderr)
	}
}

// editor runs the editor in this terminal. Until M1 it runs in-process:
// quitting ends the session.
func editor(args []string, stderr io.Writer) (code int) {
	fs := flag.NewFlagSet("ezh", flag.ContinueOnError)
	fs.SetOutput(stderr)
	keys := fs.String("keys", "", "keymap: vim or select (default: editor.keys in config.toml)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 1 {
		fmt.Fprintln(stderr, "ezh: one file at a time until the IDE shell (milestone M3)")
		return 2
	}
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh:", err)
		return 1
	}
	cfg, err := config.Load(p.ConfigFile())
	if err != nil {
		fmt.Fprintln(stderr, "ezh:", err)
		return 1
	}
	if *keys != "" {
		cfg.Editor.Keys = *keys
	}
	c, err := core.New(cfg.Editor, fs.Arg(0))
	if err != nil {
		fmt.Fprintln(stderr, "ezh:", err)
		return 1
	}
	defer func() {
		if r := recover(); r != nil { // the client has restored the terminal by now
			code = crashed(p, c, r, stderr)
		}
	}()
	if err := client.Run(c, client.Options{Mouse: cfg.Editor.Mouse}); err != nil {
		fmt.Fprintln(stderr, "ezh:", err)
		return 1
	}
	return 0
}

// crashed reports a panic: it keeps unsaved text and writes a crash log,
// both under EZH_HOME.
func crashed(p config.Paths, c *core.Core, r any, stderr io.Writer) int {
	stack := debug.Stack()
	fmt.Fprintf(stderr, "ezh crashed: %v\n", r)
	if f, err := c.SaveRecovery(filepath.Join(p.State, "recover")); err != nil {
		fmt.Fprintln(stderr, "ezh: could not save unsaved changes:", err)
	} else if f != "" {
		fmt.Fprintln(stderr, "ezh: unsaved changes saved to", f)
	}
	if err := os.MkdirAll(p.Logs, 0o700); err == nil {
		log := filepath.Join(p.Logs, "crash-"+time.Now().Format("20060102-150405")+".log")
		body := fmt.Sprintf("ezh %s\npanic: %v\n\n%s", version, r, stack)
		if os.WriteFile(log, []byte(body), 0o600) == nil {
			fmt.Fprintln(stderr, "ezh: crash log:", log)
			return 3
		}
	}
	stderr.Write(stack)
	return 3
}

func where(stdout, stderr io.Writer) int {
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh where:", err)
		return 1
	}
	fmt.Fprintf(stdout, "%-11s %s\n", "source", p.Source)
	for _, e := range p.All() {
		fmt.Fprintf(stdout, "%-11s %s\n", e.Name, e.Path)
	}
	fmt.Fprintf(stdout, "%-11s %s\n", "config.toml", p.ConfigFile())
	return 0
}

func usage(w io.Writer) {
	fmt.Fprint(w, `ezh — TUI IDE: vim + IDEA, built for AI agents

Usage:
  ezh [--keys vim|select] [file]
                              edit a file (M0: one file, in-process;
                              M1: attach to the project's session)
  ezh attach [session]        attach to a running session
  ezh ls                      list sessions, clients and agents
  ezh kill <session>          stop a session
  ezh serve --headless [path] run a session without a TUI
  ezh mcp --session <s>       stdio MCP bridge for agents
  ezh agent run [...] -- cmd  run an agent inside a session
  ezh plugin add|rm|update|sync|list
  ezh grammar fetch <lang>
  ezh lsp install <name>
  ezh where                   print every path ezh uses
  ezh doctor                  check the environment
  ezh clean                   empty the cache
  ezh version

All files live under $EZH_HOME (default ~/.ezh).
`)
}
