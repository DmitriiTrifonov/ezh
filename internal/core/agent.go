package core

import (
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/config"
)

// AgentAction is what :agent asks the server that owns the agent hub to do.
type AgentAction uint8

const (
	AgentRun AgentAction = iota + 1
	AgentACP
	AgentRPC
	AgentList
	AgentShow
	AgentClose
	AgentLog
	AgentPermissions
)

// AgentRequest is one parsed :agent command. The core only records it; the
// server drains it with TakeAgentRequest on its core loop, because the core
// does not own the agent processes.
type AgentRequest struct {
	Action      AgentAction
	Command     []string // AgentRun: command and arguments; empty uses agents.default
	Worktree    string   // AgentRun: create this branch/worktree and run the agent there
	Permissions string   // AgentACP: initial mode; AgentPermissions: ACP mode or PTY diff-review mode
	MCPProfile  string   // AgentACP: [mcp] profile narrowing the shared MCP server set
	ID          string   // AgentShow, AgentClose, AgentPermissions
}

// TakeAgentRequest returns the pending :agent command, if any.
func (c *Core) TakeAgentRequest() (AgentRequest, bool) {
	if c.agentReq == nil {
		return AgentRequest{}, false
	}
	req := *c.agentReq
	c.agentReq = nil
	return req, true
}

const agentUsage = ":agent [run] [--worktree <branch>] [--] <command> · antigravity|agy|pi · acp [--worktree <branch>] [--permissions ask|semi|auto] [--mcp-profile <name>] -- <command> · acp antigravity|agy · rpc [--worktree <branch>] [--permissions ask|auto] -- <command> · rpc pi · permissions [<id>] ask|semi|auto · list · show <id> · log <id> · review [id] · close <id> · tile left|right|top|bottom · resize <cells> · full · hide · focus"

// agentCommand parses the text after ":agent ". With no arguments it starts
// agents.default; ":agent kimi" is shorthand for ":agent run -- kimi".
func (c *Core) agentCommand(arg string) {
	f := strings.Fields(arg)
	if len(f) > 0 && f[0] == "--" {
		f = f[1:]
	}
	if len(f) == 0 {
		c.agentReq = &AgentRequest{Action: AgentRun}
		return
	}
	switch f[0] {
	case "run", "start":
		command, worktree, ok := c.agentRunArgs(f[1:], ":agent run")
		if !ok {
			return
		}
		c.agentReq = &AgentRequest{Action: AgentRun, Command: command, Worktree: worktree}
	case "acp":
		command, worktree, permissions, mcpProfile, ok := c.agentACPArgs(f[1:])
		if !ok {
			return
		}
		if len(command) == 0 {
			c.fail("usage: :agent acp [--worktree <branch>] [--permissions ask|semi|auto] [--mcp-profile <name>] -- <command>")
			return
		}
		c.agentReq = &AgentRequest{Action: AgentACP, Command: command, Worktree: worktree, Permissions: permissions, MCPProfile: mcpProfile}
	case "rpc":
		command, worktree, permissions, ok := c.agentRPCArgs(f[1:])
		if !ok {
			return
		}
		if len(command) == 0 {
			c.fail("usage: :agent rpc [--worktree <branch>] [--permissions ask|auto] -- <command>")
			return
		}
		c.agentReq = &AgentRequest{Action: AgentRPC, Command: command, Worktree: worktree, Permissions: permissions}
	case "permissions", "permission", "perms":
		id, mode, ok := c.agentPermissionArgs(f[1:])
		if !ok {
			return
		}
		c.agentReq = &AgentRequest{Action: AgentPermissions, ID: id, Permissions: mode}
	case "list", "ls":
		if len(f) != 1 {
			c.fail("usage: :agent list")
			return
		}
		c.agentReq = &AgentRequest{Action: AgentList}
	case "show":
		if len(f) != 2 {
			c.fail("usage: :agent show <id>")
			return
		}
		c.agentReq = &AgentRequest{Action: AgentShow, ID: f[1]}
	case "log":
		if len(f) != 2 {
			c.fail("usage: :agent log <id>")
			return
		}
		c.agentReq = &AgentRequest{Action: AgentLog, ID: f[1]}
	case "review", "diff":
		if len(f) > 2 {
			c.fail("usage: :agent review [id]")
			return
		}
		id := ""
		if len(f) == 2 {
			id = f[1]
		}
		if err := c.openChangesetList(id); err != nil {
			c.fail(err.Error())
		}
	case "close", "stop":
		if len(f) != 2 {
			c.fail("usage: :agent close <id>")
			return
		}
		c.agentReq = &AgentRequest{Action: AgentClose, ID: f[1]}
	case "tile":
		if len(f) != 2 || c.SetTerminalDirection(f[1]) != nil {
			c.fail("usage: :agent tile left|right|top|bottom")
		}
	case "resize":
		if len(f) != 2 {
			c.fail("usage: :agent resize <cells>")
			return
		}
		delta, err := parseTerminalResize(f[1])
		if err != nil {
			c.fail(err.Error())
			return
		}
		c.ResizeTerminal(delta)
	case "full", "zoom":
		if len(f) != 1 {
			c.fail("usage: :agent full")
			return
		}
		if !c.ToggleTerminalFull() {
			c.fail("no visible agent panels")
		}
	case "hide":
		if len(f) != 1 {
			c.fail("usage: :agent hide")
			return
		}
		c.HideTerminal()
	case "focus":
		if len(f) != 1 || !c.FocusNextTerminal() {
			c.fail("no visible agent panels")
		}
	case "help", "?":
		c.fail(agentUsage)
	default:
		c.agentReq = &AgentRequest{Action: AgentRun, Command: f}
	}
}

// agentRunArgs strips the optional --worktree/-w flag before the command. It
// returns ok=false after reporting a usage error.
func (c *Core) agentRunArgs(args []string, usage string) (command []string, worktree string, ok bool) {
	command = args
	for len(command) > 0 {
		if command[0] == "--" {
			command = command[1:]
			break
		}
		if command[0] != "--worktree" && command[0] != "-w" {
			break
		}
		if len(command) < 2 {
			c.fail("usage: " + usage + " --worktree <branch> [--] <command>")
			return nil, "", false
		}
		worktree = command[1]
		command = command[2:]
	}
	return command, worktree, true
}

// agentPermissionArgs parses ":agent permissions [<id>] ask|semi|auto". With
// one argument it targets the chat that was opened last, which is what a user
// types after returning to the editor.
func (c *Core) agentPermissionArgs(args []string) (id, mode string, ok bool) {
	switch len(args) {
	case 1:
		id, mode = c.chat.id, args[0]
		if id == "" && c.terminal.id != "" && c.terminal.kind == panelTerminal {
			id = c.terminal.id
		}
		if id == "" {
			c.fail("no focused agent; usage: :agent permissions <id> ask|semi|auto")
			return "", "", false
		}
	case 2:
		id, mode = args[0], args[1]
	default:
		c.fail("usage: :agent permissions [<id>] ask|semi|auto")
		return "", "", false
	}
	mode, err := config.ParseACPPermissions(mode)
	if err != nil {
		c.fail(err.Error())
		return "", "", false
	}
	return id, mode, true
}

// agentACPArgs parses the optional --worktree, --permissions and --mcp-profile
// flags before an ACP command. It returns ok=false after reporting a usage
// error.
func (c *Core) agentACPArgs(args []string) (command []string, worktree, permissions, mcpProfile string, ok bool) {
	command = args
	for len(command) > 0 {
		if command[0] == "--" {
			command = command[1:]
			break
		}
		switch command[0] {
		case "--worktree", "-w":
			if len(command) < 2 {
				c.fail("usage: :agent acp [--worktree <branch>] [--permissions ask|semi|auto] -- <command>")
				return nil, "", "", "", false
			}
			worktree = command[1]
			command = command[2:]
		case "--permissions", "-p":
			if len(command) < 2 {
				c.fail("usage: :agent acp [--permissions ask|semi|auto] -- <command>")
				return nil, "", "", "", false
			}
			mode, err := config.ParseACPPermissions(command[1])
			if err != nil {
				c.fail(err.Error())
				return nil, "", "", "", false
			}
			permissions = mode
			command = command[2:]
		case "--mcp-profile":
			if len(command) < 2 {
				c.fail("usage: :agent acp --mcp-profile <name> -- <command>")
				return nil, "", "", "", false
			}
			mcpProfile = command[1]
			command = command[2:]
		default:
			return command, worktree, permissions, mcpProfile, true
		}
	}
	return command, worktree, permissions, mcpProfile, true
}

// agentRPCArgs parses the optional --worktree and --permissions flags before a
// Pi-style RPC command. It returns ok=false after reporting a usage error.
func (c *Core) agentRPCArgs(args []string) (command []string, worktree, permissions string, ok bool) {
	command = args
	for len(command) > 0 {
		if command[0] == "--" {
			command = command[1:]
			break
		}
		switch command[0] {
		case "--worktree", "-w":
			if len(command) < 2 {
				c.fail("usage: :agent rpc [--worktree <branch>] [--permissions ask|auto] -- <command>")
				return nil, "", "", false
			}
			worktree = command[1]
			command = command[2:]
		case "--mcp-profile":
			// Stage 1 keeps :agent rpc without an MCP surface; the flag is
			// ACP-only (:agent acp) until the Stage 2 proxy lands.
			c.fail(":agent rpc does not accept --mcp-profile (ACP-only; see :agent acp)")
			return nil, "", "", false
		case "--permissions", "-p":
			if len(command) < 2 {
				c.fail("usage: :agent rpc [--permissions ask|auto] -- <command>")
				return nil, "", "", false
			}
			mode, err := config.ParseRPCPermissions(command[1])
			if err != nil {
				c.fail(err.Error())
				return nil, "", "", false
			}
			permissions = mode
			command = command[2:]
		default:
			return command, worktree, permissions, true
		}
	}
	return command, worktree, permissions, true
}
