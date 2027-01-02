package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/acp"
	"github.com/DmitriiTrifonov/ezh/internal/agent"
	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
)

type acpUsage struct {
	contextUsed      int64
	contextSize      int64
	hasContext       bool
	costAmount       float64
	costCurrency     string
	hasCost          bool
	turns            int
	compactions      int
	lastTurn         acp.TurnUsage
	totalInput       int64
	totalOutput      int64
	totalThought     int64
	totalCachedRead  int64
	totalCachedWrite int64
	totalTokens      int64
	hasTurnUsage     bool
	activeTask       string
	turnStartedAt    time.Time
	sessionStartedAt time.Time
}

// acpAgent is one ACP conversation owned by the session. Its transcript is
// kept here, not in the core, so closing and reopening the chat window loses
// nothing.
type acpAgent struct {
	s            *Session
	id           string
	title        string
	command      []string
	dir          string
	worktree     string
	permissions  string
	diffAuto     bool // session-local auto-accept for filesystem diff reviews
	replyNewline bool
	mcpServers   []acp.MCPServer
	cli          *acp.Session
	log          *os.File

	mu sync.Mutex
	// cfgMu serializes config commands (/model, /effort), which run in
	// their own goroutines: a second one must wait for the first to
	// finish instead of being dropped by the busy check.
	cfgMu             sync.Mutex
	lines             []string
	busy              bool
	dispatching       bool
	closed            bool
	exitCode          int
	lastStop          string
	lastErr           string
	lastTurnDur       time.Duration
	messageKey        string
	availableCommands []acp.AvailableCommand
	configOptions     []acp.ConfigOption
	models            *acp.SessionModels
	usage             acpUsage
	pendingFollowUp   string
	// queue holds follow-up messages submitted while the agent is busy,
	// in FIFO order. steerPending jumps ahead of the queue after /steer.
	queue        []string
	steerPending string
}

func (a *acpAgent) info() agent.Info {
	a.mu.Lock()
	defer a.mu.Unlock()
	return agent.Info{
		ID: a.id, Kind: "acp", Command: append([]string(nil), a.command...),
		Dir: a.dir, Worktree: a.worktree, Permissions: a.permissions,
		PID: a.cli.PID(), Running: !a.closed, ExitCode: a.exitCode,
	}
}

// permissionMode is safe to call from the ACP permission goroutine while the
// user switches modes.
func (a *acpAgent) permissionMode() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.permissions
}

// setAgentPermissions switches a running agent's permission or diff-review
// mode. ACP modes persist in the conversation; PTY and RPC auto diff review is
// session-local.
func (s *Session) setAgentPermissions(id, permissions string) error {
	a := s.acpAgent(id)
	r := s.rpcAgent(id)
	mode, err := config.ParseACPPermissions(permissions)
	if err != nil {
		return err
	}
	switch {
	case a != nil:
		a.mu.Lock()
		if a.closed {
			a.mu.Unlock()
			return fmt.Errorf("ACP agent %s has exited", id)
		}
		a.permissions = mode
		a.diffAuto = false
		a.mu.Unlock()
	case r != nil:
		if mode != config.ACPAuto && mode != config.ACPAsk {
			return fmt.Errorf("RPC agent %s supports only ask or auto diff review", id)
		}
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return fmt.Errorf("RPC agent %s has exited", id)
		}
		r.permissions = mode
		r.mu.Unlock()
	default:
		_, info, ok := s.agents.Get(id)
		if !ok {
			return fmt.Errorf("unknown agent %s", id)
		}
		if !info.Running {
			return fmt.Errorf("PTY agent %s has exited", id)
		}
		if mode != config.ACPAuto && mode != config.ACPAsk {
			return fmt.Errorf("PTY agent %s supports only ask or auto diff review", id)
		}
		s.acpMu.Lock()
		if mode == config.ACPAuto {
			if s.ptyAuto == nil {
				s.ptyAuto = make(map[string]bool)
			}
			s.ptyAuto[id] = true
		} else {
			delete(s.ptyAuto, id)
		}
		s.acpMu.Unlock()
	}
	if mode == config.ACPAuto {
		s.run(func(c *core.Core) {
			if accepted := c.AcceptAgentChanges(id); accepted > 0 {
				c.Info(fmt.Sprintf("agent %s: auto accepted %d pending file(s)", id, accepted))
			}
		})
		s.invalidateClients()
	}
	if a != nil {
		a.line("permissions: " + mode)
	}
	if r != nil {
		r.line("permissions: " + mode)
	}
	s.journal.Append(agent.Entry{Agent: id, Method: "agent.permissions", Detail: mode, Result: "ok"})
	return nil
}

// startACPAgent spawns an ACP agent, creates its session and opens the chat.
// permissions is "ask", "semi" or "auto"; empty uses [agents.acp]. profile is
// the per-agent --mcp-profile selection; empty falls back to the session-level
// Options.MCPProfile and then the configured default_profile chain.
func (s *Session) startACPAgent(command []string, worktree, permissions, profile string) (agent.Info, error) {
	presetOpts := agent.OptionsFor(command)
	command = agent.Resolve(command, true)
	if len(command) == 0 {
		return agent.Info{}, errors.New("empty ACP agent command")
	}
	display := agent.DisplayCommand(command)
	if permissions == "" {
		permissions = s.opts.Agents.ACP.Permissions
	}
	permissions, err := config.ParseACPPermissions(permissions)
	if err != nil {
		return agent.Info{}, err
	}
	dir := s.dir
	if worktree != "" {
		var err error
		dir, err = s.createWorktree(worktree)
		if err != nil {
			return agent.Info{}, err
		}
	}
	// Resolve the shared MCP server set for this agent's workspace (its
	// worktree dir when present) before anything is published: a resolve
	// error fails the start fast, and the snapshot below is immutable from
	// here on (clearSession reuses it without re-reading config). The
	// explicit profile wins over Options.MCPProfile inside agentMCPServers.
	mcpServers, err := s.agentMCPServers(dir, profile)
	if err != nil {
		return agent.Info{}, err
	}
	id := s.nextACPID(command[0])
	logPath := filepath.Join(s.opts.Paths.State, "agents", id+".log")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return agent.Info{}, err
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return agent.Info{}, err
	}
	a := &acpAgent{
		s: s, id: id, command: append([]string(nil), command...), dir: dir, worktree: worktree,
		permissions: permissions, replyNewline: presetOpts.ReplyNewline, log: logFile,
		mcpServers: mcpServers, usage: acpUsage{sessionStartedAt: time.Now()},
	}
	title := strings.Join(display, " ") + " [" + id + "]"
	if worktree != "" {
		title += " @" + worktree
	}
	a.title = title
	cli, err := acp.Start(acp.Options{
		Command:       command,
		Dir:           dir,
		Env:           []string{"EZH_SESSION=" + s.opts.Name, "EZH_AGENT_ID=" + id},
		Log:           logFile,
		Debug:         s.opts.Agents.ACP.Debug,
		Version:       s.clientVersion(),
		OnUpdate:      a.update,
		OnPermission:  a.permission,
		OnElicitation: a.elicitation,
		OnExit:        a.exit,
	})
	if err != nil {
		_ = logFile.Close()
		return agent.Info{}, err
	}
	a.cli = cli
	a.mu.Lock()
	dead := a.closed
	a.mu.Unlock()
	if dead {
		return agent.Info{}, fmt.Errorf("ACP agent %s exited during startup", display[0])
	}
	s.acpMu.Lock()
	s.acpSet[id] = a
	s.acpMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	hello, err := cli.Initialize(ctx, acp.Implementation{Name: "ezh", Version: s.clientVersion()})
	var sess acp.SessionInfo
	if err == nil {
		sess, err = cli.NewSessionDetailed(ctx, dir, mcpServers...)
	}
	if err != nil {
		s.removeACP(id)
		_ = cli.Close()
		hint := ""
		if acp.IsAuthRequired(err) {
			hint = acpAuthHint(command)
		}
		return agent.Info{}, fmt.Errorf("ACP agent %s: %w%s", display[0], err, hint)
	}

	a.mu.Lock()
	a.setSessionMetaLocked(sess)
	a.lines = append(a.lines, "connected to "+strings.Join(display, " "))
	if hello.AgentInfo.Name != "" {
		a.lines = append(a.lines, "agent: "+strings.TrimSpace(hello.AgentInfo.Name+" "+hello.AgentInfo.Version))
	}
	if banner := formatModelEffortBanner(a.currentModelEffortLocked()); banner != "" {
		a.lines = append(a.lines, banner)
	}
	if worktree != "" {
		a.lines = append(a.lines, "worktree: "+dir+" (branch "+worktree+")")
	}
	if a.permissions != config.ACPAsk {
		a.lines = append(a.lines, "permissions: "+a.permissions)
	}
	if s.opts.Agents.ACP.Debug {
		a.lines = append(a.lines, "debug log: "+logPath)
	}
	a.mu.Unlock()
	if len(mcpServers) > 0 {
		// Names only — never env values (they may hold expanded secrets).
		names := strings.Join(mcpServerNames(mcpServers), ", ")
		a.line("mcp: " + names)
		s.journal.Append(agent.Entry{Agent: id, Method: "mcp.servers", Detail: names, Result: "ok"})
	}
	s.journal.Append(agent.Entry{Agent: id, Method: "acp.session", Detail: strings.Join(display, " "), Result: "ok"})
	s.showChat(a)
	s.syncAgentStatus()
	return a.info(), nil
}

// clientVersion is the ezh version reported to ACP agents in clientInfo. Some
// agents reject initialize with an empty or missing version, so a direct
// embedder that does not set Options.Version still gets a usable one.
func (s *Session) clientVersion() string {
	if s.opts.Version != "" {
		return s.opts.Version
	}
	return "dev"
}

// acpAuthHint names the command that refreshes cached credentials for a known
// CLI. Antigravity keeps its ACP sign-in separate from the interactive TUI,
// and `agy acp --login` is its terminal flow.
func acpAuthHint(command []string) string {
	if isAgyCommand(command) {
		return " (run `agy acp --login` or sign in with `agy` first)"
	}
	return " (authenticate the agent outside ezh first)"
}

func (s *Session) nextACPID(command string) string {
	base := agent.SanitizeName(filepath.Base(command))
	s.acpMu.Lock()
	defer s.acpMu.Unlock()
	for {
		s.acpNext++
		id := fmt.Sprintf("%s-acp-%d", base, s.acpNext)
		if _, used := s.acpSet[id]; !used {
			return id
		}
	}
}

func (s *Session) acpAgent(id string) *acpAgent {
	s.acpMu.Lock()
	defer s.acpMu.Unlock()
	return s.acpSet[id]
}

func (s *Session) removeACP(id string) {
	s.acpMu.Lock()
	delete(s.acpSet, id)
	s.acpMu.Unlock()
}

func (s *Session) acpList() []agent.Info {
	s.acpMu.Lock()
	list := make([]agent.Info, 0, len(s.acpSet))
	for _, a := range s.acpSet {
		list = append(list, a.info())
	}
	s.acpMu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list
}

// acpRunning counts ACP and Pi RPC conversations that have not exited.
func (s *Session) acpRunning() int {
	s.acpMu.Lock()
	defer s.acpMu.Unlock()
	return len(s.acpSet) + len(s.rpcSet)
}

func (s *Session) allAgents() []agent.Info {
	list := s.agents.List()
	s.acpMu.Lock()
	for i := range list {
		if s.ptyAuto[list[i].ID] {
			list[i].Permissions = config.ACPAuto
		}
	}
	s.acpMu.Unlock()
	list = append(list, s.acpList()...)
	return append(list, s.rpcList()...)
}

func (s *Session) isPTYAgent(id string) bool {
	if id == "" {
		return false
	}
	_, info, ok := s.agents.Get(id)
	return ok && info.Running
}

// isSessionAutoAgent reports whether id is a running agent whose diff review
// supports the session-local `[Auto session]` toggle (PTY, ACP, or Pi RPC).
func (s *Session) isSessionAutoAgent(id string) bool {
	if s.isPTYAgent(id) {
		return true
	}
	if a := s.acpAgent(id); a != nil {
		a.mu.Lock()
		running := !a.closed
		a.mu.Unlock()
		return running
	}
	if r := s.rpcAgent(id); r != nil {
		r.mu.Lock()
		running := !r.closed
		r.mu.Unlock()
		return running
	}
	return false
}

func (s *Session) acpDiffAuto(id string) bool {
	a := s.acpAgent(id)
	if a == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return !a.closed && a.diffAuto
}

func (s *Session) enableReviewSessionAuto(id string) {
	if a := s.acpAgent(id); a != nil {
		a.mu.Lock()
		if a.closed {
			a.mu.Unlock()
			s.run(func(c *core.Core) { c.Warn(fmt.Sprintf("agent: ACP agent %s has exited", id)) })
			return
		}
		a.diffAuto = true
		a.mu.Unlock()
		s.run(func(c *core.Core) {
			c.AcceptAgentChanges(id)
			c.Info("agent " + id + ": auto-accepting diffs for this session")
		})
		s.invalidateClients()
		a.line("diff review: auto (this session)")
		s.journal.Append(agent.Entry{Agent: id, Method: "agent.diff_auto", Detail: "auto", Result: "ok"})
		return
	}
	if err := s.setAgentPermissions(id, config.ACPAuto); err != nil {
		s.run(func(c *core.Core) { c.Warn("agent: " + rpcText(err)) })
		return
	}
	s.run(func(c *core.Core) {
		c.Info("agent " + id + ": auto-accepting diffs for this session")
	})
}

func (s *Session) agentAuto(id string) bool {
	if s.acpDiffAuto(id) {
		return true
	}
	for _, info := range s.allAgents() {
		if info.ID == id {
			return info.Running && info.Permissions == config.ACPAuto
		}
	}
	return false
}

// externalReviewAgent identifies the only running agent that can change the
// project directly. With several such agents the writer cannot be attributed
// reliably from a filesystem event, so no automatic review is opened.
func (s *Session) externalReviewAgent() string {
	id := ""
	for _, info := range s.allAgents() {
		if !info.Running || info.Dir != s.dir || info.Worktree != "" || info.Permissions == config.ACPAuto || s.acpDiffAuto(info.ID) {
			continue
		}
		if id != "" {
			return ""
		}
		id = info.ID
	}
	return id
}

// showChat renders an ACP conversation, keeping the server's transcript as
// the source of truth.
func (s *Session) showChat(a *acpAgent) {
	a.mu.Lock()
	lines := append([]string(nil), a.lines...)
	busy, status := a.busy, ""
	if busy {
		status = "working"
	}
	a.mu.Unlock()
	s.run(func(c *core.Core) { c.ShowChat(a.id, a.title, lines, busy, status) })
	s.invalidateClients()
}

func (s *Session) closeACPAgent(id string) error {
	a := s.acpAgent(id)
	if a == nil {
		return fmt.Errorf("unknown agent %s", id)
	}
	s.removeACP(id)
	err := a.cli.Close()
	s.invalidateClients()
	s.run(func(c *core.Core) {
		c.CloseTerminal(id)
	})
	s.resizeAgents()
	s.syncAgentStatus()
	return err
}

func (s *Session) closeAllACP() {
	s.acpMu.Lock()
	list := make([]*acpAgent, 0, len(s.acpSet))
	for _, a := range s.acpSet {
		list = append(list, a)
	}
	s.acpSet = make(map[string]*acpAgent)
	rpcList := make([]*piRPCAgent, 0, len(s.rpcSet))
	for _, r := range s.rpcSet {
		rpcList = append(rpcList, r)
	}
	s.rpcSet = make(map[string]*piRPCAgent)
	s.acpMu.Unlock()
	for _, a := range list {
		_ = a.cli.Close()
	}
	for _, r := range rpcList {
		_ = r.cli.Close()
	}
}

// serveChatRequests runs ACP actions away from the core goroutine.
func (s *Session) serveChatRequests() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case req := <-s.chatReqs:
			s.handleChatRequest(req)
		}
	}
}

func (s *Session) handleChatRequest(req core.ChatRequest) {
	a := s.acpAgent(req.ID)
	if a == nil {
		if r := s.rpcAgent(req.ID); r != nil {
			r.handleChatRequest(req)
		}
		return
	}
	switch req.Kind {
	case core.ChatPrompt:
		a.handleChatPrompt(req.Text)
	case core.ChatUsage:
		go a.showUsage()
	case core.ChatConfig:
		go a.handleConfigCommand(req.Text)
	case core.ChatCancel:
		a.mu.Lock()
		a.pendingFollowUp = ""
		a.queue = nil
		a.steerPending = ""
		a.mu.Unlock()
		a.syncQueue()
		a.cli.Cancel()
		s.cancelApprovals(a.id)
		s.cancelQuestions(a.id)
	case core.ChatClose:
		s.run(func(c *core.Core) { c.CloseChat(a.id, "closing agent") })
		_ = s.closeACPAgent(a.id)
	}
}

func parseCompactCommand(text string) (cmd, rest string, ok bool) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "/") {
		return "", "", false
	}
	name := trimmed[1:]
	if idx := strings.IndexAny(name, " \t\n"); idx >= 0 {
		rest = strings.TrimSpace(name[idx+1:])
		name = name[:idx]
	}
	lower := strings.ToLower(name)
	if lower == "compact" || lower == "compress" {
		return lower, rest, true
	}
	return "", "", false
}

func (a *acpAgent) resolveCompactCommandLocked(cmd, rest string) string {
	var hasCompact, hasCompress bool
	for _, c := range a.availableCommands {
		name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(c.Name), "/"))
		switch name {
		case "compact":
			hasCompact = true
		case "compress":
			hasCompress = true
		}
	}
	target := cmd
	if cmd == "compress" && hasCompact && !hasCompress {
		target = "compact"
	} else if cmd == "compact" && hasCompress && !hasCompact {
		target = "compress"
	}
	if rest != "" {
		return "/" + target + " " + rest
	}
	return "/" + target
}

func (a *acpAgent) recordTurnUsageLocked(u acp.TurnUsage) {
	total := u.TotalTokens
	if total == 0 {
		total = u.InputTokens + u.OutputTokens + u.ThoughtTokens
	}
	u.TotalTokens = total
	a.usage.lastTurn = u
	a.usage.totalInput += u.InputTokens
	a.usage.totalOutput += u.OutputTokens
	a.usage.totalThought += u.ThoughtTokens
	a.usage.totalCachedRead += u.CachedReadTokens
	a.usage.totalCachedWrite += u.CachedWriteTokens
	a.usage.totalTokens += total
	a.usage.hasTurnUsage = true
}

func (a *acpAgent) prompt(text string) {
	a.runPrompt(text, false, false, false)
}

func (a *acpAgent) promptWithEcho(text string, echoToCore bool) {
	a.runPrompt(text, echoToCore, false, false)
}

// runPrompt runs one turn. claimed reports whether the caller (drain or the
// turn tail) already claimed the turn slot under the lock; skipEcho reports
// whether the message was already echoed to the transcript when it was
// captured (queued follow-up or steer).
func (a *acpAgent) runPrompt(text string, echoToCore, skipEcho, claimed bool) {
	trimmed := strings.TrimSpace(text)
	local := trimmed == "/clear" || trimmed == "/usage" || strings.HasPrefix(trimmed, "/usage ")
	if !local {
		if _, _, isCfg := parseConfigCommand(text); isCfg {
			local = true
		}
	}
	if local && claimed {
		// Local commands manage busy themselves; release the claimed turn
		// slot before running one.
		a.mu.Lock()
		open := !a.closed
		if open {
			a.busy = false
		}
		a.mu.Unlock()
		if open {
			a.s.run(func(c *core.Core) { c.SetChatBusy(a.id, false, "") })
			a.s.invalidateClients()
		}
	}
	if trimmed == "/clear" {
		a.clearSession()
		return
	}
	if trimmed == "/usage" || strings.HasPrefix(trimmed, "/usage ") {
		a.showUsage()
		return
	}
	if _, _, isCfg := parseConfigCommand(text); isCfg {
		a.handleConfigCommand(text)
		return
	}
	compactCmd, compactRest, isCompact := parseCompactCommand(text)
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	if !claimed && a.busy {
		a.mu.Unlock()
		a.enqueueFollowUp(text)
		return
	}
	sendText := text
	status := "working"
	if isCompact {
		sendText = a.resolveCompactCommandLocked(compactCmd, compactRest)
		status = "compacting"
	}
	a.busy = true
	a.usage.activeTask = status
	a.usage.turnStartedAt = time.Now()
	a.messageKey = ""
	addBlank := a.replyNewline || strings.HasPrefix(text, "/")
	if !skipEcho {
		a.lines = append(a.lines, "you: "+text)
		if addBlank {
			a.lines = append(a.lines, "")
		}
	}
	a.mu.Unlock()
	a.s.run(func(c *core.Core) {
		if echoToCore && !skipEcho {
			c.ChatLine(a.id, "you: "+text)
			if addBlank {
				c.ChatLine(a.id, "")
			}
		}
		c.SetChatBusy(a.id, true, status)
	})
	a.s.invalidateClients()

	ctx := a.s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := a.cli.PromptDetailed(ctx, sendText)

	a.mu.Lock()
	a.lastTurnDur = time.Since(a.usage.turnStartedAt)
	if a.usage.turnStartedAt.IsZero() {
		a.lastTurnDur = 0
	}
	if err != nil {
		a.lastErr = err.Error()
		a.lastStop = "error"
	} else {
		a.lastErr = ""
		a.lastStop = string(res.StopReason)
	}
	a.usage.activeTask = ""
	a.usage.turnStartedAt = time.Time{}
	// A steer message, a pending question answer, or a queued follow-up
	// continues the turn: the agent stays busy and the continuation
	// reuses this turn slot, so no submission can slip in between.
	next, skipNext := a.popNextLocked()
	if next == "" {
		a.busy = false
	}
	if err == nil {
		if isCompact {
			a.usage.compactions++
		} else {
			a.usage.turns++
		}
	}
	if res.Usage != nil {
		a.recordTurnUsageLocked(*res.Usage)
	}
	closed := a.closed
	a.mu.Unlock()
	if closed {
		return
	}
	switch {
	case err != nil:
		a.line("error: " + err.Error())
	case isCompact:
		if res.StopReason != "" && res.StopReason != "end_turn" {
			a.line("— compacted (" + res.StopReason + ")")
		} else {
			a.line("— compacted")
		}
	case res.StopReason != "":
		a.line("— " + res.StopReason)
	default:
		a.line("— turn finished")
	}
	a.syncQueue()
	if next == "" {
		a.s.run(func(c *core.Core) { c.SetChatBusy(a.id, false, "") })
	}
	a.s.invalidateClients()
	method := "acp.prompt"
	detail := firstLine(text)
	if isCompact {
		method = "acp.compact"
		detail = firstLine(sendText)
	}
	a.s.journal.Append(agent.Entry{Agent: a.id, Method: method, Detail: detail, Result: "ok"})
	if next != "" {
		// pendingFollowUp (skipNext == false) echoes like a regular prompt;
		// queued and steer messages were echoed when they were captured.
		go a.runPrompt(next, !skipNext, skipNext, true)
	}
}

func (a *acpAgent) showUsage() {
	var (
		quota    *agyQuota
		quotaErr error
	)
	if isAgyCommand(a.command) {
		quota, quotaErr = fetchAgyQuota(a.s.ctx, a.command[0], a.dir)
		if a.s.ctx != nil && a.s.ctx.Err() != nil {
			return
		}
	}

	a.mu.Lock()
	busy := a.busy
	closed := a.closed
	u := a.usage
	cmds := append([]acp.AvailableCommand(nil), a.availableCommands...)
	modelLabel, effortLabel := a.currentModelEffortLocked()
	a.mu.Unlock()

	now := time.Now()
	state := "idle"
	switch {
	case closed:
		state = "exited"
	case busy:
		task := u.activeTask
		if task == "" {
			task = "working"
		}
		if !u.turnStartedAt.IsZero() {
			state = fmt.Sprintf("%s (%s)", task, formatShortDuration(now.Sub(u.turnStartedAt)))
		} else {
			state = task
		}
	}

	var b strings.Builder
	b.WriteString("usage: ")
	b.WriteString(state)
	if modelLabel != "" && effortLabel != "" {
		fmt.Fprintf(&b, "\n  model: %s (effort: %s)", modelLabel, effortLabel)
	} else if modelLabel != "" {
		fmt.Fprintf(&b, "\n  model: %s", modelLabel)
	} else if effortLabel != "" {
		fmt.Fprintf(&b, "\n  effort: %s", effortLabel)
	}

	if u.hasContext && u.contextSize > 0 {
		pct := float64(u.contextUsed) * 100 / float64(u.contextSize)
		fmt.Fprintf(&b, "\n  context: %s / %s tokens (%.1f%%) %s",
			formatTokenCount(u.contextUsed), formatTokenCount(u.contextSize), pct, usageBar(pct, 16))
	} else if u.hasContext {
		fmt.Fprintf(&b, "\n  context: %s tokens", formatTokenCount(u.contextUsed))
	} else if !u.hasTurnUsage {
		b.WriteString("\n  context: not reported by agent yet")
	}

	if u.hasCost {
		cur := u.costCurrency
		if cur == "" {
			cur = "USD"
		}
		fmt.Fprintf(&b, "\n  cost: %.4f %s", u.costAmount, cur)
	}

	if u.hasTurnUsage {
		fmt.Fprintf(&b, "\n  tokens: %s total (in %s · out %s",
			formatTokenCount(u.totalTokens), formatTokenCount(u.totalInput), formatTokenCount(u.totalOutput))
		if u.totalCachedRead > 0 {
			fmt.Fprintf(&b, " · cache %s", formatTokenCount(u.totalCachedRead))
		}
		if u.totalThought > 0 {
			fmt.Fprintf(&b, " · thought %s", formatTokenCount(u.totalThought))
		}
		b.WriteByte(')')
		if u.lastTurn.TotalTokens > 0 {
			fmt.Fprintf(&b, "\n  last turn: %s (in %s · out %s)",
				formatTokenCount(u.lastTurn.TotalTokens), formatTokenCount(u.lastTurn.InputTokens), formatTokenCount(u.lastTurn.OutputTokens))
		}
	}

	var sessParts []string
	sessParts = append(sessParts, fmt.Sprintf("%d turns", u.turns))
	if u.compactions > 0 {
		sessParts = append(sessParts, fmt.Sprintf("%d compact", u.compactions))
	}
	if !u.sessionStartedAt.IsZero() {
		sessParts = append(sessParts, formatShortDuration(now.Sub(u.sessionStartedAt)))
	}
	b.WriteString("\n  session: " + strings.Join(sessParts, " · "))

	formatAgyQuota(&b, quota, quotaErr, now)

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

	a.resetMessage()
	a.line(b.String())
	a.s.journal.Append(agent.Entry{Agent: a.id, Method: "acp.usage", Detail: state, Result: "ok"})
}

func formatTokenCount(n int64) string {
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		return s
	}
	neg := false
	if s[0] == '-' {
		neg = true
		s = s[1:]
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
		if len(s) > rem {
			b.WriteByte(',')
		}
	}
	for i := rem; i < len(s); i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func usageBar(pct float64, width int) string {
	if width <= 0 {
		return ""
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	filled := int(pct/100*float64(width) + 0.5)
	if filled > width {
		filled = width
	}
	return "[" + strings.Repeat("█", filled) + strings.Repeat("░", width-filled) + "]"
}

func formatShortDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	sec := int(d.Seconds())
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	min := sec / 60
	sec %= 60
	if min < 60 {
		return fmt.Sprintf("%dm%02ds", min, sec)
	}
	hr := min / 60
	min %= 60
	return fmt.Sprintf("%dh%02dm", hr, min)
}

func (a *acpAgent) clearSession() {
	a.mu.Lock()
	if a.busy || a.closed {
		a.mu.Unlock()
		return
	}
	a.busy = true
	a.mu.Unlock()
	a.s.run(func(c *core.Core) { c.SetChatBusy(a.id, true, "starting new chat") })
	a.s.invalidateClients()

	ctx := a.s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	sess, err := a.cli.NewSessionDetailed(ctx, a.dir, a.mcpServers...)
	cancel()
	if err != nil {
		a.mu.Lock()
		a.busy = false
		a.mu.Unlock()
		a.line("error: new chat: " + err.Error())
		a.s.run(func(c *core.Core) { c.SetChatBusy(a.id, false, "") })
		return
	}

	a.mu.Lock()
	a.setSessionMetaLocked(sess)
	a.lines = a.lines[:0]
	a.messageKey = ""
	a.busy = false
	a.queue = nil
	a.steerPending = ""
	a.usage = acpUsage{sessionStartedAt: time.Now()}
	a.mu.Unlock()
	a.s.run(func(c *core.Core) {
		c.ClearChat(a.id)
		c.SetChatBusy(a.id, false, "")
		c.SetChatQueued(a.id, 0)
	})
	a.s.invalidateClients()
	a.s.journal.Append(agent.Entry{Agent: a.id, Method: "acp.session.new", Detail: "/clear", Result: "ok"})
}

func (a *acpAgent) line(text string) {
	a.mu.Lock()
	a.lines = append(a.lines, text)
	a.mu.Unlock()
	a.s.run(func(c *core.Core) { c.ChatLine(a.id, text) })
	a.s.invalidateClients()
}

func (a *acpAgent) resetMessage() {
	a.mu.Lock()
	a.messageKey = ""
	a.mu.Unlock()
}

func (a *acpAgent) chunk(key, prefix, text string) {
	a.mu.Lock()
	start := len(a.lines) == 0 || a.messageKey != key
	var line, add string
	if start {
		a.messageKey = key
		line = prefix + text
		a.lines = append(a.lines, line)
	} else {
		add = text
		a.lines[len(a.lines)-1] += text
	}
	a.mu.Unlock()
	if start {
		a.s.run(func(c *core.Core) { c.ChatLine(a.id, line) })
	} else {
		a.s.run(func(c *core.Core) { c.ChatAppend(a.id, add) })
	}
	a.s.invalidateClients()
}

// update maps one ACP session/update to transcript lines.
func (a *acpAgent) update(u acp.SessionUpdate) {
	switch u.SessionUpdate {
	case "agent_message_chunk":
		if u.Content != nil && u.Content.Type == "text" {
			a.chunk("agent:"+u.MessageID, "agent: ", u.Content.Text)
		}
	case "agent_thought_chunk":
		if u.Content != nil && u.Content.Type == "text" {
			a.chunk("thought:"+u.MessageID, "thinking: ", u.Content.Text)
		}
	case "tool_call":
		title := u.Title
		if title == "" {
			title = u.Name
		}
		if title == "" {
			title = u.ToolCallID
		}
		a.resetMessage()
		a.line("tool: " + title + statusSuffix(u.Status))
	case "tool_call_update":
		a.resetMessage()
		if u.Status != "" {
			a.line("tool: " + u.ToolCallID + " " + u.Status)
		}
		if u.Content != nil && u.Content.Type == "text" && u.Content.Text != "" {
			a.line("  " + u.Content.Text)
		}
	case "plan":
		a.resetMessage()
		a.line("plan:")
		for _, entry := range u.Entries {
			a.line("  [" + entry.Status + "] " + entry.Content)
		}
	case "current_mode_update":
		if u.CurrentModeID != "" {
			a.line("mode: " + u.CurrentModeID)
		}
	case "available_commands_update":
		a.mu.Lock()
		a.availableCommands = append(a.availableCommands[:0], u.AvailableCommands...)
		a.mu.Unlock()
	case "config_option_update":
		a.mu.Lock()
		a.configOptions = append(a.configOptions[:0], u.ConfigOptions...)
		a.mu.Unlock()
	case "usage_update":
		a.mu.Lock()
		if u.Size > 0 || u.Used > 0 {
			a.usage.contextUsed = u.Used
			a.usage.contextSize = u.Size
			a.usage.hasContext = true
		}
		if u.Cost != nil {
			a.usage.costAmount = u.Cost.Amount
			a.usage.costCurrency = u.Cost.Currency
			a.usage.hasCost = true
		}
		if u.Usage != nil {
			a.recordTurnUsageLocked(*u.Usage)
		}
		a.mu.Unlock()
	case "compaction_update":
		if u.Status != "" {
			a.resetMessage()
			a.line("compact: " + u.Status)
		}
		if u.Content != nil && u.Content.Type == "text" && u.Content.Text != "" {
			a.chunk("compact:"+u.MessageID, "agent: ", u.Content.Text)
		}
	case "compaction_summary_chunk":
		if u.Content != nil && u.Content.Type == "text" {
			a.chunk("compact:"+u.MessageID, "agent: ", u.Content.Text)
		}
	}
}

func statusSuffix(status string) string {
	if status == "" {
		return ""
	}
	return " [" + status + "]"
}

func (a *acpAgent) permission(p acp.PermissionRequest) acp.PermissionOutcome {
	if acp.IsChoicePermission(p) {
		return a.choicePermission(p)
	}
	title := p.ToolCall.Title
	if title == "" {
		title = p.ToolCall.Kind
	}
	if title == "" {
		title = "tool call"
	}
	if option, ok := autoPermissionOption(a.permissionMode(), a.s.opts.Agents.ACP, p); ok {
		a.line("auto-approved: " + title)
		a.s.journal.Append(agent.Entry{Agent: a.id, Method: "acp.tool", Detail: title, Result: "auto-approved"})
		return acp.PermissionOutcome{Outcome: "selected", OptionID: option}
	}
	var ans approvalAnswer
	var answered bool
	if choices := acpPermissionChoices(p.Options); choices != nil {
		// The request offers allow_always/reject_always: show every option.
		ans, answered = a.s.askACPPermissionFor(a.s.ctx, a.id, core.ApprovalMethodACPTool, title, choices)
	} else {
		allow, ok := a.s.askApprovalFor(a.s.ctx, a.id, core.ApprovalMethodACPTool, title)
		ans, answered = approvalAnswer{allow: allow}, ok
	}
	if !answered {
		return acp.PermissionOutcome{Outcome: "cancelled"}
	}
	want, preferAlways := "reject", false
	if ans.allow {
		want = "allow"
	}
	switch ans.option {
	case core.ApprovalAllowAlways:
		want, preferAlways = "allow", true
	case core.ApprovalRejectAlways:
		want, preferAlways = "reject", true
	}
	option := pickPermission(p.Options, want, preferAlways)
	if option == "" {
		return acp.PermissionOutcome{Outcome: "cancelled"}
	}
	a.s.journal.Append(agent.Entry{Agent: a.id, Method: "acp.tool", Detail: title, Result: permissionResult(p.Options, option)})
	return acp.PermissionOutcome{Outcome: "selected", OptionID: option}
}

func (a *acpAgent) choicePermission(p acp.PermissionRequest) acp.PermissionOutcome {
	title := p.ToolCall.Title
	if title == "" {
		title = "Choose an option"
	}
	opts := make([]core.QuestionOption, len(p.Options))
	for i, o := range p.Options {
		label := o.Name
		if label == "" {
			label = o.OptionID
		}
		opts[i] = core.QuestionOption{Value: o.OptionID, Label: label}
	}
	fields := []core.QuestionField{{
		Key:         "option",
		Kind:        core.QuestionSingle,
		Required:    true,
		AllowCustom: true,
		Options:     opts,
	}}
	a.resetMessage()
	a.line("question: " + firstLine(title))
	res, err := a.s.askQuestionCore(a.s.ctx, a.id, "acp.question", title, nil, fields)
	if err != nil || res.Cancelled || res.Declined || res.Answer == "" {
		a.line("question cancelled")
		a.s.journal.Append(agent.Entry{Agent: a.id, Method: "acp.question", Detail: firstLine(title), Result: "cancelled"})
		return acp.PermissionOutcome{Outcome: "cancelled"}
	}
	if res.Custom {
		a.mu.Lock()
		a.pendingFollowUp = res.Answer
		a.mu.Unlock()
		a.line("answer: " + res.Answer)
		a.s.journal.Append(agent.Entry{Agent: a.id, Method: "acp.question", Detail: firstLine(title), Result: "custom"})
		return acp.PermissionOutcome{Outcome: "cancelled"}
	}
	chosenLabel := res.Answer
	for _, o := range opts {
		if o.Value == res.Answer {
			chosenLabel = o.Label
			break
		}
	}
	a.line("answer: " + chosenLabel)
	a.s.journal.Append(agent.Entry{Agent: a.id, Method: "acp.question", Detail: firstLine(title), Result: "selected"})
	return acp.PermissionOutcome{Outcome: "selected", OptionID: res.Answer}
}

func (a *acpAgent) elicitation(req acp.ElicitationRequest) acp.ElicitationResult {
	msg := strings.TrimSpace(req.Message)
	if msg == "" {
		msg = "Agent asks"
	}
	fields := elicitationFields(req.RequestedSchema)
	a.resetMessage()
	a.line("question: " + firstLine(msg))
	res, err := a.s.askQuestionCore(a.s.ctx, a.id, "acp.elicitation", msg, nil, fields)
	if err != nil || res.Cancelled {
		a.line("question cancelled")
		a.s.journal.Append(agent.Entry{Agent: a.id, Method: "acp.elicitation", Detail: firstLine(msg), Result: "cancelled"})
		return acp.ElicitationResult{Action: "cancel"}
	}
	if res.Declined {
		a.line("question declined")
		a.s.journal.Append(agent.Entry{Agent: a.id, Method: "acp.elicitation", Detail: firstLine(msg), Result: "declined"})
		return acp.ElicitationResult{Action: "decline"}
	}
	content := make(map[string]any, len(fields))
	var summary []string
	for i, f := range fields {
		if i >= len(res.Fields) {
			break
		}
		ans := res.Fields[i]
		switch f.Kind {
		case core.QuestionSingle:
			if ans.Value != "" {
				content[f.Key] = ans.Value
				summary = append(summary, formatFieldSummary(f, optionLabelFor(f.Options, ans.Value), len(fields) > 1))
			}
		case core.QuestionMulti:
			if len(ans.Values) > 0 || f.Required {
				vals := ans.Values
				if vals == nil {
					vals = []string{}
				}
				content[f.Key] = vals
				labels := make([]string, len(vals))
				for j, v := range vals {
					labels[j] = optionLabelFor(f.Options, v)
				}
				summary = append(summary, formatFieldSummary(f, strings.Join(labels, ", "), len(fields) > 1))
			}
		case core.QuestionBool:
			if ans.Index >= 0 {
				content[f.Key] = ans.Bool
				valText := "No"
				if ans.Bool {
					valText = "Yes"
				}
				summary = append(summary, formatFieldSummary(f, valText, len(fields) > 1))
			}
		case core.QuestionInteger:
			if ans.Value != "" {
				if n, parseErr := strconv.ParseInt(ans.Value, 10, 64); parseErr == nil {
					content[f.Key] = n
					summary = append(summary, formatFieldSummary(f, ans.Value, len(fields) > 1))
				}
			}
		case core.QuestionNumber:
			if ans.Value != "" {
				if n, parseErr := strconv.ParseFloat(ans.Value, 64); parseErr == nil {
					content[f.Key] = n
					summary = append(summary, formatFieldSummary(f, ans.Value, len(fields) > 1))
				}
			}
		case core.QuestionText:
			if ans.Value != "" || f.Required {
				content[f.Key] = ans.Value
				if ans.Value != "" {
					summary = append(summary, formatFieldSummary(f, ans.Value, len(fields) > 1))
				}
			}
		}
	}
	if len(summary) > 0 {
		a.line("answer: " + strings.Join(summary, " · "))
	} else {
		a.line("answer: confirmed")
	}
	a.s.journal.Append(agent.Entry{Agent: a.id, Method: "acp.elicitation", Detail: firstLine(msg), Result: "accepted"})
	return acp.ElicitationResult{Action: "accept", Content: content}
}

func elicitationFields(schema *acp.ElicitationSchema) []core.QuestionField {
	if schema == nil || len(schema.Properties) == 0 {
		return nil
	}
	fields := make([]core.QuestionField, 0, len(schema.Properties))
	for _, p := range schema.Properties {
		label := p.Title
		if label == "" {
			label = p.Name
		}
		f := core.QuestionField{
			Key:         p.Name,
			Label:       label,
			Description: p.Description,
			Required:    p.Required,
			MinItems:    p.MinItems,
			MaxItems:    p.MaxItems,
			HasMinItems: p.HasMinItems,
			HasMaxItems: p.HasMaxItems,
		}
		switch {
		case p.Multi:
			f.Kind = core.QuestionMulti
			f.AllowCustom = true
			f.Options = toQuestionOptions(p.Options)
			f.Defaults = defaultStrings(p.Default)
		case len(p.Options) > 0:
			f.Kind = core.QuestionSingle
			f.AllowCustom = true
			f.Options = toQuestionOptions(p.Options)
			f.Default = defaultScalar(p.Default)
		case p.Type == "boolean":
			f.Kind = core.QuestionBool
			f.Default = defaultScalar(p.Default)
		case p.Type == "integer":
			f.Kind = core.QuestionInteger
			f.Default = defaultScalar(p.Default)
		case p.Type == "number":
			f.Kind = core.QuestionNumber
			f.Default = defaultScalar(p.Default)
		default:
			f.Kind = core.QuestionText
			f.Default = defaultScalar(p.Default)
		}
		fields = append(fields, f)
	}
	return fields
}

func toQuestionOptions(in []acp.ElicitationOption) []core.QuestionOption {
	out := make([]core.QuestionOption, len(in))
	for i, o := range in {
		out[i] = core.QuestionOption{
			Value:       o.Value,
			Label:       o.Title,
			Description: o.Description,
		}
	}
	return out
}

func defaultScalar(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}

func defaultStrings(v any) []string {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		if s := defaultScalar(item); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func optionLabelFor(opts []core.QuestionOption, val string) string {
	for _, o := range opts {
		if o.Value == val {
			return o.Label
		}
	}
	return val
}

func formatFieldSummary(f core.QuestionField, val string, multiField bool) string {
	if !multiField || f.Label == "" {
		return val
	}
	return f.Label + "=" + val
}

// autoPermissionOption answers a request without the approvals window when the
// mode allows it. Auto mode prefers allow_always so the agent stops asking;
// semi mode takes allow_once and keeps every decision with ezh.
func autoPermissionOption(mode string, cfg config.ACPAgents, p acp.PermissionRequest) (string, bool) {
	switch mode {
	case config.ACPAuto:
		option := pickPermission(p.Options, "allow", true)
		return option, option != ""
	case config.ACPSemi:
		if !cfg.AutoApproves(p.ToolCall.Kind) {
			return "", false
		}
		option := pickPermission(p.Options, "allow", false)
		return option, option != ""
	}
	return "", false
}

// pickPermission returns the option for a decision. preferAlways makes an
// allow_always option win over allow_once; otherwise the agent's option order
// decides, as before.
func pickPermission(options []acp.PermissionOption, kind string, preferAlways bool) string {
	if preferAlways {
		for _, o := range options {
			if o.Kind == kind+"_always" {
				return o.OptionID
			}
		}
	}
	for _, o := range options {
		if o.Kind == kind+"_once" || o.Kind == kind+"_always" {
			return o.OptionID
		}
	}
	for _, o := range options {
		if strings.HasPrefix(o.Kind, kind) {
			return o.OptionID
		}
	}
	return ""
}

// acpPermissionChoices lists the standard options of a permission request in
// decision order for the approvals window. It returns nil when the request
// only offers the binary allow_once/reject_once prompt, which keeps the
// compact two-key flow.
func acpPermissionChoices(options []acp.PermissionOption) []core.ApprovalOption {
	hasAlways := false
	for _, o := range options {
		if o.Kind == "allow_always" || o.Kind == "reject_always" {
			hasAlways = true
		}
	}
	if !hasAlways {
		return nil
	}
	kinds := []struct{ kind, label string }{
		{"allow_once", "Allow once"},
		{"allow_always", "Allow always"},
		{"reject_once", "Reject once"},
		{"reject_always", "Reject always"},
	}
	var out []core.ApprovalOption
	for _, k := range kinds {
		for _, o := range options {
			if o.Kind == k.kind {
				out = append(out, core.ApprovalOption{Value: k.kind, Label: k.label})
				break
			}
		}
	}
	return out
}

// permissionResult maps the selected option to its journal result: allowed,
// allowed-always, rejected or rejected-always.
func permissionResult(options []acp.PermissionOption, optionID string) string {
	for _, o := range options {
		if o.OptionID != optionID {
			continue
		}
		switch o.Kind {
		case "allow_once":
			return "allowed"
		case "allow_always":
			return "allowed-always"
		case "reject_always":
			return "rejected-always"
		}
		if strings.HasPrefix(o.Kind, "allow") {
			return "allowed"
		}
		return "rejected"
	}
	return "rejected"
}

func (a *acpAgent) exit(err error) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.closed = true
	a.busy = false
	a.pendingFollowUp = ""
	a.queue = nil
	a.steerPending = ""
	a.exitCode = exitCode(err)
	status := "agent exited"
	if a.exitCode < 0 {
		status = "agent stopped"
	}
	a.lines = append(a.lines, status)
	if a.log != nil {
		_ = a.log.Close()
		a.log = nil
	}
	id := a.id
	a.mu.Unlock()
	a.s.removeACP(id)
	a.s.cancelApprovals(id)
	a.s.cancelQuestions(id)
	a.s.run(func(c *core.Core) { c.CloseChat(id, status) })
	a.s.invalidateClients()
	a.s.journal.Append(agent.Entry{Agent: id, Method: "acp.session", Result: "exit"})
	a.s.syncAgentStatus()
}

func firstLine(s string) string {
	if line, _, ok := strings.Cut(s, "\n"); ok {
		return line
	}
	return s
}
