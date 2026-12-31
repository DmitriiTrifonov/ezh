package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/agent"
	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/pirpc"
)

type piSettled struct {
	aborted bool
}

// piRPCAgent is one Pi JSONL RPC conversation owned by the session. Its
// transcript lives on the server (like acpAgent) so hiding/reopening the chat
// tile or detaching the TUI never loses history.
type piRPCAgent struct {
	s            *Session
	id           string
	title        string
	command      []string
	dir          string
	worktree     string
	permissions  string
	replyNewline bool
	cli          *pirpc.Session
	log          *os.File

	mu sync.Mutex
	// cfgMu serializes config commands (/model, /effort), which run in
	// their own goroutines: a second one must wait for the first to
	// finish instead of being dropped by the busy check.
	cfgMu            sync.Mutex
	lines            []string
	busy             bool
	dispatching      bool
	closed           bool
	exitCode         int
	lastStop         string
	lastTurnDur      time.Duration
	messageKey       string
	msgSeq           int
	blockStreamed    map[string]bool
	lastAssistantErr string
	settledCh        chan piSettled
	model            *pirpc.Model
	thinkingLevel    string
	availableModels  []pirpc.Model
	thinkingLevels   []string
	commands         []pirpc.SlashCommand
	sessionName      string
	usage            acpUsage
}

func (r *piRPCAgent) info() agent.Info {
	r.mu.Lock()
	defer r.mu.Unlock()
	return agent.Info{
		ID: r.id, Kind: "rpc", Command: append([]string(nil), r.command...),
		Dir: r.dir, Worktree: r.worktree, Permissions: r.permissions,
		PID: r.cli.PID(), Running: !r.closed, ExitCode: r.exitCode,
	}
}

// startRPCAgent spawns a Pi-style JSONL RPC agent, queries its initial state,
// and opens its chat tile.
func (s *Session) startRPCAgent(command []string, worktree, permissions string) (agent.Info, error) {
	presetOpts := agent.OptionsFor(command)
	command = agent.ResolveRPC(command)
	if len(command) == 0 {
		return agent.Info{}, errors.New("empty RPC agent command")
	}
	display := agent.DisplayCommand(command)
	if permissions == "" {
		permissions = s.opts.Agents.RPC.Permissions
	}
	permissions, err := config.ParseRPCPermissions(permissions)
	if err != nil {
		return agent.Info{}, err
	}
	dir := s.dir
	if worktree != "" {
		dir, err = s.createWorktree(worktree)
		if err != nil {
			return agent.Info{}, err
		}
	}
	id := s.nextRPCID(command[0])
	logPath := filepath.Join(s.opts.Paths.State, "agents", id+".log")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return agent.Info{}, err
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return agent.Info{}, err
	}
	debugLog := s.opts.Agents.RPC.Debug || s.opts.Agents.ACP.Debug
	r := &piRPCAgent{
		s: s, id: id, command: append([]string(nil), command...), dir: dir, worktree: worktree,
		permissions: permissions, replyNewline: presetOpts.ReplyNewline, log: logFile,
		blockStreamed: make(map[string]bool),
		usage:         acpUsage{sessionStartedAt: time.Now()},
	}
	title := strings.Join(display, " ") + " [" + id + "]"
	if worktree != "" {
		title += " @" + worktree
	}
	r.title = title

	cli, err := pirpc.Start(pirpc.Options{
		Command:       command,
		Dir:           dir,
		Env:           []string{"EZH_SESSION=" + s.opts.Name, "EZH_AGENT_ID=" + id},
		Log:           logFile,
		Debug:         debugLog,
		OnEvent:       r.handleEvent,
		OnExtensionUI: r.handleExtensionUI,
		OnExit:        r.exit,
	})
	if err != nil {
		_ = logFile.Close()
		return agent.Info{}, err
	}
	r.cli = cli
	r.mu.Lock()
	dead := r.closed
	r.mu.Unlock()
	if dead {
		return agent.Info{}, fmt.Errorf("RPC agent %s exited during startup", display[0])
	}
	s.acpMu.Lock()
	s.rpcSet[id] = r
	s.acpMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	state, err := cli.GetState(ctx)
	if err != nil {
		s.removeRPC(id)
		_ = cli.Close()
		return agent.Info{}, fmt.Errorf("RPC agent %s: %w", display[0], err)
	}
	models, _ := cli.GetAvailableModels(ctx)
	levels, _ := cli.GetAvailableThinkingLevels(ctx)
	cmds, _ := cli.GetCommands(ctx)

	r.mu.Lock()
	r.applyStateLocked(state)
	r.availableModels = models
	r.thinkingLevels = levels
	r.commands = cmds
	r.lines = append(r.lines, "connected to "+strings.Join(display, " "))
	if banner := formatModelEffortBanner(r.currentModelEffortLocked()); banner != "" {
		r.lines = append(r.lines, banner)
	}
	if worktree != "" {
		r.lines = append(r.lines, "worktree: "+dir+" (branch "+worktree+")")
	}
	if r.permissions != config.ACPAsk {
		r.lines = append(r.lines, "permissions: "+r.permissions)
	}
	if debugLog {
		r.lines = append(r.lines, "debug log: "+logPath)
	}
	r.mu.Unlock()
	s.journal.Append(agent.Entry{Agent: id, Method: "rpc.session", Detail: strings.Join(display, " "), Result: "ok"})
	s.showRPCChat(r)
	s.syncAgentStatus()
	return r.info(), nil
}

func (s *Session) nextRPCID(command string) string {
	base := agent.SanitizeName(filepath.Base(command))
	s.acpMu.Lock()
	defer s.acpMu.Unlock()
	for {
		s.rpcNext++
		id := fmt.Sprintf("%s-rpc-%d", base, s.rpcNext)
		if _, used := s.rpcSet[id]; !used {
			return id
		}
	}
}

func (s *Session) rpcAgent(id string) *piRPCAgent {
	s.acpMu.Lock()
	defer s.acpMu.Unlock()
	return s.rpcSet[id]
}

func (s *Session) removeRPC(id string) {
	s.acpMu.Lock()
	delete(s.rpcSet, id)
	s.acpMu.Unlock()
}

func (s *Session) rpcList() []agent.Info {
	s.acpMu.Lock()
	list := make([]agent.Info, 0, len(s.rpcSet))
	for _, r := range s.rpcSet {
		list = append(list, r.info())
	}
	s.acpMu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list
}

func (s *Session) showRPCChat(r *piRPCAgent) {
	r.mu.Lock()
	lines := append([]string(nil), r.lines...)
	busy, status := r.busy, r.usage.activeTask
	if busy && status == "" {
		status = "working"
	}
	title := r.title
	r.mu.Unlock()
	s.run(func(c *core.Core) { c.ShowChat(r.id, title, lines, busy, status) })
	s.invalidateClients()
}

func (s *Session) closeRPCAgent(id string) error {
	r := s.rpcAgent(id)
	if r == nil {
		return fmt.Errorf("unknown agent %s", id)
	}
	s.removeRPC(id)
	err := r.cli.Close()
	s.invalidateClients()
	s.run(func(c *core.Core) {
		c.CloseTerminal(id)
	})
	s.resizeAgents()
	s.syncAgentStatus()
	return err
}

func (r *piRPCAgent) handleChatRequest(req core.ChatRequest) {
	switch req.Kind {
	case core.ChatPrompt:
		if kind, body, ok := parseQueueCommand(req.Text); ok {
			r.mu.Lock()
			closed := r.closed
			r.mu.Unlock()
			if !closed {
				go r.queueMessage(kind, body)
			}
			return
		}
		if isChatQueueControlCommand(req.Text) {
			r.line("queue: /queue clear is only supported for ACP agents")
			return
		}
		r.mu.Lock()
		run := !r.busy && !r.closed
		closed := r.closed
		r.mu.Unlock()
		switch {
		case run:
			go r.prompt(req.Text)
		case !closed:
			// The core forwards every busy submit (ACP agents queue them
			// as follow-ups); plain RPC prompts have no queue, so tell the
			// user why nothing was sent.
			r.line("agent is busy — message not sent (/steer and /followup work, Ctrl-c cancels)")
		}
	case core.ChatUsage:
		go r.showUsage()
	case core.ChatConfig:
		go r.handleConfigCommand(req.Text)
	case core.ChatCancel:
		go r.cancelTurn()
	case core.ChatClose:
		r.s.run(func(c *core.Core) { c.CloseChat(r.id, "closing agent") })
		_ = r.s.closeRPCAgent(r.id)
	}
}

func parseQueueCommand(text string) (kind, body string, ok bool) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "/") {
		return "", "", false
	}
	name := trimmed[1:]
	if idx := strings.IndexAny(name, " \t\n"); idx >= 0 {
		body = strings.TrimSpace(name[idx+1:])
		name = name[:idx]
	}
	switch strings.ToLower(name) {
	case "steer":
		return "steer", body, true
	case "followup", "follow_up":
		return "follow_up", body, true
	}
	return "", "", false
}

func (r *piRPCAgent) queueMessage(kind, body string) {
	if body == "" {
		r.line(fmt.Sprintf("usage: /%s <message>", kind))
		return
	}
	label := "steer"
	if kind == "follow_up" {
		label = "follow-up"
	}
	r.line("you (" + label + "): " + body)

	ctx, cancel := context.WithTimeout(r.parentCtx(), 10*time.Second)
	defer cancel()
	var err error
	if kind == "steer" {
		_, err = r.cli.Steer(ctx, body)
	} else {
		_, err = r.cli.FollowUp(ctx, body)
	}
	if err != nil {
		r.line("error: " + err.Error())
		return
	}
	r.s.journal.Append(agent.Entry{Agent: r.id, Method: "rpc." + kind, Detail: firstLine(body), Result: "ok"})
}

func (r *piRPCAgent) cancelTurn() {
	r.s.cancelQuestions(r.id)
	ctx, cancel := context.WithTimeout(r.parentCtx(), 5*time.Second)
	defer cancel()
	_, _ = r.cli.ClearQueue(ctx)
	_ = r.cli.Abort(ctx)
}

func (r *piRPCAgent) parentCtx() context.Context {
	if r.s.ctx != nil {
		return r.s.ctx
	}
	return context.Background()
}

func (r *piRPCAgent) applyStateLocked(state pirpc.SessionState) {
	if state.Model != nil {
		cp := *state.Model
		r.model = &cp
	} else {
		r.model = nil
	}
	r.thinkingLevel = state.ThinkingLevel
	r.sessionName = state.SessionName
}

func (r *piRPCAgent) currentModelEffortLocked() (modelLabel, effortLabel string) {
	if r.model != nil {
		modelLabel = r.model.DisplayName()
		if full := r.model.FullID(); full != "" && !strings.EqualFold(full, modelLabel) {
			modelLabel += " (" + full + ")"
		}
	}
	if r.thinkingLevel != "" {
		effortLabel = r.thinkingLevel
	}
	return modelLabel, effortLabel
}

func (r *piRPCAgent) prompt(text string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "/clear" {
		r.clearSession()
		return
	}
	if trimmed == "/usage" || strings.HasPrefix(trimmed, "/usage ") {
		r.showUsage()
		return
	}
	if _, _, isCfg := parseConfigCommand(text); isCfg {
		r.handleConfigCommand(text)
		return
	}
	if _, rest, isCompact := parseCompactCommand(text); isCompact {
		r.compactSession(rest)
		return
	}
	if kind, body, isQueue := parseQueueCommand(text); isQueue {
		r.queueMessage(kind, body)
		return
	}

	settled := make(chan piSettled, 1)
	r.mu.Lock()
	if r.busy || r.closed {
		r.mu.Unlock()
		return
	}
	r.busy = true
	r.usage.activeTask = "working"
	r.usage.turnStartedAt = time.Now()
	r.messageKey = ""
	r.lastAssistantErr = ""
	r.settledCh = settled
	r.lines = append(r.lines, "you: "+text)
	if r.replyNewline || strings.HasPrefix(text, "/") {
		r.lines = append(r.lines, "")
	}
	r.mu.Unlock()
	r.s.run(func(c *core.Core) { c.SetChatBusy(r.id, true, "working") })
	r.s.invalidateClients()

	ctx := r.parentCtx()
	res, err := r.cli.Prompt(ctx, text, "")
	if err != nil {
		r.finishTurn("", err)
		return
	}
	if res.Disposition == "handled" {
		r.finishTurn("handled", nil)
		r.s.journal.Append(agent.Entry{Agent: r.id, Method: "rpc.prompt", Detail: firstLine(text), Result: "handled"})
		return
	}

	select {
	case st := <-settled:
		reason := "end_turn"
		if st.aborted {
			reason = "aborted"
		}
		r.finishTurn(reason, nil)
		r.s.journal.Append(agent.Entry{Agent: r.id, Method: "rpc.prompt", Detail: firstLine(text), Result: "ok"})
	case <-r.cli.Done():
	case <-ctx.Done():
		r.finishTurn("cancelled", nil)
	}
}

func (r *piRPCAgent) finishTurn(stopReason string, err error) {
	r.mu.Lock()
	r.busy = false
	r.lastTurnDur = time.Since(r.usage.turnStartedAt)
	if r.usage.turnStartedAt.IsZero() {
		r.lastTurnDur = 0
	}
	if err != nil {
		r.lastStop = "error"
		r.lastAssistantErr = err.Error()
	} else if stopReason != "" {
		r.lastStop = stopReason
	}
	r.usage.activeTask = ""
	r.usage.turnStartedAt = time.Time{}
	r.settledCh = nil
	if err == nil && stopReason != "handled" && stopReason != "cancelled" {
		r.usage.turns++
	}
	lastErr := r.lastAssistantErr
	closed := r.closed
	r.mu.Unlock()
	if closed {
		return
	}
	r.resetMessage()
	switch {
	case err != nil:
		r.line("error: " + err.Error())
	case stopReason == "aborted":
		r.line("— aborted")
	case stopReason == "handled":
		r.line("— handled")
	case lastErr != "":
		r.line("— error")
	case stopReason != "":
		r.line("— " + stopReason)
	default:
		r.line("— turn finished")
	}
	r.s.run(func(c *core.Core) { c.SetChatBusy(r.id, false, "") })
	r.s.invalidateClients()
}

func (r *piRPCAgent) compactSession(instructions string) {
	r.mu.Lock()
	if r.busy || r.closed {
		r.mu.Unlock()
		return
	}
	r.busy = true
	r.usage.activeTask = "compacting"
	r.usage.turnStartedAt = time.Now()
	r.messageKey = ""
	label := "/compact"
	if instructions != "" {
		label += " " + instructions
	}
	r.lines = append(r.lines, "you: "+label, "")
	r.mu.Unlock()
	r.s.run(func(c *core.Core) { c.SetChatBusy(r.id, true, "compacting") })
	r.s.invalidateClients()

	res, err := r.cli.Compact(r.parentCtx(), instructions)

	r.mu.Lock()
	r.busy = false
	r.lastTurnDur = time.Since(r.usage.turnStartedAt)
	if r.usage.turnStartedAt.IsZero() {
		r.lastTurnDur = 0
	}
	if err != nil {
		r.lastStop = "error"
		r.lastAssistantErr = err.Error()
	} else {
		r.lastStop = "compacted"
	}
	r.usage.activeTask = ""
	r.usage.turnStartedAt = time.Time{}
	if err == nil {
		r.usage.compactions++
		if res.Usage != nil {
			r.recordMessageUsageLocked(*res.Usage)
		}
	}
	closed := r.closed
	r.mu.Unlock()
	if closed {
		return
	}
	r.resetMessage()
	if err != nil {
		r.line("error: compact: " + err.Error())
	} else if res.TokensBefore > 0 && res.EstimatedTokensAfter > 0 {
		r.line(fmt.Sprintf("— compacted (%s -> %s tokens)",
			formatTokenCount(res.TokensBefore), formatTokenCount(res.EstimatedTokensAfter)))
	} else {
		r.line("— compacted")
	}
	r.s.run(func(c *core.Core) { c.SetChatBusy(r.id, false, "") })
	r.s.invalidateClients()
	r.s.journal.Append(agent.Entry{Agent: r.id, Method: "rpc.compact", Detail: firstLine(label), Result: "ok"})
}

func (r *piRPCAgent) clearSession() {
	r.mu.Lock()
	if r.busy || r.closed {
		r.mu.Unlock()
		return
	}
	r.busy = true
	r.usage.activeTask = "starting new chat"
	r.mu.Unlock()
	r.s.run(func(c *core.Core) { c.SetChatBusy(r.id, true, "starting new chat") })
	r.s.invalidateClients()

	ctx, cancel := context.WithTimeout(r.parentCtx(), 30*time.Second)
	res, err := r.cli.NewSession(ctx)
	var (
		state  pirpc.SessionState
		levels []string
	)
	if err == nil && !res.Cancelled {
		state, _ = r.cli.GetState(ctx)
		levels, _ = r.cli.GetAvailableThinkingLevels(ctx)
	}
	cancel()
	if err != nil {
		r.mu.Lock()
		r.busy = false
		r.usage.activeTask = ""
		r.mu.Unlock()
		r.line("error: new chat: " + err.Error())
		r.s.run(func(c *core.Core) { c.SetChatBusy(r.id, false, "") })
		return
	}
	if res.Cancelled {
		r.mu.Lock()
		r.busy = false
		r.usage.activeTask = ""
		r.mu.Unlock()
		r.line("new chat cancelled by extension")
		r.s.run(func(c *core.Core) { c.SetChatBusy(r.id, false, "") })
		return
	}

	r.mu.Lock()
	if state.SessionID != "" || state.Model != nil {
		r.applyStateLocked(state)
	}
	if len(levels) > 0 {
		r.thinkingLevels = levels
	}
	r.lines = r.lines[:0]
	r.messageKey = ""
	r.busy = false
	r.usage = acpUsage{sessionStartedAt: time.Now()}
	r.mu.Unlock()
	r.s.run(func(c *core.Core) {
		c.ClearChat(r.id)
		c.SetChatBusy(r.id, false, "")
	})
	r.s.invalidateClients()
	r.s.journal.Append(agent.Entry{Agent: r.id, Method: "rpc.session.new", Detail: "/clear", Result: "ok"})
}

func (r *piRPCAgent) showUsage() {
	ctx, cancel := context.WithTimeout(r.parentCtx(), 3*time.Second)
	stats, statsErr := r.cli.GetSessionStats(ctx)
	state, stateErr := r.cli.GetState(ctx)
	cancel()
	if r.s.ctx != nil && r.s.ctx.Err() != nil {
		return
	}

	r.mu.Lock()
	if stateErr == nil && (state.SessionID != "" || state.Model != nil) {
		r.applyStateLocked(state)
	}
	busy := r.busy
	closed := r.closed
	u := r.usage
	cmds := append([]pirpc.SlashCommand(nil), r.commands...)
	modelLabel, effortLabel := r.currentModelEffortLocked()
	r.mu.Unlock()

	now := time.Now()
	stateText := "idle"
	switch {
	case closed:
		stateText = "exited"
	case busy:
		task := u.activeTask
		if task == "" {
			task = "working"
		}
		if !u.turnStartedAt.IsZero() {
			stateText = fmt.Sprintf("%s (%s)", task, formatShortDuration(now.Sub(u.turnStartedAt)))
		} else {
			stateText = task
		}
	}

	var b strings.Builder
	b.WriteString("usage: ")
	b.WriteString(stateText)
	if modelLabel != "" && effortLabel != "" {
		fmt.Fprintf(&b, "\n  model: %s (effort: %s)", modelLabel, effortLabel)
	} else if modelLabel != "" {
		fmt.Fprintf(&b, "\n  model: %s", modelLabel)
	} else if effortLabel != "" {
		fmt.Fprintf(&b, "\n  effort: %s", effortLabel)
	}

	if statsErr == nil {
		if stats.ContextUsage != nil && stats.ContextUsage.ContextWindow > 0 && stats.ContextUsage.Tokens != nil {
			used := *stats.ContextUsage.Tokens
			size := stats.ContextUsage.ContextWindow
			pct := float64(used) * 100 / float64(size)
			if stats.ContextUsage.Percent != nil {
				pct = *stats.ContextUsage.Percent
			}
			fmt.Fprintf(&b, "\n  context: %s / %s tokens (%.1f%%) %s",
				formatTokenCount(used), formatTokenCount(size), pct, usageBar(pct, 16))
		} else if stats.ContextUsage != nil && stats.ContextUsage.ContextWindow > 0 {
			fmt.Fprintf(&b, "\n  context: unknown / %s tokens", formatTokenCount(stats.ContextUsage.ContextWindow))
		}
		if stats.Cost > 0 {
			fmt.Fprintf(&b, "\n  cost: %.4f USD", stats.Cost)
		}
		if stats.Tokens.Total > 0 {
			fmt.Fprintf(&b, "\n  tokens: %s total (in %s · out %s",
				formatTokenCount(stats.Tokens.Total), formatTokenCount(stats.Tokens.Input), formatTokenCount(stats.Tokens.Output))
			if stats.Tokens.CacheRead > 0 {
				fmt.Fprintf(&b, " · cache %s", formatTokenCount(stats.Tokens.CacheRead))
			}
			b.WriteByte(')')
		}
	} else {
		if u.hasCost {
			fmt.Fprintf(&b, "\n  cost: %.4f USD", u.costAmount)
		}
		if u.hasTurnUsage {
			fmt.Fprintf(&b, "\n  tokens: %s total (in %s · out %s)",
				formatTokenCount(u.totalTokens), formatTokenCount(u.totalInput), formatTokenCount(u.totalOutput))
		} else {
			b.WriteString("\n  context: not reported by agent yet")
		}
	}

	turns := u.turns
	if statsErr == nil && stats.AssistantMessages > turns {
		turns = stats.AssistantMessages
	}
	var sessParts []string
	sessParts = append(sessParts, fmt.Sprintf("%d turns", turns))
	if u.compactions > 0 {
		sessParts = append(sessParts, fmt.Sprintf("%d compact", u.compactions))
	}
	if !u.sessionStartedAt.IsZero() {
		sessParts = append(sessParts, formatShortDuration(now.Sub(u.sessionStartedAt)))
	}
	b.WriteString("\n  session: " + strings.Join(sessParts, " · "))

	if len(cmds) > 0 {
		names := make([]string, 0, len(cmds))
		for _, c := range cmds {
			n := strings.TrimSpace(c.Name)
			if n == "" {
				continue
			}
			if !strings.HasPrefix(n, "/") {
				n = "/" + n
			}
			names = append(names, n)
		}
		if len(names) > 0 {
			b.WriteString("\n  commands: " + strings.Join(names, ", "))
		}
	}

	r.resetMessage()
	r.line(b.String())
	r.s.journal.Append(agent.Entry{Agent: r.id, Method: "rpc.usage", Detail: stateText, Result: "ok"})
}

func (r *piRPCAgent) handleConfigCommand(text string) {
	kind, arg, ok := parseConfigCommand(text)
	if !ok {
		return
	}
	// Serialize with other config commands: they run in separate
	// goroutines and the busy check below would drop a command sent
	// while the previous one still renders its result line.
	r.cfgMu.Lock()
	defer r.cfgMu.Unlock()

	r.mu.Lock()
	if r.busy || r.closed {
		r.mu.Unlock()
		return
	}
	r.busy = true
	r.usage.activeTask = "updating " + kind
	r.mu.Unlock()

	defer func() {
		r.mu.Lock()
		closed := r.closed
		r.busy = false
		r.usage.activeTask = ""
		r.mu.Unlock()
		if !closed {
			r.s.run(func(c *core.Core) { c.SetChatBusy(r.id, false, "") })
			r.s.invalidateClients()
		}
	}()

	r.s.run(func(c *core.Core) { c.SetChatBusy(r.id, true, "updating "+kind) })
	r.s.invalidateClients()

	if kind == "model" {
		r.handleModelCommand(arg)
	} else {
		r.handleEffortCommand(arg)
	}
}

// endConfig clears busy before a result line is written: the frame
// showing the line can reach the client before the deferred reset
// runs, and the core drops config commands submitted while busy.
func (r *piRPCAgent) endConfig() {
	r.mu.Lock()
	r.busy = false
	r.usage.activeTask = ""
	r.mu.Unlock()
	r.s.run(func(c *core.Core) { c.SetChatBusy(r.id, false, "") })
	r.s.invalidateClients()
}

func (r *piRPCAgent) handleModelCommand(arg string) {
	ctx, cancel := context.WithTimeout(r.parentCtx(), 10*time.Second)
	models, err := r.cli.GetAvailableModels(ctx)
	cancel()
	r.mu.Lock()
	if err == nil && len(models) > 0 {
		r.availableModels = models
	} else {
		models = append([]pirpc.Model(nil), r.availableModels...)
	}
	current := ""
	if r.model != nil {
		current = r.model.FullID()
	}
	r.mu.Unlock()

	if len(models) == 0 {
		r.endConfig()
		r.resetMessage()
		r.line("model: no models available")
		return
	}

	var chosen *pirpc.Model
	candidates := models
	if arg != "" {
		matched, exact := matchPiModels(models, arg)
		if len(matched) == 0 {
			r.endConfig()
			r.resetMessage()
			r.line(fmt.Sprintf("model: unknown %q", arg))
			return
		}
		if exact {
			chosen = &matched[0]
		} else {
			candidates = matched
		}
	}

	if chosen == nil {
		qOpts := make([]core.QuestionOption, len(candidates))
		for i, m := range candidates {
			full := m.FullID()
			label := m.DisplayName()
			desc := ""
			if full != "" && !strings.EqualFold(full, label) {
				desc = full
			}
			qOpts[i] = core.QuestionOption{Value: full, Label: label, Description: desc}
		}
		title := "Select model"
		if arg != "" {
			title += fmt.Sprintf(" matching %q", arg)
		}
		fields := []core.QuestionField{{
			Key:      "model",
			Kind:     core.QuestionSingle,
			Required: true,
			Default:  current,
			Options:  qOpts,
		}}
		res, qerr := r.s.askQuestionCore(r.s.ctx, r.id, "rpc.model", title, nil, fields)
		if qerr != nil || res.Cancelled || res.Declined || res.Answer == "" {
			return
		}
		for i := range candidates {
			if candidates[i].FullID() == res.Answer {
				chosen = &candidates[i]
				break
			}
		}
		if chosen == nil {
			return
		}
	}

	setCtx, setCancel := context.WithTimeout(r.parentCtx(), 15*time.Second)
	updated, rpcErr := r.cli.SetModel(setCtx, chosen.Provider, chosen.ID)
	var (
		state  pirpc.SessionState
		levels []string
	)
	if rpcErr == nil {
		state, _ = r.cli.GetState(setCtx)
		levels, _ = r.cli.GetAvailableThinkingLevels(setCtx)
	}
	setCancel()

	r.mu.Lock()
	if rpcErr == nil {
		if updated.ID != "" {
			cp := updated
			r.model = &cp
		} else {
			cp := *chosen
			r.model = &cp
		}
		if state.ThinkingLevel != "" {
			r.thinkingLevel = state.ThinkingLevel
		}
		if len(levels) > 0 {
			r.thinkingLevels = levels
		}
	}
	closed := r.closed
	modelLabel, effortLabel := r.currentModelEffortLocked()
	r.mu.Unlock()
	if closed {
		return
	}

	r.endConfig()
	r.resetMessage()
	if rpcErr != nil {
		r.line("error: model: " + rpcErr.Error())
		r.s.journal.Append(agent.Entry{Agent: r.id, Method: "rpc.model", Detail: chosen.FullID(), Result: "error"})
		return
	}
	if line := formatModelEffortBanner(modelLabel, effortLabel); line != "" {
		r.line(line)
	} else {
		r.line("model: " + chosen.FullID())
	}
	r.s.journal.Append(agent.Entry{Agent: r.id, Method: "rpc.model", Detail: chosen.FullID(), Result: "ok"})
}

func (r *piRPCAgent) handleEffortCommand(arg string) {
	ctx, cancel := context.WithTimeout(r.parentCtx(), 10*time.Second)
	levels, err := r.cli.GetAvailableThinkingLevels(ctx)
	cancel()
	r.mu.Lock()
	if err == nil && len(levels) > 0 {
		r.thinkingLevels = levels
	} else {
		levels = append([]string(nil), r.thinkingLevels...)
	}
	current := r.thinkingLevel
	r.mu.Unlock()

	if len(levels) == 0 || (len(levels) == 1 && levels[0] == "off") {
		r.endConfig()
		r.resetMessage()
		r.line("effort: not supported by this model")
		return
	}

	chosen := ""
	candidates := levels
	if arg != "" {
		matched, exact := matchStrings(levels, arg)
		if len(matched) == 0 {
			r.endConfig()
			r.resetMessage()
			r.line(fmt.Sprintf("effort: unknown %q (available: %s)", arg, strings.Join(levels, ", ")))
			return
		}
		if exact {
			chosen = matched[0]
		} else {
			candidates = matched
		}
	}

	if chosen == "" {
		qOpts := make([]core.QuestionOption, len(candidates))
		for i, lvl := range candidates {
			qOpts[i] = core.QuestionOption{Value: lvl, Label: lvl}
		}
		title := "Select reasoning effort"
		if arg != "" {
			title += fmt.Sprintf(" matching %q", arg)
		}
		fields := []core.QuestionField{{
			Key:      "effort",
			Kind:     core.QuestionSingle,
			Required: true,
			Default:  current,
			Options:  qOpts,
		}}
		res, qerr := r.s.askQuestionCore(r.s.ctx, r.id, "rpc.effort", title, nil, fields)
		if qerr != nil || res.Cancelled || res.Declined || res.Answer == "" {
			return
		}
		chosen = res.Answer
	}

	setCtx, setCancel := context.WithTimeout(r.parentCtx(), 15*time.Second)
	rpcErr := r.cli.SetThinkingLevel(setCtx, chosen)
	setCancel()

	r.mu.Lock()
	if rpcErr == nil {
		r.thinkingLevel = chosen
	}
	closed := r.closed
	r.mu.Unlock()
	if closed {
		return
	}

	r.endConfig()
	r.resetMessage()
	if rpcErr != nil {
		r.line("error: effort: " + rpcErr.Error())
		r.s.journal.Append(agent.Entry{Agent: r.id, Method: "rpc.effort", Detail: chosen, Result: "error"})
		return
	}
	r.line("effort: " + chosen)
	r.s.journal.Append(agent.Entry{Agent: r.id, Method: "rpc.effort", Detail: chosen, Result: "ok"})
}

func matchPiModels(models []pirpc.Model, query string) ([]pirpc.Model, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return models, false
	}
	for _, m := range models {
		if strings.ToLower(m.FullID()) == q || strings.ToLower(m.ID) == q || strings.ToLower(strings.TrimSpace(m.Name)) == q {
			return []pirpc.Model{m}, true
		}
	}
	var matches []pirpc.Model
	for _, m := range models {
		if strings.Contains(strings.ToLower(m.FullID()), q) || strings.Contains(strings.ToLower(m.Name), q) {
			matches = append(matches, m)
		}
	}
	return matches, len(matches) == 1
}

func matchStrings(items []string, query string) ([]string, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return items, false
	}
	for _, s := range items {
		if strings.ToLower(s) == q {
			return []string{s}, true
		}
	}
	var matches []string
	for _, s := range items {
		if strings.Contains(strings.ToLower(s), q) {
			matches = append(matches, s)
		}
	}
	return matches, len(matches) == 1
}

func (r *piRPCAgent) recordMessageUsageLocked(u pirpc.MessageUsage) {
	total := u.TotalTokens
	if total == 0 {
		total = u.Input + u.Output + u.CacheRead + u.CacheWrite
	}
	r.usage.totalInput += u.Input
	r.usage.totalOutput += u.Output
	r.usage.totalThought += u.Reasoning
	r.usage.totalCachedRead += u.CacheRead
	r.usage.totalCachedWrite += u.CacheWrite
	r.usage.totalTokens += total
	r.usage.hasTurnUsage = true
	if u.Cost.Total > 0 {
		r.usage.costAmount += u.Cost.Total
		r.usage.costCurrency = "USD"
		r.usage.hasCost = true
	}
}

func (r *piRPCAgent) line(text string) {
	r.mu.Lock()
	r.lines = append(r.lines, text)
	r.mu.Unlock()
	r.s.run(func(c *core.Core) { c.ChatLine(r.id, text) })
	r.s.invalidateClients()
}

func (r *piRPCAgent) resetMessage() {
	r.mu.Lock()
	r.messageKey = ""
	r.mu.Unlock()
}

func (r *piRPCAgent) chunk(key, prefix, text string) {
	if text == "" {
		return
	}
	r.mu.Lock()
	start := len(r.lines) == 0 || r.messageKey != key
	var line, add string
	if start {
		r.messageKey = key
		line = prefix + text
		r.lines = append(r.lines, line)
	} else {
		add = text
		r.lines[len(r.lines)-1] += text
	}
	r.mu.Unlock()
	if start {
		r.s.run(func(c *core.Core) { c.ChatLine(r.id, line) })
	} else {
		r.s.run(func(c *core.Core) { c.ChatAppend(r.id, add) })
	}
	r.s.invalidateClients()
}

func (r *piRPCAgent) handleEvent(ev pirpc.Event) {
	switch ev.Type {
	case "message_start":
		if ev.Message != nil && ev.Message.Role == "assistant" {
			r.mu.Lock()
			r.msgSeq++
			clear(r.blockStreamed)
			r.mu.Unlock()
		}
	case "message_update":
		ae := ev.AssistantMessageEvent
		if ae == nil {
			return
		}
		r.mu.Lock()
		seq := r.msgSeq
		r.mu.Unlock()
		switch ae.Type {
		case "text_delta":
			key := fmt.Sprintf("agent:%d:%d", seq, ae.ContentIndex)
			r.mu.Lock()
			r.blockStreamed[key] = true
			r.mu.Unlock()
			r.chunk(key, "agent: ", ae.Delta)
		case "text_end":
			key := fmt.Sprintf("agent:%d:%d", seq, ae.ContentIndex)
			r.mu.Lock()
			streamed := r.blockStreamed[key]
			r.mu.Unlock()
			if !streamed && ae.Content != "" {
				r.chunk(key, "agent: ", ae.Content)
			}
		case "thinking_delta":
			key := fmt.Sprintf("thought:%d:%d", seq, ae.ContentIndex)
			r.mu.Lock()
			r.blockStreamed[key] = true
			r.mu.Unlock()
			r.chunk(key, "thinking: ", ae.Delta)
		case "thinking_end":
			key := fmt.Sprintf("thought:%d:%d", seq, ae.ContentIndex)
			r.mu.Lock()
			streamed := r.blockStreamed[key]
			r.mu.Unlock()
			if !streamed && ae.Content != "" {
				r.chunk(key, "thinking: ", ae.Content)
			}
		case "error":
			if ae.Error != nil && ae.Error.ErrorMessage != "" {
				r.mu.Lock()
				r.lastAssistantErr = ae.Error.ErrorMessage
				r.mu.Unlock()
			}
		}
	case "message_end":
		if ev.Message != nil && ev.Message.Role == "assistant" {
			if ev.Message.Usage != nil {
				r.mu.Lock()
				r.recordMessageUsageLocked(*ev.Message.Usage)
				r.mu.Unlock()
			}
			if ev.Message.StopReason == "error" && ev.Message.ErrorMessage != "" {
				r.mu.Lock()
				r.lastAssistantErr = ev.Message.ErrorMessage
				r.mu.Unlock()
				r.resetMessage()
				r.line("error: " + ev.Message.ErrorMessage)
			}
		}
	case "tool_execution_start":
		r.resetMessage()
		label := formatPiToolLabel(ev.ToolName, ev.Args)
		r.line("tool: " + label + " [running]")
	case "tool_execution_end":
		r.resetMessage()
		name := ev.ToolName
		if name == "" {
			name = ev.ToolCallID
		}
		status := "completed"
		if ev.IsError {
			status = "failed"
		}
		if ev.DurationMs > 0 {
			status += fmt.Sprintf(" (%s)", formatToolDuration(ev.DurationMs))
		}
		r.line("tool: " + name + " " + status)
		if ev.IsError {
			if tr := ev.ToolResultValue(); tr != nil {
				if msg := strings.TrimSpace(firstLine(tr.Text())); msg != "" {
					r.line("  " + msg)
				}
			}
		}
	case "compaction_start":
		r.resetMessage()
		if ev.Reason != "" {
			r.line("compact: started (" + ev.Reason + ")")
		} else {
			r.line("compact: started")
		}
	case "compaction_end":
		r.resetMessage()
		switch {
		case ev.Aborted:
			r.line("compact: aborted")
		case ev.ErrorMessage != "":
			r.line("compact: error: " + ev.ErrorMessage)
		case ev.Reason != "manual":
			if cr := ev.CompactionResultValue(); cr != nil && cr.TokensBefore > 0 && cr.EstimatedTokensAfter > 0 {
				r.line(fmt.Sprintf("compact: done (%s -> %s tokens)",
					formatTokenCount(cr.TokensBefore), formatTokenCount(cr.EstimatedTokensAfter)))
			} else {
				r.line("compact: done")
			}
		}
	case "auto_retry_start":
		r.resetMessage()
		r.line(fmt.Sprintf("retry %d/%d in %dms: %s", ev.Attempt, ev.MaxAttempts, ev.DelayMs, firstLine(ev.ErrorMessage)))
	case "auto_retry_end":
		if !ev.Success && ev.FinalError != "" {
			r.resetMessage()
			r.line("retry failed: " + firstLine(ev.FinalError))
		}
	case "summarization_retry_scheduled":
		r.resetMessage()
		r.line(fmt.Sprintf("compact retry %d/%d in %dms: %s", ev.Attempt, ev.MaxAttempts, ev.DelayMs, firstLine(ev.ErrorMessage)))
	case "thinking_level_changed":
		if ev.Level != "" {
			r.mu.Lock()
			r.thinkingLevel = ev.Level
			r.mu.Unlock()
		}
	case "session_info_changed":
		r.mu.Lock()
		r.sessionName = ev.Name
		r.mu.Unlock()
	case "extension_error":
		r.resetMessage()
		r.line(fmt.Sprintf("extension error (%s): %s", ev.Event, firstLine(ev.Error)))
	case "agent_settled":
		r.mu.Lock()
		ch := r.settledCh
		r.mu.Unlock()
		if ch != nil {
			select {
			case ch <- piSettled{aborted: ev.Aborted}:
			default:
			}
		}
	}
}

func (r *piRPCAgent) handleExtensionUI(req pirpc.ExtensionUIRequest) {
	switch req.Method {
	case "select":
		title := strings.TrimSpace(req.Title)
		if title == "" {
			title = "Choose an option"
		}
		opts := make([]core.QuestionOption, len(req.Options))
		for i, o := range req.Options {
			opts[i] = core.QuestionOption{Value: o, Label: o}
		}
		fields := []core.QuestionField{{
			Key:      "option",
			Kind:     core.QuestionSingle,
			Required: true,
			Options:  opts,
		}}
		r.resetMessage()
		r.line("question: " + firstLine(title))
		res, err := r.s.askQuestionCore(r.s.ctx, r.id, "rpc.ui.select", title, nil, fields)
		if err != nil || res.Cancelled || res.Declined || res.Answer == "" {
			r.line("question cancelled")
			_ = r.cli.ReplyExtensionUI(pirpc.ExtensionUIResponse{ID: req.ID, Cancelled: true})
			r.s.journal.Append(agent.Entry{Agent: r.id, Method: "rpc.ui.select", Detail: firstLine(title), Result: "cancelled"})
			return
		}
		val := res.Answer
		r.line("answer: " + val)
		_ = r.cli.ReplyExtensionUI(pirpc.ExtensionUIResponse{ID: req.ID, Value: &val})
		r.s.journal.Append(agent.Entry{Agent: r.id, Method: "rpc.ui.select", Detail: firstLine(title), Result: "selected"})

	case "confirm":
		title := strings.TrimSpace(req.Title)
		if title == "" {
			title = "Confirm"
		}
		fields := []core.QuestionField{{
			Key:         "confirm",
			Label:       title,
			Description: strings.TrimSpace(req.Message),
			Kind:        core.QuestionBool,
			Required:    true,
		}}
		r.resetMessage()
		r.line("question: " + firstLine(title))
		res, err := r.s.askQuestionCore(r.s.ctx, r.id, "rpc.ui.confirm", title, nil, fields)
		if err != nil || res.Cancelled || res.Declined || len(res.Fields) == 0 || res.Fields[0].Index < 0 {
			r.line("question cancelled")
			_ = r.cli.ReplyExtensionUI(pirpc.ExtensionUIResponse{ID: req.ID, Cancelled: true})
			r.s.journal.Append(agent.Entry{Agent: r.id, Method: "rpc.ui.confirm", Detail: firstLine(title), Result: "cancelled"})
			return
		}
		confirmed := res.Fields[0].Bool
		label := "No"
		if confirmed {
			label = "Yes"
		}
		r.line("answer: " + label)
		_ = r.cli.ReplyExtensionUI(pirpc.ExtensionUIResponse{ID: req.ID, Confirmed: &confirmed})
		r.s.journal.Append(agent.Entry{Agent: r.id, Method: "rpc.ui.confirm", Detail: firstLine(title), Result: strings.ToLower(label)})

	case "input", "editor":
		title := strings.TrimSpace(req.Title)
		if title == "" {
			title = "Input"
		}
		fields := []core.QuestionField{{
			Key:         req.Method,
			Label:       title,
			Description: strings.TrimSpace(req.Placeholder),
			Kind:        core.QuestionText,
			Default:     req.Prefill,
			Required:    req.Method == "input",
		}}
		r.resetMessage()
		r.line("question: " + firstLine(title))
		res, err := r.s.askQuestionCore(r.s.ctx, r.id, "rpc.ui."+req.Method, title, nil, fields)
		if err != nil || res.Cancelled || res.Declined || len(res.Fields) == 0 {
			r.line("question cancelled")
			_ = r.cli.ReplyExtensionUI(pirpc.ExtensionUIResponse{ID: req.ID, Cancelled: true})
			r.s.journal.Append(agent.Entry{Agent: r.id, Method: "rpc.ui." + req.Method, Detail: firstLine(title), Result: "cancelled"})
			return
		}
		val := res.Fields[0].Value
		r.line("answer: " + firstLine(val))
		_ = r.cli.ReplyExtensionUI(pirpc.ExtensionUIResponse{ID: req.ID, Value: &val})
		r.s.journal.Append(agent.Entry{Agent: r.id, Method: "rpc.ui." + req.Method, Detail: firstLine(title), Result: "accepted"})

	case "notify":
		msg := strings.TrimSpace(req.Message)
		if msg == "" {
			return
		}
		kind := req.NotifyType
		if kind == "" {
			kind = "info"
		}
		r.resetMessage()
		r.line("[" + kind + "] " + msg)

	case "setTitle":
		if t := strings.TrimSpace(req.Title); t != "" {
			r.mu.Lock()
			r.title = t + " [" + r.id + "]"
			r.mu.Unlock()
		}
	}
}

func (r *piRPCAgent) exit(err error) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	r.busy = false
	r.exitCode = exitCode(err)
	status := "agent exited"
	if r.exitCode < 0 {
		status = "agent stopped"
	}
	r.lines = append(r.lines, status)
	if r.log != nil {
		_ = r.log.Close()
		r.log = nil
	}
	id := r.id
	r.mu.Unlock()
	r.s.removeRPC(id)
	r.s.cancelQuestions(id)
	r.s.run(func(c *core.Core) { c.CloseChat(id, status) })
	r.s.invalidateClients()
	r.s.journal.Append(agent.Entry{Agent: id, Method: "rpc.session", Result: "exit"})
	r.s.syncAgentStatus()
}

func formatPiToolLabel(name string, rawArgs json.RawMessage) string {
	if name == "" {
		name = "tool"
	}
	if len(rawArgs) == 0 {
		return name
	}
	var args map[string]any
	if err := json.Unmarshal(rawArgs, &args); err != nil || len(args) == 0 {
		return name
	}
	for _, key := range []string{"command", "path", "file", "pattern", "query"} {
		if s, ok := args[key].(string); ok && strings.TrimSpace(s) != "" {
			s = firstLine(strings.TrimSpace(s))
			if len(s) > 80 {
				s = s[:77] + "..."
			}
			return name + " " + s
		}
	}
	return name
}

func formatToolDuration(ms int64) string {
	if ms < 1000 {
		return strconv.FormatInt(ms, 10) + "ms"
	}
	return fmt.Sprintf("%.1fs", float64(ms)/1000)
}
