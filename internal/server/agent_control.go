package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

func (s *Session) agentStatus(id string) (proto.AgentStatusResult, error) {
	if a := s.acpAgent(id); a != nil {
		return a.statusSnapshot(), nil
	}
	if r := s.rpcAgent(id); r != nil {
		return r.statusSnapshot(), nil
	}
	if _, info, ok := s.agents.Get(id); ok {
		state := "running"
		if !info.Running {
			state = "exited"
		}
		return proto.AgentStatusResult{
			ID:       info.ID,
			Kind:     "pty",
			Command:  append([]string(nil), info.Command...),
			Dir:      info.Dir,
			Worktree: info.Worktree,
			PID:      info.PID,
			Running:  info.Running,
			ExitCode: info.ExitCode,
			Busy:     info.Running,
			State:    state,
			Log:      info.Log,
		}, nil
	}
	return proto.AgentStatusResult{}, fmt.Errorf("unknown agent %s", id)
}

func (a *acpAgent) statusSnapshot() proto.AgentStatusResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	modelLabel, effortLabel := a.currentModelEffortLocked()
	busy := a.busy || a.dispatching
	state := "idle"
	if a.closed {
		state = "exited"
		busy = false
	} else if a.usage.activeTask != "" {
		state = a.usage.activeTask
	} else if busy {
		state = "working"
	}
	logPath := ""
	if a.log != nil {
		logPath = a.log.Name()
	} else if a.s != nil {
		logPath = filepath.Join(a.s.opts.Paths.State, "agents", a.id+".log")
	}
	return proto.AgentStatusResult{
		ID:            a.id,
		Kind:          "acp",
		Command:       append([]string(nil), a.command...),
		Dir:           a.dir,
		Worktree:      a.worktree,
		Permissions:   a.permissions,
		PID:           a.cli.PID(),
		Running:       !a.closed,
		ExitCode:      a.exitCode,
		Busy:          busy,
		State:         state,
		Model:         modelLabel,
		Effort:        effortLabel,
		Turns:         a.usage.turns,
		Compactions:   a.usage.compactions,
		ContextUsed:   a.usage.contextUsed,
		ContextSize:   a.usage.contextSize,
		InputTokens:   a.usage.totalInput,
		OutputTokens:  a.usage.totalOutput,
		ThoughtTokens: a.usage.totalThought,
		CachedRead:    a.usage.totalCachedRead,
		CachedWrite:   a.usage.totalCachedWrite,
		TotalTokens:   a.usage.totalTokens,
		CostAmount:    a.usage.costAmount,
		CostCurrency:  a.usage.costCurrency,
		LastStop:      a.lastStop,
		LastError:     a.lastErr,
		LastTurnMS:    a.lastTurnDur.Milliseconds(),
		Log:           logPath,
	}
}

func (r *piRPCAgent) statusSnapshot() proto.AgentStatusResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	modelLabel, effortLabel := r.currentModelEffortLocked()
	busy := r.busy || r.dispatching
	state := "idle"
	if r.closed {
		state = "exited"
		busy = false
	} else if r.usage.activeTask != "" {
		state = r.usage.activeTask
	} else if busy {
		state = "working"
	}
	logPath := ""
	if r.log != nil {
		logPath = r.log.Name()
	} else if r.s != nil {
		logPath = filepath.Join(r.s.opts.Paths.State, "agents", r.id+".log")
	}
	return proto.AgentStatusResult{
		ID:            r.id,
		Kind:          "rpc",
		Command:       append([]string(nil), r.command...),
		Dir:           r.dir,
		Worktree:      r.worktree,
		Permissions:   r.permissions,
		PID:           r.cli.PID(),
		Running:       !r.closed,
		ExitCode:      r.exitCode,
		Busy:          busy,
		State:         state,
		Model:         modelLabel,
		Effort:        effortLabel,
		Turns:         r.usage.turns,
		Compactions:   r.usage.compactions,
		ContextUsed:   r.usage.contextUsed,
		ContextSize:   r.usage.contextSize,
		InputTokens:   r.usage.totalInput,
		OutputTokens:  r.usage.totalOutput,
		ThoughtTokens: r.usage.totalThought,
		CachedRead:    r.usage.totalCachedRead,
		CachedWrite:   r.usage.totalCachedWrite,
		TotalTokens:   r.usage.totalTokens,
		CostAmount:    r.usage.costAmount,
		CostCurrency:  r.usage.costCurrency,
		LastStop:      r.lastStop,
		LastError:     r.lastAssistantErr,
		LastTurnMS:    r.lastTurnDur.Milliseconds(),
		Log:           logPath,
	}
}

func (s *Session) sendAgentPrompt(id, text string) (proto.AgentSendResult, error) {
	if strings.TrimSpace(text) == "" {
		return proto.AgentSendResult{}, errors.New("empty prompt")
	}
	if a := s.acpAgent(id); a != nil {
		a.mu.Lock()
		if a.closed {
			a.mu.Unlock()
			return proto.AgentSendResult{}, fmt.Errorf("agent %s has exited", id)
		}
		if a.busy || a.dispatching {
			a.mu.Unlock()
			return proto.AgentSendResult{}, fmt.Errorf("agent %s is busy", id)
		}
		turns := a.usage.turns
		a.dispatching = true
		a.mu.Unlock()
		go func() {
			defer func() {
				a.mu.Lock()
				a.dispatching = false
				a.mu.Unlock()
			}()
			a.promptWithEcho(text, true)
		}()
		return proto.AgentSendResult{ID: id, Kind: "acp", Turns: turns, Status: "dispatched"}, nil
	}
	if r := s.rpcAgent(id); r != nil {
		if kind, body, ok := parseQueueCommand(text); ok {
			r.mu.Lock()
			closed := r.closed
			turns := r.usage.turns
			r.mu.Unlock()
			if closed {
				return proto.AgentSendResult{}, fmt.Errorf("agent %s has exited", id)
			}
			go r.queueMessage(kind, body)
			return proto.AgentSendResult{ID: id, Kind: "rpc", Turns: turns, Status: "queued"}, nil
		}
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return proto.AgentSendResult{}, fmt.Errorf("agent %s has exited", id)
		}
		if r.busy || r.dispatching {
			r.mu.Unlock()
			return proto.AgentSendResult{}, fmt.Errorf("agent %s is busy", id)
		}
		turns := r.usage.turns
		r.dispatching = true
		r.mu.Unlock()
		go func() {
			defer func() {
				r.mu.Lock()
				r.dispatching = false
				r.mu.Unlock()
			}()
			r.prompt(text)
		}()
		return proto.AgentSendResult{ID: id, Kind: "rpc", Turns: turns, Status: "dispatched"}, nil
	}
	if _, _, ok := s.agents.Get(id); ok {
		return proto.AgentSendResult{}, fmt.Errorf("agent %s is a PTY agent; send supports only acp and rpc", id)
	}
	return proto.AgentSendResult{}, fmt.Errorf("unknown agent %s", id)
}

func (s *Session) agentTranscript(id string, tail int) (proto.AgentTranscriptResult, error) {
	if a := s.acpAgent(id); a != nil {
		a.mu.Lock()
		lines := append([]string(nil), a.lines...)
		a.mu.Unlock()
		if tail > 0 && len(lines) > tail {
			lines = lines[len(lines)-tail:]
		}
		return proto.AgentTranscriptResult{ID: id, Kind: "acp", Lines: lines}, nil
	}
	if r := s.rpcAgent(id); r != nil {
		r.mu.Lock()
		lines := append([]string(nil), r.lines...)
		r.mu.Unlock()
		if tail > 0 && len(lines) > tail {
			lines = lines[len(lines)-tail:]
		}
		return proto.AgentTranscriptResult{ID: id, Kind: "rpc", Lines: lines}, nil
	}
	if _, _, ok := s.agents.Get(id); ok {
		return proto.AgentTranscriptResult{}, fmt.Errorf("agent %s is a PTY agent; transcript supports only acp and rpc", id)
	}
	return proto.AgentTranscriptResult{}, fmt.Errorf("unknown agent %s", id)
}

func (s *Session) waitAgentIdle(ctx context.Context, id string, timeout time.Duration) (proto.AgentStatusResult, error) {
	if _, err := s.agentStatus(id); err != nil {
		return proto.AgentStatusResult{}, err
	}
	waitCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		waitCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		st, err := s.agentStatus(id)
		if err != nil {
			return proto.AgentStatusResult{}, err
		}
		if !st.Running || !st.Busy {
			return st, nil
		}
		select {
		case <-waitCtx.Done():
			return st, waitCtx.Err()
		case <-ticker.C:
		}
	}
}
