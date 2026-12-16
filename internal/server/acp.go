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

// acpAgent is one ACP conversation owned by the session. Its transcript is
// kept here, not in the core, so closing and reopening the chat window loses
// nothing.
type acpAgent struct {
	s           *Session
	id          string
	title       string
	command     []string
	dir         string
	worktree    string
	permissions string
	cli         *acp.Session
	log         *os.File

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
// mode. ACP modes persist in the conversation; PTY auto is session-local.
func (s *Session) setAgentPermissions(id, permissions string) error {
	a := s.acpAgent(id)
	mode, err := config.ParseACPPermissions(permissions)
	if err != nil {
		return err
	}
	if a == nil {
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
	} else {
		a.mu.Lock()
		if a.closed {
			a.mu.Unlock()
			return fmt.Errorf("ACP agent %s has exited", id)
		}
		a.permissions = mode
		a.mu.Unlock()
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
	s.journal.Append(agent.Entry{Agent: id, Method: "agent.permissions", Detail: mode, Result: "ok"})
	return nil
}

// startACPAgent spawns an ACP agent, creates its session and opens the chat.
// permissions is "ask", "semi" or "auto"; empty uses [agents.acp].
func (s *Session) startACPAgent(command []string, worktree, permissions string) (agent.Info, error) {
	command = agent.Resolve(command, true)
	if len(command) == 0 {
		return agent.Info{}, errors.New("empty ACP agent command")
	}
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
		permissions: permissions, log: logFile,
	}
	title := strings.Join(command, " ") + " [" + id + "]"
	if worktree != "" {
		title += " @" + worktree
	}
	a.title = title
	cli, err := acp.Start(acp.Options{
		Command:       command,
		Dir:           dir,
		Env:           []string{"EZH_SESSION=" + s.opts.Name, "EZH_AGENT_ID=" + id},
		Log:           logFile,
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
		return agent.Info{}, fmt.Errorf("ACP agent %s exited during startup", command[0])
	}
	s.acpMu.Lock()
	s.acpSet[id] = a
	s.acpMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	hello, err := cli.Initialize(ctx, acp.Implementation{Name: "ezh", Version: s.clientVersion()})
	if err == nil {
		_, err = cli.NewSession(ctx, dir)
	}
	if err != nil {
		s.removeACP(id)
		_ = cli.Close()
		hint := ""
		if acp.IsAuthRequired(err) {
			hint = acpAuthHint(command)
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
	if a.permissions != config.ACPAsk {
		a.lines = append(a.lines, "permissions: "+a.permissions)
	}
	a.mu.Unlock()
	s.journal.Append(agent.Entry{Agent: id, Method: "acp.session", Detail: strings.Join(command, " "), Result: "ok"})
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
	if len(command) > 0 && filepath.Base(command[0]) == "agy" {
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

// acpRunning counts ACP conversations that have not exited.
func (s *Session) acpRunning() int {
	s.acpMu.Lock()
	defer s.acpMu.Unlock()
	return len(s.acpSet)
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
	return append(list, s.acpList()...)
}

func (s *Session) isPTYAgent(id string) bool {
	if id == "" {
		return false
	}
	_, info, ok := s.agents.Get(id)
	return ok && info.Running
}

func (s *Session) enableReviewSessionAuto(id string) {
	if err := s.setAgentPermissions(id, config.ACPAuto); err != nil {
		s.run(func(c *core.Core) { c.Warn("agent: " + rpcText(err)) })
		return
	}
	s.run(func(c *core.Core) {
		c.Info("agent " + id + ": auto-accepting diffs for this session")
	})
}

func (s *Session) agentAuto(id string) bool {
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
		if !info.Running || info.Dir != s.dir || info.Worktree != "" || info.Permissions == config.ACPAuto {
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
		s.cancelQuestions(a.id)
	case core.ChatClose:
		s.run(func(c *core.Core) { c.CloseChat(a.id, "closing agent") })
		_ = s.closeACPAgent(a.id)
	}
}

func (a *acpAgent) prompt(text string) {
	if strings.TrimSpace(text) == "/clear" {
		a.clearSession()
		return
	}
	a.mu.Lock()
	if a.busy || a.closed {
		a.mu.Unlock()
		return
	}
	a.busy = true
	a.lines = append(a.lines, "you: "+text)
	if strings.HasPrefix(text, "/") {
		a.lines = append(a.lines, "")
	}
	a.mu.Unlock()
	a.s.run(func(c *core.Core) {
		c.SetChatBusy(a.id, true, "working")
	})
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
	_, err := a.cli.NewSession(ctx, a.dir)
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
	a.lines = a.lines[:0]
	a.messageKey = ""
	a.busy = false
	a.mu.Unlock()
	a.s.run(func(c *core.Core) {
		c.ClearChat(a.id)
		c.SetChatBusy(a.id, false, "")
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
	allow, answered := a.s.askApprovalFor(a.s.ctx, a.id, core.ApprovalMethodACPTool, title)
	if !answered {
		return acp.PermissionOutcome{Outcome: "cancelled"}
	}
	want := "reject"
	result := "rejected"
	if allow {
		want = "allow"
		result = "allowed"
	}
	option := pickPermission(p.Options, want, false)
	if option == "" {
		return acp.PermissionOutcome{Outcome: "cancelled"}
	}
	a.s.journal.Append(agent.Entry{Agent: a.id, Method: "acp.tool", Detail: title, Result: result})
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
		Key:      "option",
		Kind:     core.QuestionSingle,
		Required: true,
		Options:  opts,
	}}
	a.resetMessage()
	a.line("question: " + firstLine(title))
	res, err := a.s.askQuestionCore(a.s.ctx, a.id, "acp.question", title, nil, fields)
	if err != nil || res.Cancelled || res.Declined || res.Answer == "" {
		a.line("question cancelled")
		a.s.journal.Append(agent.Entry{Agent: a.id, Method: "acp.question", Detail: firstLine(title), Result: "cancelled"})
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
			f.Options = toQuestionOptions(p.Options)
			f.Defaults = defaultStrings(p.Default)
		case len(p.Options) > 0:
			f.Kind = core.QuestionSingle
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
