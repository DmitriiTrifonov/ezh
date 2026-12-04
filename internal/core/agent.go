package core

import "strings"

// AgentAction is what :agent asks the server that owns the agent hub to do.
type AgentAction uint8

const (
	AgentRun AgentAction = iota + 1
	AgentACP
	AgentList
	AgentShow
	AgentClose
	AgentLog
)

// AgentRequest is one parsed :agent command. The core only records it; the
// server drains it with TakeAgentRequest on its core loop, because the core
// does not own the agent processes.
type AgentRequest struct {
	Action   AgentAction
	Command  []string // AgentRun: command and arguments; empty uses agents.default
	Worktree string   // AgentRun: create this branch/worktree and run the agent there
	ID       string   // AgentShow, AgentClose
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

const agentUsage = ":agent [run] [--worktree <branch>] [--] <command> · acp [--worktree <branch>] -- <command> · list · show <id> · log <id> · review [id] · close <id> · tile left|right|top|bottom · resize <cells> · full · hide · focus"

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
		command, worktree, ok := c.agentRunArgs(f[1:], ":agent acp")
		if !ok {
			return
		}
		if len(command) == 0 {
			c.fail("usage: :agent acp [--worktree <branch>] -- <command>")
			return
		}
		c.agentReq = &AgentRequest{Action: AgentACP, Command: command, Worktree: worktree}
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
		if _, err := c.OpenChangeset(id); err != nil {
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
