package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/acp"
	"github.com/DmitriiTrifonov/ezh/internal/agent"
	"github.com/DmitriiTrifonov/ezh/internal/core"
)

// acpAgent is one ACP conversation owned by the session. Its transcript is
// kept here, not in the core, so closing and reopening the chat window loses
// nothing.
type acpAgent struct {
	s        *Session
	id       string
	title    string
	command  []string
	dir      string
	worktree string
	cli      *acp.Session
	log      *os.File

	mu         sync.Mutex
	lines      []string
	busy       bool
	closed     bool
	exitCode   int
	messageKey string
}

func (a *acpAgent) info() agent.Info {
	a.mu.Lock()
	defer a.mu.Unlock()
	return agent.Info{
		ID: a.id, Kind: "acp", Command: append([]string(nil), a.command...),
		Dir: a.dir, Worktree: a.worktree, PID: a.cli.PID(),
		Running: !a.closed, ExitCode: a.exitCode,
	}
}

// startACPAgent spawns an ACP agent, creates its session and opens the chat.
func (s *Session) startACPAgent(command []string, worktree string) (agent.Info, error) {
	if len(command) == 0 {
		return agent.Info{}, errors.New("empty ACP agent command")
	}
	dir := s.dir
	if worktree != "" {
		var err error
		dir, err = s.createWorktree(worktree)
		if err != nil {
			return agent.Info{}, err
		}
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
		log: logFile,
	}
	title := strings.Join(command, " ") + " [" + id + "]"
	if worktree != "" {
		title += " @" + worktree
	}
	a.title = title
	cli, err := acp.Start(acp.Options{
		Command:      command,
		Dir:          dir,
		Env:          []string{"EZH_SESSION=" + s.opts.Name, "EZH_AGENT_ID=" + id},
		Log:          logFile,
		OnUpdate:     a.update,
		OnPermission: a.permission,
		OnExit:       a.exit,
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
		return agent.Info{}, fmt.Errorf("ACP agent %s exited during startup", command[0])
	}
	s.acpMu.Lock()
	s.acpSet[id] = a
	s.acpMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	hello, err := cli.Initialize(ctx, acp.Implementation{Name: "ezh"})
	if err == nil {
		_, err = cli.NewSession(ctx, dir)
	}
	if err != nil {
		s.removeACP(id)
		_ = cli.Close()
		hint := ""
		if acp.IsAuthRequired(err) {
			hint = " (authenticate the agent outside ezh first)"
		}
		return agent.Info{}, fmt.Errorf("ACP agent %s: %w%s", command[0], err, hint)
	}

	a.mu.Lock()
	a.lines = append(a.lines, "connected to "+strings.Join(command, " "))
	if hello.AgentInfo.Name != "" {
		a.lines = append(a.lines, "agent: "+strings.TrimSpace(hello.AgentInfo.Name+" "+hello.AgentInfo.Version))
	}
	if worktree != "" {
		a.lines = append(a.lines, "worktree: "+dir+" (branch "+worktree+")")
	}
	a.mu.Unlock()
	s.journal.Append(agent.Entry{Agent: id, Method: "acp.session", Detail: strings.Join(command, " "), Result: "ok"})
	s.showChat(a)
	s.syncAgentStatus()
	return a.info(), nil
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

// acpRunning counts ACP conversations that have not exited.
func (s *Session) acpRunning() int {
	s.acpMu.Lock()
	defer s.acpMu.Unlock()
	return len(s.acpSet)
}

func (s *Session) allAgents() []agent.Info {
	list := s.agents.List()
	return append(list, s.acpList()...)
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
	return a.cli.Close()
}

func (s *Session) closeAllACP() {
	s.acpMu.Lock()
	list := make([]*acpAgent, 0, len(s.acpSet))
	for _, a := range s.acpSet {
		list = append(list, a)
	}
	s.acpSet = make(map[string]*acpAgent)
	s.acpMu.Unlock()
	for _, a := range list {
		_ = a.cli.Close()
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
		return
	}
	switch req.Kind {
	case core.ChatPrompt:
		a.mu.Lock()
		run := !a.busy && !a.closed
		a.mu.Unlock()
		if run {
			go a.prompt(req.Text)
		}
	case core.ChatCancel:
		a.cli.Cancel()
		s.cancelApprovals(a.id)
	case core.ChatClose:
		s.run(func(c *core.Core) { c.CloseChat(a.id, "closing agent") })
		_ = s.closeACPAgent(a.id)
	}
}

func (a *acpAgent) prompt(text string) {
	a.mu.Lock()
	if a.busy || a.closed {
		a.mu.Unlock()
		return
	}
	a.busy = true
	a.lines = append(a.lines, "you: "+text)
	a.mu.Unlock()
	a.s.run(func(c *core.Core) { c.SetChatBusy(a.id, true, "working") })
	a.s.invalidateClients()

	ctx := a.s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	stop, err := a.cli.Prompt(ctx, text)

	a.mu.Lock()
	a.busy = false
	closed := a.closed
	a.mu.Unlock()
	if closed {
		return
	}
	switch {
	case err != nil:
		a.line("error: " + err.Error())
	case stop != "":
		a.line("— " + stop)
	default:
		a.line("— turn finished")
	}
	a.s.run(func(c *core.Core) { c.SetChatBusy(a.id, false, "") })
	a.s.invalidateClients()
	a.s.journal.Append(agent.Entry{Agent: a.id, Method: "acp.prompt", Detail: firstLine(text), Result: "ok"})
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
	}
}

func statusSuffix(status string) string {
	if status == "" {
		return ""
	}
	return " [" + status + "]"
}

func (a *acpAgent) permission(p acp.PermissionRequest) acp.PermissionOutcome {
	title := p.ToolCall.Title
	if title == "" {
		title = p.ToolCall.Kind
	}
	if title == "" {
		title = "tool call"
	}
	allow, answered := a.s.askApprovalFor(a.s.ctx, a.id, "acp.tool", title)
	if !answered {
		return acp.PermissionOutcome{Outcome: "cancelled"}
	}
	want := "reject"
	if allow {
		want = "allow"
	}
	option := pickPermission(p.Options, want)
	if option == "" {
		return acp.PermissionOutcome{Outcome: "cancelled"}
	}
	return acp.PermissionOutcome{Outcome: "selected", OptionID: option}
}

func pickPermission(options []acp.PermissionOption, kind string) string {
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

func (a *acpAgent) exit(err error) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.closed = true
	a.busy = false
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
