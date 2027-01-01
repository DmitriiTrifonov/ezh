package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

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
		var (
			info agent.Info
			err  error
		)
		if in.Worktree != "" {
			info, err = s.startAgentInWorktree(in.Command, in.Worktree)
		} else {
			info, err = s.startAgent(in.Command)
		}
		if err != nil {
			var rerr *rpc.Error
			if errors.As(err, &rerr) {
				return nil, rerr
			}
			return nil, rpc.Internal(err)
		}
		return proto.AgentRunResult{Agent: wireAgent(info)}, nil
	})

	m.Handle(proto.MethodAgentACP, func(_ context.Context, data json.RawMessage) (any, *rpc.Error) {
		var in proto.AgentRunParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		info, err := s.startACPAgent(in.Command, in.Worktree, in.Permissions, in.MCPProfile)
		if err != nil {
			var rerr *rpc.Error
			if errors.As(err, &rerr) {
				return nil, rerr
			}
			return nil, rpc.InvalidParams(errors.New(rpcText(err)))
		}
		return proto.AgentRunResult{Agent: wireAgent(info)}, nil
	})

	m.Handle(proto.MethodAgentRPC, func(_ context.Context, data json.RawMessage) (any, *rpc.Error) {
		var in proto.AgentRunParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		info, err := s.startRPCAgent(in.Command, in.Worktree, in.Permissions)
		if err != nil {
			var rerr *rpc.Error
			if errors.As(err, &rerr) {
				return nil, rerr
			}
			return nil, rpc.InvalidParams(errors.New(rpcText(err)))
		}
		return proto.AgentRunResult{Agent: wireAgent(info)}, nil
	})

	m.Handle(proto.MethodAgentList, func(context.Context, json.RawMessage) (any, *rpc.Error) {
		list := s.allAgents()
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
			if s.acpAgent(in.ID) != nil {
				if err := s.closeACPAgent(in.ID); err != nil {
					return nil, rpc.Internal(err)
				}
				return true, nil
			}
			if s.rpcAgent(in.ID) != nil {
				if err := s.closeRPCAgent(in.ID); err != nil {
					return nil, rpc.Internal(err)
				}
				return true, nil
			}
			return nil, rpc.InvalidParams(errors.New("unknown agent " + in.ID))
		}
		_ = p.Close()
		s.invalidateClients()
		if !s.run(func(c *core.Core) {
			c.CloseTerminal(in.ID)
		}) {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		s.resizeAgents()
		s.syncAgentStatus()
		return true, nil
	})

	m.Handle(proto.MethodAgentPermissions, func(_ context.Context, data json.RawMessage) (any, *rpc.Error) {
		var in proto.AgentPermissionsParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		if err := s.setAgentPermissions(in.ID, in.Permissions); err != nil {
			return nil, rpc.InvalidParams(errors.New(rpcText(err)))
		}
		return true, nil
	})

	m.Handle(proto.MethodAgentSend, func(_ context.Context, data json.RawMessage) (any, *rpc.Error) {
		var in proto.AgentSendParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		res, err := s.sendAgentPrompt(in.ID, in.Text)
		if err != nil {
			return nil, rpc.InvalidParams(errors.New(rpcText(err)))
		}
		return res, nil
	})

	m.Handle(proto.MethodAgentWait, func(ctx context.Context, data json.RawMessage) (any, *rpc.Error) {
		var in proto.AgentWaitParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		timeout := time.Duration(in.TimeoutMS) * time.Millisecond
		res, err := s.waitAgentIdle(ctx, in.ID, timeout)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return nil, rpc.Internal(fmt.Errorf("timed out waiting for agent %s", in.ID))
			}
			return nil, rpc.InvalidParams(errors.New(rpcText(err)))
		}
		return res, nil
	})

	m.Handle(proto.MethodAgentStatus, func(_ context.Context, data json.RawMessage) (any, *rpc.Error) {
		var in proto.AgentParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		res, err := s.agentStatus(in.ID)
		if err != nil {
			return nil, rpc.InvalidParams(errors.New(rpcText(err)))
		}
		return res, nil
	})

	m.Handle(proto.MethodAgentTranscript, func(_ context.Context, data json.RawMessage) (any, *rpc.Error) {
		var in proto.AgentTranscriptParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		res, err := s.agentTranscript(in.ID, in.Tail)
		if err != nil {
			return nil, rpc.InvalidParams(errors.New(rpcText(err)))
		}
		return res, nil
	})
}

// startAgent launches a command in the session root and shows its screen
// beside the editor. A command may finish before its first screen is shown; in
// that case focus stays in the editor, because a panel nobody can type into
// would look hung.
func (s *Session) startAgent(command []string) (agent.Info, error) {
	return s.startAgentIn(command, s.dir, "")
}

// startAgentIn is startAgent with an explicit working directory and optional
// worktree branch, used for worktree-isolated agents.
func (s *Session) startAgentIn(command []string, dir, worktree string) (agent.Info, error) {
	command = agent.Resolve(command, false)
	info, err := s.agents.Start(agent.Options{
		Dir:      dir,
		Worktree: worktree,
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
	s.syncAgentStatus()
	return info, nil
}

// startAgentInWorktree creates an isolated worktree on a new branch and starts
// the agent there. The branch and the worktree stay after the agent exits so
// the human can review or merge the result.
func (s *Session) startAgentInWorktree(command []string, name string) (agent.Info, error) {
	dir, err := s.createWorktree(name)
	if err != nil {
		return agent.Info{}, err
	}
	info, err := s.startAgentIn(command, dir, name)
	if err != nil {
		return info, err
	}
	s.journal.Append(agent.Entry{Agent: info.ID, Method: "agent.worktree", Detail: name + " " + dir, Result: "ok"})
	s.run(func(c *core.Core) {
		c.Info("agent " + info.ID + " works in worktree " + dir + " on branch " + name)
	})
	return info, nil
}

// createWorktree makes an isolated worktree on a new branch and returns its
// directory. Both the branch and the directory stay after the agent exits so
// the human can review or merge the result.
func (s *Session) createWorktree(name string) (string, error) {
	if s.git == nil {
		return "", errors.New("the session is not inside a git repository")
	}
	dir, err := s.worktreeDir(name)
	if err != nil {
		return "", rpc.InvalidParams(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.git.WorktreeAdd(ctx, dir, name, true); err != nil {
		return "", rpc.InvalidParams(fmt.Errorf("create worktree %q: %w", name, err))
	}
	return dir, nil
}

// worktreeDir maps a branch name to a directory below state/worktrees. The
// slash of a branch such as feature/x becomes a dash in the path; anything
// outside letters, digits, '.', '_', '-' and '/' is rejected, so the path can
// never leave EZH_HOME.
func (s *Session) worktreeDir(name string) (string, error) {
	if name == "" || strings.HasPrefix(name, "-") || strings.Contains(name, "..") ||
		strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") {
		return "", fmt.Errorf("invalid worktree name %q", name)
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '.', r == '_', r == '-', r == '/':
		default:
			return "", fmt.Errorf("invalid worktree name %q: use letters, digits, '.', '_', '-' or '/'", name)
		}
	}
	slug := strings.ReplaceAll(name, "/", "-")
	dir := filepath.Join(s.opts.Paths.State, "worktrees", agent.SanitizeName(s.opts.Name), slug)
	if !strings.HasPrefix(dir, s.opts.Paths.State+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid worktree name %q", name)
	}
	return dir, nil
}

func (s *Session) showAgent(id string) *rpc.Error {
	if a := s.acpAgent(id); a != nil {
		s.showChat(a)
		return nil
	}
	if r := s.rpcAgent(id); r != nil {
		s.showRPCChat(r)
		return nil
	}
	p, info, ok := s.agents.Get(id)
	if !ok {
		return rpc.InvalidParams(errors.New("unknown agent " + id))
	}
	frame := p.Snapshot()
	title := strings.Join(agent.DisplayCommand(info.Command), " ")
	if info.Worktree != "" {
		title += " @" + info.Worktree
	}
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
		// A hidden or collapsed panel has no size; never turn that into a
		// zero-dimension resize, because terminal applications reject it.
		if size.Width <= 0 || size.Height <= 0 {
			continue
		}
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
	s.acpMu.Lock()
	delete(s.ptyAuto, id)
	s.acpMu.Unlock()
	s.invalidateClients()
	s.run(func(c *core.Core) { c.TerminalExited(id, exitCode(err)) })
	s.syncAgentStatus()
	s.notifyUser("ezh: agent "+id+" finished", fmt.Sprintf("exit code %d", exitCode(err)))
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
		s.agentRun(req.Command, req.Worktree)
	case core.AgentACP:
		s.acpRun(req.Command, req.Worktree, req.Permissions, req.MCPProfile)
	case core.AgentRPC:
		s.rpcRun(req.Command, req.Worktree, req.Permissions)
	case core.AgentList:
		s.run(func(c *core.Core) { c.Info(agentSummary(s.allAgents())) })
	case core.AgentShow:
		if err := s.showAgent(req.ID); err != nil {
			s.run(func(c *core.Core) { c.Warn(rpcText(err)) })
		}
	case core.AgentLog:
		text, err := s.journal.Read(req.ID)
		if err != nil {
			s.run(func(c *core.Core) { c.Warn("no action log for " + req.ID) })
			return
		}
		s.run(func(c *core.Core) { c.ShowScratch("[agent log "+req.ID+"]", text) })
	case core.AgentPermissions:
		if err := s.setAgentPermissions(req.ID, req.Permissions); err != nil {
			s.run(func(c *core.Core) { c.Warn("agent: " + rpcText(err)) })
			return
		}
		s.run(func(c *core.Core) {
			c.Info("agent " + req.ID + ": permissions " + req.Permissions)
		})
	case core.AgentClose:
		p, _, ok := s.agents.Get(req.ID)
		if !ok {
			if s.acpAgent(req.ID) != nil {
				_ = s.closeACPAgent(req.ID)
				s.run(func(c *core.Core) { c.Info("agent " + req.ID + " closed") })
				return
			}
			if s.rpcAgent(req.ID) != nil {
				_ = s.closeRPCAgent(req.ID)
				s.run(func(c *core.Core) { c.Info("agent " + req.ID + " closed") })
				return
			}
			s.run(func(c *core.Core) { c.Warn("unknown agent " + req.ID) })
			return
		}
		_ = p.Close()
		s.invalidateClients()
		s.run(func(c *core.Core) {
			c.CloseTerminal(req.ID)
			c.Info("agent " + req.ID + " closed")
		})
		s.resizeAgents()
		s.syncAgentStatus()
	}
}

// acpRun starts an ACP agent from :agent acp. mcpProfile narrows the shared
// MCP server set to one [mcp] profile; empty uses the session default.
func (s *Session) acpRun(command []string, worktree, permissions, mcpProfile string) {
	if len(command) == 0 {
		s.run(func(c *core.Core) {
			c.Warn("usage: :agent acp [--worktree <branch>] [--permissions ask|semi|auto] [--mcp-profile <name>] -- <command>")
		})
		return
	}
	info, err := s.startACPAgent(command, worktree, permissions, mcpProfile)
	if err != nil {
		s.run(func(c *core.Core) { c.Warn("agent: " + rpcText(err)) })
		return
	}
	s.run(func(c *core.Core) {
		c.Info("ACP agent " + info.ID + " started; type a prompt in its chat window")
	})
}

// rpcRun starts a Pi-style JSONL RPC agent from :agent rpc.
func (s *Session) rpcRun(command []string, worktree, permissions string) {
	if len(command) == 0 {
		s.run(func(c *core.Core) {
			c.Warn("usage: :agent rpc [--worktree <branch>] [--permissions ask|auto] -- <command>")
		})
		return
	}
	info, err := s.startRPCAgent(command, worktree, permissions)
	if err != nil {
		s.run(func(c *core.Core) { c.Warn("agent: " + rpcText(err)) })
		return
	}
	s.run(func(c *core.Core) {
		c.Info("RPC agent " + info.ID + " started; type a prompt in its chat window")
	})
}

func (s *Session) agentRun(command []string, worktree string) {
	if len(command) == 0 {
		command = s.opts.Agents.Default
	}
	if len(command) == 0 {
		s.run(func(c *core.Core) {
			c.Warn("no agent command: :agent run -- <command> or set agents.default in config.toml")
		})
		return
	}
	var (
		info agent.Info
		err  error
	)
	if worktree != "" {
		info, err = s.startAgentInWorktree(command, worktree)
	} else {
		info, err = s.startAgent(command)
	}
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
		if a.Kind == "acp" || a.Kind == "rpc" {
			b.WriteString(" [" + a.Kind)
			if a.Permissions != "" {
				b.WriteString(" " + a.Permissions)
			}
			b.WriteString("]")
		}
		if a.Worktree != "" {
			b.WriteString(" @")
			b.WriteString(a.Worktree)
		}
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
		ID: i.ID, Kind: i.Kind, Command: i.Command, Dir: i.Dir, Worktree: i.Worktree,
		Permissions: i.Permissions, PID: i.PID, Running: i.Running,
		ExitCode: i.ExitCode, Error: i.Error, Log: i.Log,
	}
}
