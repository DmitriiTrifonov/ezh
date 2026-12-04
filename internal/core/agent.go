package core

import "strings"

// AgentAction is what :agent asks the server that owns the agent hub to do.
type AgentAction uint8

const (
	AgentRun AgentAction = iota + 1
	AgentList
	AgentShow
	AgentClose
)

// AgentRequest is one parsed :agent command. The core only records it; the
// server drains it with TakeAgentRequest on its core loop, because the core
// does not own the agent processes.
type AgentRequest struct {
	Action  AgentAction
	Command []string // AgentRun: command and arguments; empty uses agents.default
	ID      string   // AgentShow, AgentClose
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

const agentUsage = ":agent [run] [--] <command> · list · show <id> · close <id> · tile left|right|top|bottom · resize <cells> · full · hide · focus"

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
		command := f[1:]
		if len(command) > 0 && command[0] == "--" {
			command = command[1:]
		}
		c.agentReq = &AgentRequest{Action: AgentRun, Command: command}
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
