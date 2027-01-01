package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/agent"
	"github.com/DmitriiTrifonov/ezh/internal/client"
	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
	"github.com/DmitriiTrifonov/ezh/internal/server"
)

func agentCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		agentUsage(stderr)
		return 2
	}
	switch args[0] {
	case "run":
		return agentRunCmd(args[1:], stdout, stderr)
	case "acp":
		return agentACPCmd(args[1:], stdout, stderr)
	case "rpc":
		return agentRPCCmd(args[1:], stdout, stderr)
	case "permissions", "permission", "perms":
		return agentPermissionsCmd(args[1:], stdout, stderr)
	case "send":
		return agentSendCmd(args[1:], stdout, stderr)
	case "wait":
		return agentWaitCmd(args[1:], stdout, stderr)
	case "status":
		return agentStatusCmd(args[1:], stdout, stderr)
	case "transcript":
		return agentTranscriptCmd(args[1:], stdout, stderr)
	case "list":
		return agentListCmd(args[1:], stdout, stderr)
	case "show":
		return agentShowCmd(args[1:], stderr)
	case "close":
		return agentCloseCmd(args[1:], stdout, stderr)
	default:
		if agent.IsPreset(args[0]) {
			return agentRunCmd(args, stdout, stderr)
		}
		agentUsage(stderr)
		return 2
	}
}

func agentRunCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	nameFlag := fs.String("session", "", "session name (default: $EZH_SESSION or the project folder name)")
	noAttach := fs.Bool("no-attach", false, "start the agent without opening its terminal panel")
	worktreeFlag := fs.String("worktree", "", "create a git worktree on this new branch and run the agent there")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	command, err := agentCommand(fs.Args())
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent run:", err)
		return 1
	}
	if len(command) == 0 {
		fmt.Fprintln(stderr, "usage: ezh agent run [--session <s>] [--no-attach] [--worktree <branch>] -- <command> [args...]")
		fmt.Fprintln(stderr, "or set agents.default = [\"command\", \"args...\"] in config.toml")
		return 2
	}
	name, cli, err := connectAgent(*nameFlag)
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent run:", err)
		return 1
	}
	var started proto.AgentRunResult
	err = agentCall(cli, proto.MethodAgentRun, proto.AgentRunParams{Command: command, Worktree: *worktreeFlag}, &started)
	cli.Close()
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent run:", err)
		return 1
	}
	fmt.Fprintf(stdout, "started %s (pid %d)\n", started.Agent.ID, started.Agent.PID)
	if started.Agent.Worktree != "" {
		fmt.Fprintf(stdout, "worktree %s on branch %s\n", started.Agent.Dir, started.Agent.Worktree)
	}
	if !started.Agent.Running {
		fmt.Fprintf(stdout, "agent %s exited (code %d)\n", started.Agent.ID, started.Agent.ExitCode)
		fmt.Fprintln(stdout, "log:", started.Agent.Log)
		return 0
	}
	if *noAttach {
		fmt.Fprintln(stdout, "log:", started.Agent.Log)
		return 0
	}
	return attachAgent(name, started.Agent.ID, stderr)
}

func agentACPCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent acp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	nameFlag := fs.String("session", "", "session name (default: $EZH_SESSION or the project folder name)")
	noAttach := fs.Bool("no-attach", false, "start the agent without opening its chat window")
	worktreeFlag := fs.String("worktree", "", "create a git worktree on this new branch and run the agent there")
	permissionsFlag := fs.String("permissions", "", "ACP permissions: ask, semi or auto (default: [agents.acp])")
	mcpProfileFlag := fs.String("mcp-profile", "", "narrow the shared MCP servers to this [mcp] profile (default: $EZH_MCP_PROFILE or [mcp] default_profile)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	command := fs.Args()
	if len(command) == 0 {
		fmt.Fprintln(stderr, "usage: ezh agent acp [--session <s>] [--no-attach] [--worktree <branch>] [--permissions ask|semi|auto] [--mcp-profile <name>] -- <command> [args...]")
		fmt.Fprintln(stderr, `for example: ezh agent acp -- kimi acp`)
		fmt.Fprintln(stderr, `or:          ezh agent acp antigravity   (runs agy acp)`)
		fmt.Fprintln(stderr, `or:          ezh agent acp agy           (same)`)
		return 2
	}
	name, cli, err := connectAgent(*nameFlag)
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent acp:", err)
		return 1
	}
	var started proto.AgentRunResult
	err = agentCall(cli, proto.MethodAgentACP, proto.AgentRunParams{
		Command: command, Worktree: *worktreeFlag, Permissions: *permissionsFlag, MCPProfile: *mcpProfileFlag,
	}, &started)
	cli.Close()
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent acp:", err)
		return 1
	}
	fmt.Fprintf(stdout, "started %s (pid %d)\n", started.Agent.ID, started.Agent.PID)
	if started.Agent.Worktree != "" {
		fmt.Fprintf(stdout, "worktree %s on branch %s\n", started.Agent.Dir, started.Agent.Worktree)
	}
	if *noAttach {
		return 0
	}
	return attachAgent(name, "", stderr)
}

func agentRPCCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent rpc", flag.ContinueOnError)
	fs.SetOutput(stderr)
	nameFlag := fs.String("session", "", "session name (default: $EZH_SESSION or the project folder name)")
	noAttach := fs.Bool("no-attach", false, "start the agent without opening its chat window")
	worktreeFlag := fs.String("worktree", "", "create a git worktree on this new branch and run the agent there")
	permissionsFlag := fs.String("permissions", "", "RPC diff review permissions: ask or auto (default: [agents.rpc])")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	command := fs.Args()
	if len(command) == 0 {
		fmt.Fprintln(stderr, "usage: ezh agent rpc [--session <s>] [--no-attach] [--worktree <branch>] [--permissions ask|auto] -- <command> [args...]")
		fmt.Fprintln(stderr, `for example: ezh agent rpc pi`)
		fmt.Fprintln(stderr, `or:          ezh agent rpc -- pi --mode rpc --no-session`)
		return 2
	}
	if *permissionsFlag != "" {
		if _, err := config.ParseRPCPermissions(*permissionsFlag); err != nil {
			fmt.Fprintln(stderr, "ezh agent rpc:", err)
			return 2
		}
	}
	name, cli, err := connectAgent(*nameFlag)
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent rpc:", err)
		return 1
	}
	var started proto.AgentRunResult
	err = agentCall(cli, proto.MethodAgentRPC, proto.AgentRunParams{
		Command: command, Worktree: *worktreeFlag, Permissions: *permissionsFlag,
	}, &started)
	cli.Close()
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent rpc:", err)
		return 1
	}
	fmt.Fprintf(stdout, "started %s (pid %d)\n", started.Agent.ID, started.Agent.PID)
	if started.Agent.Worktree != "" {
		fmt.Fprintf(stdout, "worktree %s on branch %s\n", started.Agent.Dir, started.Agent.Worktree)
	}
	if *noAttach {
		return 0
	}
	return attachAgent(name, "", stderr)
}

func agentPermissionsCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent permissions", flag.ContinueOnError)
	fs.SetOutput(stderr)
	nameFlag := fs.String("session", "", "session name (default: $EZH_SESSION or the project folder name)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	rest := fs.Args()
	if len(rest) != 2 {
		fmt.Fprintln(stderr, "usage: ezh agent permissions [--session <s>] <agent> ask|semi|auto")
		return 2
	}
	mode, err := config.ParseACPPermissions(rest[1])
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent permissions:", err)
		return 2
	}
	_, cli, err := connectAgent(*nameFlag)
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent permissions:", err)
		return 1
	}
	err = agentCall(cli, proto.MethodAgentPermissions, proto.AgentPermissionsParams{
		ID: rest[0], Permissions: mode,
	}, nil)
	cli.Close()
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent permissions:", err)
		return 1
	}
	fmt.Fprintf(stdout, "%s: permissions %s\n", rest[0], mode)
	return 0
}

func agentCommand(explicit []string) ([]string, error) {
	if len(explicit) > 0 {
		return explicit, nil
	}
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(p.ConfigFile())
	if err != nil {
		return nil, err
	}
	return cfg.Agents.Default, nil
}

func agentListCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	nameFlag := fs.String("session", "", "session name")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: ezh agent list [--session <s>]")
		return 2
	}
	_, cli, err := connectAgent(*nameFlag)
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent list:", err)
		return 1
	}
	defer cli.Close()
	var list proto.AgentListResult
	if err := agentCall(cli, proto.MethodAgentList, struct{}{}, &list); err != nil {
		fmt.Fprintln(stderr, "ezh agent list:", err)
		return 1
	}
	if len(list.Agents) == 0 {
		fmt.Fprintln(stdout, "no agents")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "AGENT\tPID\tSTATUS\tKIND\tWORKTREE\tCOMMAND")
	for _, a := range list.Agents {
		status := "running"
		if !a.Running {
			status = fmt.Sprintf("exited(%d)", a.ExitCode)
		}
		worktree := a.Worktree
		if worktree == "" {
			worktree = "-"
		}
		kind := a.Kind
		if kind == "" {
			kind = "pty"
		}
		fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%s\t%s\n", a.ID, a.PID, status, kind, worktree, strings.Join(agent.DisplayCommand(a.Command), " "))
	}
	if err := tw.Flush(); err != nil {
		fmt.Fprintln(stderr, "ezh agent list:", err)
		return 1
	}
	return 0
}

func agentShowCmd(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent show", flag.ContinueOnError)
	fs.SetOutput(stderr)
	nameFlag := fs.String("session", "", "session name")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: ezh agent show [--session <s>] <agent>")
		return 2
	}
	name, cli, err := connectAgent(*nameFlag)
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent show:", err)
		return 1
	}
	err = agentCall(cli, proto.MethodAgentShow, proto.AgentParams{ID: fs.Arg(0)}, nil)
	cli.Close()
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent show:", err)
		return 1
	}
	// `agent show` is for looking at the final screen of a finished agent, so
	// it does not detach when the agent exits.
	return attachAgent(name, "", stderr)
}

func agentCloseCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent close", flag.ContinueOnError)
	fs.SetOutput(stderr)
	nameFlag := fs.String("session", "", "session name")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: ezh agent close [--session <s>] <agent>")
		return 2
	}
	_, cli, err := connectAgent(*nameFlag)
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent close:", err)
		return 1
	}
	defer cli.Close()
	if err := agentCall(cli, proto.MethodAgentClose, proto.AgentParams{ID: fs.Arg(0)}, nil); err != nil {
		fmt.Fprintln(stderr, "ezh agent close:", err)
		return 1
	}
	fmt.Fprintln(stdout, "stopped", fs.Arg(0))
	return 0
}

func agentSendCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent send", flag.ContinueOnError)
	fs.SetOutput(stderr)
	nameFlag := fs.String("session", "", "session name (default: $EZH_SESSION or the project folder name)")
	fileFlag := fs.String("file", "", "read prompt text from a file")
	jsonFlag := fs.Bool("json", false, "print JSON output")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	rest := fs.Args()
	if len(rest) < 1 {
		fmt.Fprintln(stderr, "usage: ezh agent send [--session <s>] [--file <path>] [--json] <agent> [text...]")
		return 2
	}
	id := rest[0]
	var text string
	switch {
	case *fileFlag != "":
		data, err := os.ReadFile(*fileFlag)
		if err != nil {
			fmt.Fprintln(stderr, "ezh agent send:", err)
			return 1
		}
		text = string(data)
	case len(rest) > 1:
		text = strings.Join(rest[1:], " ")
	default:
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintln(stderr, "ezh agent send:", err)
			return 1
		}
		text = string(data)
	}
	_, cli, err := connectAgent(*nameFlag)
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent send:", err)
		return 1
	}
	defer cli.Close()
	var res proto.AgentSendResult
	if err := agentCall(cli, proto.MethodAgentSend, proto.AgentSendParams{ID: id, Text: text}, &res); err != nil {
		fmt.Fprintln(stderr, "ezh agent send:", err)
		return 1
	}
	if *jsonFlag {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(res); err != nil {
			fmt.Fprintln(stderr, "ezh agent send:", err)
			return 1
		}
		return 0
	}
	fmt.Fprintf(stdout, "%s: %s\n", res.ID, res.Status)
	return 0
}

func agentWaitCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent wait", flag.ContinueOnError)
	fs.SetOutput(stderr)
	nameFlag := fs.String("session", "", "session name (default: $EZH_SESSION or the project folder name)")
	timeoutFlag := fs.Duration("timeout", 10*time.Minute, "maximum time to wait (e.g. 5m, 30s)")
	jsonFlag := fs.Bool("json", false, "print JSON output")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: ezh agent wait [--session <s>] [--timeout <dur>] [--json] <agent>")
		return 2
	}
	_, cli, err := connectAgent(*nameFlag)
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent wait:", err)
		return 1
	}
	defer cli.Close()
	ctx, cancel := context.WithTimeout(context.Background(), *timeoutFlag+10*time.Second)
	defer cancel()
	var res proto.AgentStatusResult
	if err := cli.Call(ctx, proto.MethodAgentWait, proto.AgentWaitParams{
		ID:        fs.Arg(0),
		TimeoutMS: timeoutFlag.Milliseconds(),
	}, &res); err != nil {
		fmt.Fprintln(stderr, "ezh agent wait:", err)
		return 1
	}
	return printAgentStatus(stdout, stderr, "ezh agent wait", res, *jsonFlag)
}

func agentStatusCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	nameFlag := fs.String("session", "", "session name (default: $EZH_SESSION or the project folder name)")
	jsonFlag := fs.Bool("json", false, "print JSON output")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: ezh agent status [--session <s>] [--json] <agent>")
		return 2
	}
	_, cli, err := connectAgent(*nameFlag)
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent status:", err)
		return 1
	}
	defer cli.Close()
	var res proto.AgentStatusResult
	if err := agentCall(cli, proto.MethodAgentStatus, proto.AgentParams{ID: fs.Arg(0)}, &res); err != nil {
		fmt.Fprintln(stderr, "ezh agent status:", err)
		return 1
	}
	return printAgentStatus(stdout, stderr, "ezh agent status", res, *jsonFlag)
}

func printAgentStatus(stdout, stderr io.Writer, label string, res proto.AgentStatusResult, asJSON bool) int {
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(res); err != nil {
			fmt.Fprintln(stderr, label+":", err)
			return 1
		}
		return 0
	}
	fmt.Fprintf(stdout, "%s (%s): state=%s turns=%d in=%d out=%d cached=%d last_stop=%s last_turn_ms=%d\n",
		res.ID, res.Kind, res.State, res.Turns, res.InputTokens, res.OutputTokens, res.CachedRead, res.LastStop, res.LastTurnMS)
	if res.LastError != "" {
		fmt.Fprintf(stdout, "error: %s\n", res.LastError)
	}
	return 0
}

func agentTranscriptCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent transcript", flag.ContinueOnError)
	fs.SetOutput(stderr)
	nameFlag := fs.String("session", "", "session name (default: $EZH_SESSION or the project folder name)")
	tailFlag := fs.Int("tail", 0, "return only the last N lines (0 = all)")
	jsonFlag := fs.Bool("json", false, "print JSON output")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: ezh agent transcript [--session <s>] [--tail N] [--json] <agent>")
		return 2
	}
	_, cli, err := connectAgent(*nameFlag)
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent transcript:", err)
		return 1
	}
	defer cli.Close()
	var res proto.AgentTranscriptResult
	if err := agentCall(cli, proto.MethodAgentTranscript, proto.AgentTranscriptParams{
		ID:   fs.Arg(0),
		Tail: *tailFlag,
	}, &res); err != nil {
		fmt.Fprintln(stderr, "ezh agent transcript:", err)
		return 1
	}
	if *jsonFlag {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(res); err != nil {
			fmt.Fprintln(stderr, "ezh agent transcript:", err)
			return 1
		}
		return 0
	}
	for _, line := range res.Lines {
		fmt.Fprintln(stdout, line)
	}
	return 0
}

func connectAgent(nameFlag string) (string, *rpc.Client, error) {
	name, err := namedSession(nameFlag)
	if err != nil {
		return "", nil, err
	}
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		return "", nil, err
	}
	nc, err := server.Dial(p, name, time.Second)
	if err != nil {
		return "", nil, fmt.Errorf("no session %q is running", name)
	}
	cli := rpc.NewClient(nc)
	if err := agentCall(cli, proto.MethodInitialize, proto.InitializeParams{Protocol: proto.Version, Client: "agent-cli", Version: version}, nil); err != nil {
		cli.Close()
		return "", nil, err
	}
	return name, cli, nil
}

func agentCall(cli *rpc.Client, method string, params, result any) error {
	timeout := agentCallTimeout(method)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return cli.Call(ctx, method, params, result)
}

// agentCallTimeout gives start calls more time than quick control calls: the
// server waits for a new agent's ACP/RPC handshake (or a worktree checkout),
// and a launcher may spend several seconds on its own startup checks before it
// execs the agent.
func agentCallTimeout(method string) time.Duration {
	switch method {
	case proto.MethodAgentRun, proto.MethodAgentACP, proto.MethodAgentRPC:
		return 60 * time.Second
	default:
		return 5 * time.Second
	}
}

func attachAgent(name, agentID string, stderr io.Writer) int {
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent:", err)
		return 1
	}
	cfg, err := config.Load(p.ConfigFile())
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent:", err)
		return 1
	}
	nc, err := server.Dial(p, name, time.Second)
	if err != nil {
		fmt.Fprintln(stderr, "ezh agent:", err)
		return 1
	}
	defer nc.Close()
	if err := client.Attach(nc, client.Options{Mouse: cfg.Editor.Mouse, Agent: agentID}); err != nil && !errors.Is(err, client.ErrRestart) {
		fmt.Fprintln(stderr, "ezh agent:", err)
		return 1
	}
	return 0
}

func agentUsage(w io.Writer) {
	fmt.Fprint(w, `usage:
  ezh agent run [--session <s>] [--no-attach] [--worktree <branch>] -- <command> [args...]
  ezh agent acp [--session <s>] [--no-attach] [--worktree <branch>] [--permissions ask|semi|auto] [--mcp-profile <name>] -- <command> [args...]
  ezh agent rpc [--session <s>] [--no-attach] [--worktree <branch>] [--permissions ask|auto] -- <command> [args...]
  ezh agent antigravity      start Antigravity CLI (agy) in a panel
  ezh agent agy              same; alias for the binary name
  ezh agent pi               start Pi CLI (pi) in a panel
  ezh agent acp antigravity  start Antigravity ACP (agy acp) in a chat
  ezh agent acp agy          same; alias for the ACP form
  ezh agent rpc pi           start Pi RPC (pi --mode rpc) in a chat
  ezh agent list [--session <s>]
  ezh agent show [--session <s>] <agent>
  ezh agent close [--session <s>] <agent>
  ezh agent permissions [--session <s>] <agent> ask|semi|auto
  ezh agent send [--session <s>] [--file <path>] [--json] <agent> [text...]
  ezh agent wait [--session <s>] [--timeout <dur>] [--json] <agent>
  ezh agent status [--session <s>] [--json] <agent>
  ezh agent transcript [--session <s>] [--tail N] [--json] <agent>
`)
}
