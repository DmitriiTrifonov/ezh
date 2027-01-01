// Command ezh is a TUI IDE with vim keys, IDEA-style tooling and a
// client-server core that keeps running for AI agents after you detach.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/agent"
	"github.com/DmitriiTrifonov/ezh/internal/client"
	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	ezhmcp "github.com/DmitriiTrifonov/ezh/internal/mcp"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
	"github.com/DmitriiTrifonov/ezh/internal/server"
)

// version is set at build time: -ldflags "-X main.version=..."
var version = "dev"

var restartExecutable = func() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(exe, append([]string{exe}, os.Args[1:]...), os.Environ())
}

// planned maps not-yet-implemented subcommands to the roadmap milestone
// (docs/ARCHITECTURE.md, section 14) that delivers them.
var planned = map[string]string{}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return editor(nil, stdout, stderr)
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
	case "attach":
		return attachCmd(args[1:], stderr)
	case "start":
		return startCmd(args[1:], stdout, stderr)
	case "bridge":
		return bridgeCmd(args[1:], os.Stdin, stdout, stderr)
	case "ssh":
		return sshCmd(args[1:], stdout, stderr)
	case "mergetool":
		return mergetoolCmd(args[1:], stdout, stderr)
	case "ls":
		return listCmd(stdout, stderr)
	case "kill":
		return killCmd(args[1:], stdout, stderr)
	case "serve":
		return serveCmd(args[1:], stdout, stderr)
	case "mcp":
		return mcpCmd(args[1:], stdout, stderr)
	case "agent":
		return agentCmd(args[1:], stdout, stderr)
	case "grammar":
		return grammarCmd(args[1:], stdout, stderr)
	case "lsp":
		return lspCmd(args[1:], stdout, stderr)
	case "plugin":
		return pluginCmd(args[1:], stdout, stderr)
	case "doctor":
		return doctorCmd(stdout, stderr)
	case "clean":
		return cleanCmd(stdout, stderr)
	default:
		if m, ok := planned[cmd]; ok {
			fmt.Fprintf(stderr, "ezh %s: not implemented yet (milestone %s)\n", cmd, m)
			return 2
		}
		// Anything else is a path to open (./help opens a file called help).
		return editor(args, stdout, stderr)
	}
}

// editor attaches to the session of the file's project, starting the server
// in the background when it is not running yet.
func editor(args []string, stdout, stderr io.Writer) (code int) {
	fs := flag.NewFlagSet("ezh", flag.ContinueOnError)
	fs.SetOutput(stderr)
	keys := fs.String("keys", "", "keymap: vim or select (default: editor.keys in config.toml)")
	session := fs.String("session", "", "session name (default: the project folder name)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 1 {
		fmt.Fprintln(stderr, "ezh: one initial file; open others with :tabnew")
		return 2
	}
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh:", err)
		return 1
	}
	defer func() {
		if r := recover(); r != nil { // the client has restored the terminal by now
			code = crashed(p, nil, r, stderr)
		}
	}()
	cfg, err := config.Load(p.ConfigFile())
	if err != nil {
		fmt.Fprintln(stderr, "ezh:", err)
		return 1
	}
	path := fs.Arg(0)
	abs, dir, err := projectPath(path)
	if err != nil {
		fmt.Fprintln(stderr, "ezh:", err)
		return 1
	}
	name := *session
	if name == "" {
		name = server.NameForDir(dir)
	}
	if err := server.ValidName(name); err != nil {
		fmt.Fprintln(stderr, "ezh:", err)
		return 2
	}

	nc, err := server.Dial(p, name, 300*time.Millisecond)
	if err != nil {
		if err := startServer(p, name, abs, dir, *keys); err != nil {
			fmt.Fprintln(stderr, "ezh:", err)
			return 1
		}
		nc, err = server.WaitDial(p, name, 5*time.Second)
		if err != nil {
			fmt.Fprintf(stderr, "ezh: session %q did not start: %v (log: %s)\n", name, err, sessionLog(p, name))
			return 1
		}
	}
	for {
		err = client.Attach(nc, client.Options{Mouse: cfg.Editor.Mouse, Keys: *keys})
		_ = nc.Close()
		if !errors.Is(err, client.ErrRestart) {
			if err != nil {
				fmt.Fprintln(stderr, "ezh:", err)
				return 1
			}
			return 0
		}
		nc, err = server.WaitDial(p, name, 15*time.Second)
		if err != nil {
			fmt.Fprintf(stderr, "ezh: session %q did not restart: %v (log: %s)\n", name, err, sessionLog(p, name))
			return 1
		}
	}
}

// projectPath resolves the file and the folder whose name names the session.
func projectPath(path string) (abs, dir string, err error) {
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
	return abs, filepath.Dir(abs), nil
}

// startServer starts `ezh serve --headless` in its own session so it
// survives the terminal and this client process.
func startServer(p config.Paths, name, path, dir, keys string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find the ezh binary: %w", err)
	}
	if err := os.MkdirAll(p.Logs, 0o700); err != nil {
		return err
	}
	log, err := os.OpenFile(sessionLog(p, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()

	args := []string{"serve", "--headless", "--session", name}
	if keys != "" {
		args = append(args, "--keys", keys)
	}
	if path != "" {
		args = append(args, path)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Stdout = log
	cmd.Stderr = log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start session %q: %w", name, err)
	}
	return cmd.Process.Release()
}

func sessionLog(p config.Paths, name string) string {
	return filepath.Join(p.Logs, "session-"+name+".log")
}

func attachCmd(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("attach", flag.ContinueOnError)
	fs.SetOutput(stderr)
	keys := fs.String("keys", "", "keymap: vim or select")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 1 {
		fmt.Fprintln(stderr, "usage: ezh attach [session]")
		return 2
	}
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh attach:", err)
		return 1
	}
	name, err := sessionArg(fs.Args())
	if err != nil {
		fmt.Fprintln(stderr, "ezh attach:", err)
		return 2
	}
	cfg, err := config.Load(p.ConfigFile())
	if err != nil {
		fmt.Fprintln(stderr, "ezh attach:", err)
		return 1
	}
	nc, err := server.Dial(p, name, time.Second)
	if err != nil {
		fmt.Fprintf(stderr, "ezh attach: no session %q is running: start it with ezh [path]\n", name)
		return 1
	}
	for {
		err = client.Attach(nc, client.Options{Mouse: cfg.Editor.Mouse, Keys: *keys})
		_ = nc.Close()
		if !errors.Is(err, client.ErrRestart) {
			if err != nil {
				fmt.Fprintln(stderr, "ezh attach:", err)
				return 1
			}
			return 0
		}
		nc, err = server.WaitDial(p, name, 15*time.Second)
		if err != nil {
			fmt.Fprintf(stderr, "ezh attach: session %q did not restart: %v\n", name, err)
			return 1
		}
	}
}

// sessionArg returns the session named on the command line, from
// $EZH_SESSION, or after the current folder.
func sessionArg(args []string) (string, error) {
	var name string
	switch {
	case len(args) == 1:
		name = args[0]
	case len(args) > 1:
		return "", errors.New("too many arguments")
	case os.Getenv("EZH_SESSION") != "":
		name = os.Getenv("EZH_SESSION")
	default:
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		name = server.NameForDir(cwd)
	}
	if err := server.ValidName(name); err != nil {
		return "", err
	}
	return name, nil
}

func listCmd(stdout, stderr io.Writer) int {
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh ls:", err)
		return 1
	}
	list, err := server.List(p)
	if err != nil {
		fmt.Fprintln(stderr, "ezh ls:", err)
		return 1
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, "no sessions")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SESSION\tPID\tCLIENTS\tAGENTS\tFILE")
	for _, l := range list {
		if l.Stale {
			fmt.Fprintf(tw, "%s\t-\t-\t-\tstale: %v\n", l.Name, l.Err)
			continue
		}
		file := l.Info.Path
		if file == "" {
			file = "[scratch]"
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%s\n", l.Name, l.Info.PID, l.Info.Clients, l.Info.Agents, file)
	}
	if err := tw.Flush(); err != nil {
		fmt.Fprintln(stderr, "ezh ls:", err)
		return 1
	}
	return 0
}

func killCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: ezh kill <session>")
		return 2
	}
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh kill:", err)
		return 1
	}
	name := args[0]
	if err := server.ValidName(name); err != nil {
		fmt.Fprintln(stderr, "ezh kill:", err)
		return 2
	}
	if err := server.Kill(p, name); err != nil {
		fmt.Fprintln(stderr, "ezh kill:", err)
		return 1
	}
	fmt.Fprintf(stdout, "stopped %s\n", name)
	return 0
}

func serveCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	headless := fs.Bool("headless", false, "run without a TUI")
	nameFlag := fs.String("session", "", "session name (default: the project folder name)")
	keys := fs.String("keys", "", "keymap: vim or select (default: editor.keys in config.toml)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 1 {
		fmt.Fprintln(stderr, "ezh serve: one initial file; open others with :tabnew")
		return 2
	}
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh serve:", err)
		return 1
	}
	cfg, err := config.Load(p.ConfigFile())
	if err != nil {
		fmt.Fprintln(stderr, "ezh serve:", err)
		return 1
	}
	if *keys != "" {
		cfg.Editor.Keys = *keys
	}
	path := fs.Arg(0)
	abs, dir, err := projectPath(path)
	if err != nil {
		fmt.Fprintln(stderr, "ezh serve:", err)
		return 1
	}
	name := *nameFlag
	if name == "" {
		name = server.NameForDir(dir)
	}
	s, err := server.New(server.Options{
		Paths:      p,
		Name:       name,
		Path:       abs,
		Dir:        dir,
		Editor:     cfg.Editor,
		Agents:     cfg.Agents,
		Languages:  cfg.Languages,
		Debuggers:  cfg.Debuggers,
		Databases:  cfg.Databases,
		SpannerCG:  cfg.SpannerCG,
		MCP:        cfg.MCP,
		MCPProfile: os.Getenv("EZH_MCP_PROFILE"),
		MCPOffline: os.Getenv("EZH_MCP_OFFLINE") == "1",
		Version:    version,
		Notify:     agent.NotifySystem,
	})
	if err != nil {
		if errors.Is(err, server.ErrRunning) {
			fmt.Fprintf(stderr, "ezh serve: session %q is already running\n", name)
			return 0
		}
		fmt.Fprintln(stderr, "ezh serve:", err)
		return 1
	}
	if !*headless {
		fmt.Fprintln(stderr, "ezh serve: running headless; attach with ezh attach "+name)
	}
	fmt.Fprintf(stdout, "ezh: session %s listening on %s\n", name, s.Socket())
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := s.Serve(ctx); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(stderr, "ezh serve:", err)
		return 1
	}
	if s.Restarting() {
		if err := restartExecutable(); err != nil {
			fmt.Fprintln(stderr, "ezh serve: restart:", err)
			return 1
		}
	}
	return 0
}

func mcpCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "config" {
		return mcpConfigCmd(args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	nameFlag := fs.String("session", "", "session name (default: $EZH_SESSION or the project folder name)")
	agentFlag := fs.String("agent", "", "agent identity for policies and the action log (default: $EZH_AGENT_ID or mcp)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: ezh mcp [--session <s>] [--agent <name>]")
		return 2
	}
	agentName := *agentFlag
	if agentName == "" {
		agentName = os.Getenv("EZH_AGENT_ID")
	}
	if agentName == "" {
		agentName = "mcp"
	}
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh mcp:", err)
		return 1
	}
	name, err := namedSession(*nameFlag)
	if err != nil {
		fmt.Fprintln(stderr, "ezh mcp:", err)
		return 2
	}
	nc, err := server.Dial(p, name, time.Second)
	if err != nil {
		fmt.Fprintf(stderr, "ezh mcp: no session %q is running\n", name)
		return 1
	}
	client := rpc.NewClient(nc)
	defer client.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := client.Call(ctx, proto.MethodInitialize, proto.InitializeParams{
		Protocol: proto.Version,
		Client:   "mcp",
		Version:  version,
		Agent:    agentName,
	}, nil); err != nil {
		fmt.Fprintln(stderr, "ezh mcp:", err)
		return 1
	}
	if err := ezhmcp.Run(ctx, client, version); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, io.EOF) {
		fmt.Fprintln(stderr, "ezh mcp:", err)
		return 1
	}
	return 0
}

func mcpConfigCmd(args []string, stdout, stderr io.Writer) int {
	const usageLine = "usage: ezh mcp config [--session <s>] [--agent <name>] [--client antigravity|agy] [--server ezh|spannercg|all|<name>] [--profile <name>]"
	fs := flag.NewFlagSet("mcp config", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, usageLine) }
	nameFlag := fs.String("session", "", "session name (default: $EZH_SESSION or the project folder name)")
	agentFlag := fs.String("agent", "", "agent identity to put in the snippet")
	clientFlag := fs.String("client", "", "print setup for a known client: antigravity or agy")
	serverFlag := fs.String("server", "ezh", "MCP server(s) to include: ezh, spannercg, all or a declared [mcp.servers] name")
	profileFlag := fs.String("profile", "", "filter the shared server set by [mcp.profile] tags (--server all)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return 2
	}
	serverName := *serverFlag
	if serverName == "ezh" {
		name, err := namedSession(*nameFlag)
		if err != nil {
			fmt.Fprintln(stderr, "ezh mcp config:", err)
			return 2
		}
		client := strings.ToLower(*clientFlag)
		if client != "" && client != "generic" {
			if client != "antigravity" && client != "agy" {
				fmt.Fprintf(stderr, "ezh mcp config: unknown client %q (supported: antigravity, agy)\n", client)
				return 2
			}
			identity := *agentFlag
			if identity == "" {
				identity = "antigravity"
			}
			fmt.Fprintf(stdout, "agy mcp add ezh -- ezh mcp --session %s --agent %s\n", name, identity)
			return 0
		}
		argsOut := []string{"mcp", "--session", name}
		if *agentFlag != "" {
			argsOut = append(argsOut, "--agent", *agentFlag)
		}
		snippet := struct {
			Servers map[string]struct {
				Command string   `json:"command"`
				Args    []string `json:"args"`
			} `json:"mcpServers"`
		}{Servers: map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		}{
			"ezh": {Command: "ezh", Args: argsOut},
		}}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(snippet); err != nil {
			fmt.Fprintln(stderr, "ezh mcp config:", err)
			return 1
		}
		return 0
	}

	client := strings.ToLower(*clientFlag)
	if client != "" && client != "generic" && client != "antigravity" && client != "agy" {
		fmt.Fprintf(stderr, "ezh mcp config: unknown client %q (supported: antigravity, agy)\n", client)
		return 2
	}
	if *nameFlag != "" {
		if _, err := namedSession(*nameFlag); err != nil {
			fmt.Fprintln(stderr, "ezh mcp config:", err)
			return 2
		}
	}
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh mcp config:", err)
		return 1
	}
	cfg, err := config.Load(p.ConfigFile())
	if err != nil {
		fmt.Fprintln(stderr, "ezh mcp config:", err)
		return 1
	}
	proj, err := config.LoadProject(".")
	if err != nil {
		fmt.Fprintln(stderr, "ezh mcp config:", err)
		return 1
	}
	switch serverName {
	case "spannercg", "all":
	default:
		if _, ok := cfg.MCP.Servers[serverName]; !ok {
			if _, ok := proj.MCP.Servers[serverName]; !ok {
				fmt.Fprintf(stderr, "ezh mcp config: unknown server %q (supported: ezh, spannercg, all or a declared [mcp.servers] name)\n", serverName)
				fs.Usage()
				return 2
			}
		}
	}
	if *profileFlag != "" {
		if _, ok := cfg.MCP.Profiles[*profileFlag]; !ok {
			if _, ok := proj.MCP.Profiles[*profileFlag]; !ok {
				fmt.Fprintf(stderr, "ezh mcp config: unknown profile %q\n", *profileFlag)
				fs.Usage()
				return 2
			}
		}
	}

	// snippetServer is one mcpServers entry. The omitempty env keeps the
	// task-23 byte output for ezh (never any env) and for servers without
	// env; JSON marshals map keys sorted, so the snippet is deterministic.
	type snippetServer struct {
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env,omitempty"`
	}
	servers := map[string]any{}
	legacy := config.ResolveSpannerCG(cfg.SpannerCG, proj.SpannerCG)
	// Expand is false for snippets: $VAR/${VAR} references and the
	// {workspace} token stay verbatim, so no secret is ever expanded into
	// shell history or files (expansion happens in memory for the ACP wire
	// only, internal/server/mcp.go).
	sel := config.ResolveSel{Expand: false}
	var resolved []config.ResolvedServer
	if serverName == "all" {
		sel.Profile = *profileFlag
		resolved, err = config.ResolveMCP(cfg.MCP, proj.MCP, legacy, sel)
		if err != nil {
			fmt.Fprintln(stderr, "ezh mcp config:", err)
			return 1
		}
		name, err := namedSession(*nameFlag)
		if err != nil {
			fmt.Fprintln(stderr, "ezh mcp config:", err)
			return 2
		}
		argsOut := []string{"mcp", "--session", name}
		if *agentFlag != "" {
			argsOut = append(argsOut, "--agent", *agentFlag)
		}
		servers["ezh"] = snippetServer{Command: "ezh", Args: argsOut}
	} else {
		// A named server prints even when disabled (task-23 spannercg
		// semantics): force enabled on every layer that declares it. The
		// profile filter narrows the `all` set, never an explicit request.
		var g, pr config.MCP
		g, pr, legacy = mcpForceEnabled(cfg.MCP, proj.MCP, legacy, serverName)
		resolved, err = config.ResolveMCP(g, pr, legacy, sel)
		if err != nil {
			fmt.Fprintln(stderr, "ezh mcp config:", err)
			return 1
		}
	}
	for _, srv := range resolved {
		servers[srv.Name] = snippetServer{
			Command: srv.Command[0],
			Args:    append([]string{}, srv.Command[1:]...),
			Env:     srv.Env,
		}
	}
	snippet := struct {
		Servers map[string]any `json:"mcpServers"`
	}{Servers: servers}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(snippet); err != nil {
		fmt.Fprintln(stderr, "ezh mcp config:", err)
		return 1
	}
	return 0
}

// mcpForceEnabled prepares the [mcp] layers and the legacy [spannercg] for
// `ezh mcp config --server <name>`: it forces enabled = true on every layer
// that declares the named server so a disabled declaration still prints (the
// task-23 spannercg semantics). For "spannercg" declared nowhere, a
// synthetic legacy layer makes ResolveMCP fall back to the historical default
// command ["spannercg", "serve", "--mcp"].
func mcpForceEnabled(global, project config.MCP, legacy config.SpannerCG, name string) (config.MCP, config.MCP, config.SpannerCG) {
	enabled := true
	global.Servers = maps.Clone(global.Servers)
	if srv, ok := global.Servers[name]; ok {
		srv.Enabled = &enabled
		global.Servers[name] = srv
	}
	project.Servers = maps.Clone(project.Servers)
	if srv, ok := project.Servers[name]; ok {
		srv.Enabled = &enabled
		project.Servers[name] = srv
	}
	if name == config.SpannerCGServerName {
		if legacy.Enabled != nil || len(legacy.Command) > 0 || len(legacy.Env) > 0 || legacy.Tools != "" {
			legacy.Enabled = &enabled
		} else if _, inGlobal := global.Servers[name]; !inGlobal {
			if _, inProject := project.Servers[name]; !inProject {
				legacy = config.SpannerCG{Enabled: &enabled}
			}
		}
	}
	return global, project, legacy
}

func namedSession(name string) (string, error) {
	if name != "" {
		return name, server.ValidName(name)
	}
	return sessionArg(nil)
}

func doctorCmd(stdout, stderr io.Writer) int {
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh doctor:", err)
		return 1
	}
	problems := 0
	fmt.Fprintln(stdout, "home:", p.Home, "("+string(p.Source)+")")
	for _, e := range p.All() {
		rel, err := filepath.Rel(p.Home, e.Path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			fmt.Fprintf(stdout, "problem: %s is outside EZH_HOME: %s\n", e.Name, e.Path)
			problems++
		}
	}
	list, err := server.List(p)
	if err != nil {
		fmt.Fprintln(stderr, "ezh doctor:", err)
		return 1
	}
	for _, l := range list {
		if l.Stale {
			fmt.Fprintf(stdout, "problem: stale session files for %q: %v\n", l.Name, l.Err)
			problems++
		} else {
			fmt.Fprintf(stdout, "session %s: pid %d, clients %d\n", l.Name, l.Info.PID, l.Info.Clients)
		}
	}
	// Shared MCP check (task 24): resolve [mcp] + legacy [spannercg] the
	// same way the ACP wire does (without expansion) and list resolve
	// errors. Nothing is rewritten; migration is snippet-only guidance.
	cfg, cfgErr := config.Load(p.ConfigFile())
	if cfgErr != nil {
		fmt.Fprintf(stdout, "problem: %s: %v\n", p.ConfigFile(), cfgErr)
		problems++
	}
	proj, projErr := config.LoadProject(".")
	if projErr != nil {
		fmt.Fprintln(stdout, "problem: .ezh.toml:", projErr)
		problems++
	}
	if cfgErr == nil && projErr == nil {
		legacy := config.ResolveSpannerCG(cfg.SpannerCG, proj.SpannerCG)
		if _, err := config.ResolveMCP(cfg.MCP, proj.MCP, legacy, config.ResolveSel{Expand: false}); err != nil {
			fmt.Fprintf(stdout, "problem: %v\n", err)
			problems++
		}
		if mcpLegacySpannerCGDefined(cfg, proj) && mcpNewSpannerCGDeclared(cfg, proj) {
			fmt.Fprintln(stdout, "note: [spannercg] and [mcp.servers.spannercg] are both defined; [mcp.servers.spannercg] wins per field (legacy [spannercg] is deprecated)")
			fmt.Fprintln(stdout, "note: migrate by moving the [spannercg] settings into [mcp.servers.spannercg] and removing [spannercg]; `ezh mcp config --server spannercg` prints the merged snippet (ezh never edits agent config files)")
		}
	}
	if problems > 0 {
		return 1
	}
	fmt.Fprintln(stdout, "ok")
	return 0
}

// mcpLegacySpannerCGDefined reports whether either config layer carries a
// non-empty legacy [spannercg] section.
func mcpLegacySpannerCGDefined(cfg config.Config, proj config.Project) bool {
	for _, s := range []config.SpannerCG{cfg.SpannerCG, proj.SpannerCG} {
		if s.Enabled != nil || len(s.Command) > 0 || len(s.Env) > 0 || s.Tools != "" {
			return true
		}
	}
	return false
}

// mcpNewSpannerCGDeclared reports whether either [mcp] layer declares a
// [mcp.servers.spannercg] server.
func mcpNewSpannerCGDeclared(cfg config.Config, proj config.Project) bool {
	if _, ok := cfg.MCP.Servers[config.SpannerCGServerName]; ok {
		return true
	}
	_, ok := proj.MCP.Servers[config.SpannerCGServerName]
	return ok
}

func cleanCmd(stdout, stderr io.Writer) int {
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh clean:", err)
		return 1
	}
	ents, err := os.ReadDir(p.Cache)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(stdout, "cache is empty")
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, "ezh clean:", err)
		return 1
	}
	var freed int64
	for _, e := range ents {
		path := filepath.Join(p.Cache, e.Name())
		freed += dirSize(path)
		if err := os.RemoveAll(path); err != nil {
			fmt.Fprintf(stderr, "ezh clean: %s: %v\n", path, err)
			return 1
		}
	}
	if err := os.MkdirAll(p.Cache, 0o700); err != nil {
		fmt.Fprintln(stderr, "ezh clean:", err)
		return 1
	}
	fmt.Fprintf(stdout, "freed %s\n", humanSize(freed))
	return 0
}

func dirSize(path string) int64 {
	var n int64
	_ = filepath.WalkDir(path, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// crashed reports a panic: it keeps unsaved text when the core lives in this
// process and writes a crash log, both under EZH_HOME.
func crashed(p config.Paths, c *core.Core, r any, stderr io.Writer) int {
	stack := debug.Stack()
	fmt.Fprintf(stderr, "ezh crashed: %v\n", r)
	if c != nil {
		if f, err := c.SaveRecovery(filepath.Join(p.State, "recover")); err != nil {
			fmt.Fprintln(stderr, "ezh: could not save unsaved changes:", err)
		} else if f != "" {
			fmt.Fprintln(stderr, "ezh: unsaved changes saved to", f)
		}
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
                              attach to the project's session, or start one
  ezh attach [session]        attach to a running session
  ezh start [path]            start a headless session without attaching
  ezh bridge [--session <s>]  relay stdio to a session socket (used by ssh)
  ezh ssh [--session <s>] <host> [path]
                              attach to a session on another host over ssh
  ezh mergetool <merged>      open the 3-way view for git mergetool
  ezh ls                      list sessions, clients and files
  ezh kill <session>          stop a session
  ezh serve --headless [path] run a session without a TUI
  ezh mcp --session <s>       stdio MCP bridge for agents
  ezh mcp config --session <s> print an MCP server configuration snippet
  ezh mcp config --client antigravity|agy
                              print the agy mcp add command for Antigravity
  ezh mcp config --server ezh|spannercg|all
                              choose the MCP server(s) in the printed snippet
  ezh agent run [...] -- cmd  run an agent inside a session
  ezh agent acp [...] -- cmd  run an ACP agent in a chat window
                              (--permissions ask|semi|auto controls prompts)
  ezh agent permissions <id> ask|semi|auto
                              switch permissions of a running ACP agent
  ezh agent antigravity       start Antigravity CLI (agy) in a panel
  ezh agent agy               alias for the same command
  ezh plugin add|rm|update|sync|list
  ezh grammar fetch <lang>
  ezh lsp status              print configured language servers
  ezh lsp install <name>
  ezh where                   print every path ezh uses
  ezh doctor                  check the environment
  ezh clean                   empty the cache
  ezh version

Detach with Ctrl-q d or :detach; the session and its unsaved buffers keep
running. All files live under $EZH_HOME (default ~/.ezh).
`)
}
