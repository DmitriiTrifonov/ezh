package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/agent"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
)

func (s *Session) registerAgents(m *rpc.Mux) {
	m.Handle(proto.MethodAgentRun, func(_ context.Context, data json.RawMessage) (any, *rpc.Error) {
		var in proto.AgentRunParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		if len(in.Command) == 0 {
			return nil, rpc.InvalidParams(errors.New("empty agent command"))
		}
		info, err := s.startAgent(in.Command)
		if err != nil {
			var rerr *rpc.Error
			if errors.As(err, &rerr) {
				return nil, rerr
			}
			return nil, rpc.Internal(err)
		}
		return proto.AgentRunResult{Agent: wireAgent(info)}, nil
	})

	m.Handle(proto.MethodAgentList, func(context.Context, json.RawMessage) (any, *rpc.Error) {
		list := s.agents.List()
		out := proto.AgentListResult{Agents: make([]proto.AgentInfo, len(list))}
		for i, info := range list {
			out.Agents[i] = wireAgent(info)
		}
		return out, nil
	})

	m.Handle(proto.MethodAgentShow, func(_ context.Context, data json.RawMessage) (any, *rpc.Error) {
		var in proto.AgentParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		if err := s.showAgent(in.ID); err != nil {
			return nil, err
		}
		return true, nil
	})

	m.Handle(proto.MethodAgentClose, func(_ context.Context, data json.RawMessage) (any, *rpc.Error) {
		var in proto.AgentParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		p, _, ok := s.agents.Get(in.ID)
		if !ok {
			return nil, rpc.InvalidParams(errors.New("unknown agent " + in.ID))
		}
		_ = p.Close()
		if !s.run(func(c *core.Core) {
			if id, active := c.ActiveTerminal(); active && id == in.ID {
				c.HideTerminal()
			}
		}) {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		s.resizeAgents()
		return true, nil
	})
}

// startAgent launches a command and shows its screen beside the editor. A
// command may finish before its first screen is shown; in that case focus
// stays in the editor, because a panel nobody can type into would look hung.
func (s *Session) startAgent(command []string) (agent.Info, error) {
	info, err := s.agents.Start(agent.Options{
		Dir:      s.dir,
		Session:  s.opts.Name,
		Command:  command,
		Env:      s.agentEnvironment(),
		OnOutput: s.agentOutput,
		OnExit:   s.agentExit,
	})
	if err != nil {
		return agent.Info{}, err
	}
	if _, latest, ok := s.agents.Get(info.ID); ok {
		info = latest
	}
	if info.Running {
		if rerr := s.showAgent(info.ID); rerr != nil {
			return info, rerr
		}
		// The process may have exited while the screen was being shown.
		if _, latest, ok := s.agents.Get(info.ID); ok && !latest.Running {
			s.run(func(c *core.Core) { c.TerminalExited(info.ID, latest.ExitCode) })
			info = latest
		}
	}
	return info, nil
}

func (s *Session) showAgent(id string) *rpc.Error {
	p, info, ok := s.agents.Get(id)
	if !ok {
		return rpc.InvalidParams(errors.New("unknown agent " + id))
	}
	frame := p.Snapshot()
	title := strings.Join(info.Command, " ")
	if !info.Running {
		switch {
		case info.ExitCode > 0:
			title += fmt.Sprintf(" [exited %d]", info.ExitCode)
		case info.ExitCode < 0:
			title += " [stopped]"
		default:
			title += " [exited]"
		}
	}
	s.invalidateClients()
	if !s.run(func(c *core.Core) {
		c.ShowTerminal(id, title, frame)
	}) {
		return rpc.Internal(errors.New("session is stopping"))
	}
	s.resizeAgents()
	return nil
}

func (s *Session) resizeAgents() {
	var sizes []core.TerminalPanelSize
	if !s.run(func(c *core.Core) {
		sizes = c.TerminalSizes()
	}) {
		return
	}
	for _, size := range sizes {
		p, info, ok := s.agents.Get(size.ID)
		if !ok || !info.Running {
			continue
		}
		w, h := p.Size()
		if w != size.Width || h != size.Height {
			_ = p.Resize(size.Width, size.Height)
		}
	}
}

func (s *Session) agentOutput(id string) {
	s.refreshAgentView(id)
}

func (s *Session) refreshAgentView(id string) {
	p, _, ok := s.agents.Get(id)
	if !ok {
		return
	}
	top := -1
	visible := false
	if !s.run(func(c *core.Core) {
		top, visible = c.TerminalViewport(id)
	}) || !visible {
		return
	}
	frame := p.SnapshotAt(top)
	s.run(func(c *core.Core) { c.UpdateTerminal(id, frame) })
}

// agentExit returns the editor to whoever was watching the agent and sends
// clients opened just to follow it back to their shell.
func (s *Session) agentExit(id string, err error) {
	s.invalidateClients()
	s.run(func(c *core.Core) { c.TerminalExited(id, exitCode(err)) })
	s.detachWatching(id)
}

// exitCode is the command's status; -1 means it was stopped by a signal, 0 a
// clean exit.
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// serveAgentRequests executes :agent commands away from the core goroutine,
// so starting a process never stalls input or rendering.
func (s *Session) serveAgentRequests() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case req := <-s.agentReqs:
			s.handleAgentRequest(req)
		}
	}
}

func (s *Session) handleAgentRequest(req core.AgentRequest) {
	switch req.Action {
	case core.AgentRun:
		s.agentRun(req.Command)
	case core.AgentList:
		s.run(func(c *core.Core) { c.Info(agentSummary(s.agents.List())) })
	case core.AgentShow:
		if err := s.showAgent(req.ID); err != nil {
			s.run(func(c *core.Core) { c.Warn(rpcText(err)) })
		}
	case core.AgentClose:
		p, _, ok := s.agents.Get(req.ID)
		if !ok {
			s.run(func(c *core.Core) { c.Warn("unknown agent " + req.ID) })
			return
		}
		_ = p.Close()
		s.run(func(c *core.Core) {
			if id, active := c.ActiveTerminal(); active && id == req.ID {
				c.HideTerminal()
			}
			c.Info("agent " + req.ID + " closed")
		})
		s.resizeAgents()
	}
}

func (s *Session) agentRun(command []string) {
	if len(command) == 0 {
		command = s.opts.Agents.Default
	}
	if len(command) == 0 {
		s.run(func(c *core.Core) {
			c.Warn("no agent command: :agent run -- <command> or set agents.default in config.toml")
		})
		return
	}
	info, err := s.startAgent(command)
	if err != nil {
		s.run(func(c *core.Core) { c.Warn("agent: " + rpcText(err)) })
		return
	}
	s.run(func(c *core.Core) {
		if info.Running {
			c.Info("agent " + info.ID + " started; F10 focuses the editor, Ctrl-q a hides the panel")
		} else {
			c.Info(fmt.Sprintf("agent %s exited (code %d); ezh agent show %s", info.ID, info.ExitCode, info.ID))
		}
	})
}

func agentSummary(list []agent.Info) string {
	if len(list) == 0 {
		return "no agents"
	}
	var b strings.Builder
	b.WriteString("agents: ")
	for i, a := range list {
		if i > 0 {
			b.WriteString(" · ")
		}
		b.WriteString(a.ID)
		if a.Running {
			b.WriteString(" running")
			continue
		}
		b.WriteString(" exited")
		if a.ExitCode != 0 {
			b.WriteByte('(')
			b.WriteString(strconv.Itoa(a.ExitCode))
			b.WriteByte(')')
		}
	}
	return b.String()
}

// rpcText is a message meant for the user, without the JSON-RPC envelope.
func rpcText(err error) string {
	var rerr *rpc.Error
	if errors.As(err, &rerr) {
		if s, ok := rerr.Data.(string); ok {
			return s
		}
		return rerr.Message
	}
	return err.Error()
}

func wireAgent(i agent.Info) proto.AgentInfo {
	return proto.AgentInfo{
		ID: i.ID, Command: i.Command, PID: i.PID, Running: i.Running,
		ExitCode: i.ExitCode, Error: i.Error, Log: i.Log,
	}
}
