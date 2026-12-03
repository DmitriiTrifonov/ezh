// Command ezh is a TUI IDE with vim keys, IDEA-style tooling and a
// client-server core that keeps running for AI agents after you detach.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/DmitriiTrifonov/ezh/internal/config"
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
		fmt.Fprintln(stderr, "ezh: the editor is not implemented yet (milestone M0); try `ezh help`")
		return 2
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
		// Anything else is a path to open, handled by the editor (M0).
		fmt.Fprintf(stderr, "ezh: cannot open %q: the editor is not implemented yet (milestone M0)\n", cmd)
		return 2
	}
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
  ezh [path]                  open a project (attach to its session or start one)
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
