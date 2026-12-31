// Package acp is a small Agent Client Protocol client. It speaks JSON-RPC 2.0
// over an agent's stdin/stdout, creates one session and streams its updates to
// the editor's chat window (docs/ARCHITECTURE.md, section 4.1).
package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// ProtocolVersion is the ACP version ezh implements.
const ProtocolVersion = 1

// ErrClosed means the agent process exited and the connection is gone.
var ErrClosed = errors.New("acp: agent process closed")

// Options configure an agent process.
type Options struct {
	Command []string
	Dir     string
	Env     []string
	Log     io.Writer // raw stderr and protocol traffic; nil discards it
	Debug   bool      // log incoming JSON-RPC messages (<- ...) to Log
	Version string

	OnUpdate      func(SessionUpdate)
	OnPermission  func(PermissionRequest) PermissionOutcome
	OnElicitation func(ElicitationRequest) ElicitationResult
	OnExit        func(error)
}

// Implementation identifies the client or the agent. Version is always
// serialized: some agents reject initialize when clientInfo.version is missing
// or empty, so Initialize fills a default before sending.
type Implementation struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// AuthMethod is one authentication method advertised by the agent.
type AuthMethod struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// InitializeResult is the agent's answer to initialize.
type InitializeResult struct {
	ProtocolVersion   int             `json:"protocolVersion"`
	AgentInfo         Implementation  `json:"agentInfo"`
	AuthMethods       []AuthMethod    `json:"authMethods"`
	AgentCapabilities json.RawMessage `json:"agentCapabilities"`
}

// ContentBlock is a text or embedded-content block.
type ContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	URI      string `json:"uri,omitempty"`
}

// PlanEntry is one step of an agent plan.
type PlanEntry struct {
	Content  string `json:"content"`
	Priority string `json:"priority,omitempty"`
	Status   string `json:"status,omitempty"`
}

// AvailableCommand is one slash command advertised by the agent through an
// available_commands_update notification.
type AvailableCommand struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// Cost is the monetary cost reported by a usage_update notification.
type Cost struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency,omitempty"`
}

// TurnUsage is the token breakdown reported in session/prompt responses (and
// optionally in session/update notifications).
type TurnUsage struct {
	TotalTokens       int64 `json:"totalTokens,omitempty"`
	InputTokens       int64 `json:"inputTokens,omitempty"`
	OutputTokens      int64 `json:"outputTokens,omitempty"`
	ThoughtTokens     int64 `json:"thoughtTokens,omitempty"`
	CachedReadTokens  int64 `json:"cachedReadTokens,omitempty"`
	CachedWriteTokens int64 `json:"cachedWriteTokens,omitempty"`
}

// PromptResult is the agent's answer to session/prompt.
type PromptResult struct {
	StopReason string     `json:"stopReason"`
	Usage      *TurnUsage `json:"usage,omitempty"`
}

// ConfigOptionValue is one selectable value for a session configuration option.
type ConfigOptionValue struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Group       string `json:"group,omitempty"`
}

// ConfigSelectOptions unmarshals either a flat list of ConfigOptionValue or a
// list of grouped option buckets ({group, name, options: [...]}) as defined by
// the ACP session config options specification.
type ConfigSelectOptions []ConfigOptionValue

func (o *ConfigSelectOptions) UnmarshalJSON(data []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	out := make([]ConfigOptionValue, 0, len(raw))
	for _, item := range raw {
		var entry struct {
			Value       string              `json:"value"`
			Name        string              `json:"name"`
			Description string              `json:"description,omitempty"`
			Group       string              `json:"group,omitempty"`
			Options     []ConfigOptionValue `json:"options,omitempty"`
		}
		if err := json.Unmarshal(item, &entry); err != nil {
			continue
		}
		if len(entry.Options) > 0 {
			groupName := entry.Name
			if groupName == "" {
				groupName = entry.Group
			}
			for _, sub := range entry.Options {
				if sub.Group == "" {
					sub.Group = groupName
				}
				out = append(out, sub)
			}
			continue
		}
		if entry.Value != "" || entry.Name != "" {
			out = append(out, ConfigOptionValue{
				Value:       entry.Value,
				Name:        entry.Name,
				Description: entry.Description,
				Group:       entry.Group,
			})
		}
	}
	*o = out
	return nil
}

// ConfigOption is one dynamic session selector advertised by an ACP agent
// (for example category "model", "thought_level", or "mode").
type ConfigOption struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Description  string              `json:"description,omitempty"`
	Category     string              `json:"category,omitempty"`
	Type         string              `json:"type"`
	CurrentValue string              `json:"currentValue"`
	Options      ConfigSelectOptions `json:"options,omitempty"`
}

// ModelInfo describes one model in the legacy session/new models list.
type ModelInfo struct {
	ModelID     string `json:"modelId"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// SessionModels is the optional models block returned by session/new.
type SessionModels struct {
	CurrentModelID  string      `json:"currentModelId"`
	AvailableModels []ModelInfo `json:"availableModels"`
}

// SessionInfo is the full answer to session/new.
type SessionInfo struct {
	SessionID     string         `json:"sessionId"`
	ConfigOptions []ConfigOption `json:"configOptions,omitempty"`
	Models        *SessionModels `json:"models,omitempty"`
}

// SessionUpdate is the update object of a session/update notification. Fields
// not relevant to its SessionUpdate variant stay empty.
type SessionUpdate struct {
	SessionUpdate     string             `json:"sessionUpdate"`
	MessageID         string             `json:"messageId,omitempty"`
	Content           *ContentBlock      `json:"content,omitempty"`
	ToolCallID        string             `json:"toolCallId,omitempty"`
	Title             string             `json:"title,omitempty"`
	Name              string             `json:"name,omitempty"`
	Kind              string             `json:"kind,omitempty"`
	Status            string             `json:"status,omitempty"`
	Entries           []PlanEntry        `json:"entries,omitempty"`
	CurrentModeID     string             `json:"currentModeId,omitempty"`
	Locations         []ToolLocation     `json:"locations,omitempty"`
	AvailableCommands []AvailableCommand `json:"availableCommands,omitempty"`
	ConfigOptions     []ConfigOption     `json:"configOptions,omitempty"`
	Used              int64              `json:"used,omitempty"`
	Size              int64              `json:"size,omitempty"`
	Cost              *Cost              `json:"cost,omitempty"`
	Usage             *TurnUsage         `json:"usage,omitempty"`
}

// ToolLocation is a file a tool call touched.
type ToolLocation struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
}

// PermissionOption is one answer the user can pick.
type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

// PermissionRequest asks the human to allow one tool call.
type PermissionRequest struct {
	SessionID string `json:"sessionId"`
	ToolCall  struct {
		ToolCallID string         `json:"toolCallId"`
		Title      string         `json:"title,omitempty"`
		Kind       string         `json:"kind,omitempty"`
		Status     string         `json:"status,omitempty"`
		Locations  []ToolLocation `json:"locations,omitempty"`
	} `json:"toolCall"`
	Options []PermissionOption `json:"options"`
}

// PermissionOutcome is the user's decision. Outcome is "selected" or
// "cancelled".
type PermissionOutcome struct {
	Outcome  string `json:"outcome"`
	OptionID string `json:"optionId,omitempty"`
}

// Error is a JSON-RPC error returned by the agent.
type Error struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *Error) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("acp: agent error %d", e.Code)
	}
	return fmt.Sprintf("acp: agent error %d: %s", e.Code, e.Message)
}

// IsAuthRequired reports whether err asks the client to authenticate.
func IsAuthRequired(err error) bool {
	var ae *Error
	return errors.As(err, &ae) && ae.Code == -32000
}

// Session is one running ACP agent and its single conversation.
type Session struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	opt   Options
	log   io.Writer

	wmu   sync.Mutex
	logmu sync.Mutex

	mu        sync.Mutex
	next      int64
	pending   map[string]chan callResult
	sessionID string

	done chan struct{}
}

type callResult struct {
	raw json.RawMessage
	err error
}

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Start launches the agent. Initialize and NewSession must be called before
// Prompt; Close stops the process.
func Start(opt Options) (*Session, error) {
	if len(opt.Command) == 0 {
		return nil, errors.New("acp: empty command")
	}
	cmd := exec.Command(opt.Command[0], opt.Command[1:]...)
	cmd.Dir = opt.Dir
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	cmd.Env = append(cmd.Env, opt.Env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	log := opt.Log
	if log == nil {
		log = io.Discard
	}
	// The child process's stderr is copied into log by the exec package
	// from its own goroutine, while logf writes protocol traffic from
	// request and readLoop goroutines. Serialize both through one
	// locked writer so the destination (e.g. a bytes.Buffer) is never
	// written concurrently.
	locked := &lockedWriter{w: log}
	cmd.Stderr = locked
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	s := &Session{
		cmd:     cmd,
		stdin:   stdin,
		opt:     opt,
		log:     locked,
		pending: make(map[string]chan callResult),
		done:    make(chan struct{}),
	}
	go s.readLoop(stdout)
	go s.waitLoop()
	return s, nil
}

// SessionID is the agent session created by NewSession.
func (s *Session) SessionID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessionID
}

// PID is the process id of the agent, or 0 before it starts.
func (s *Session) PID() int {
	if s.cmd.Process == nil {
		return 0
	}
	return s.cmd.Process.Pid
}

// Initialize negotiates the protocol version and capabilities. An empty
// client version falls back to Options.Version and finally "dev", because
// agents such as some strict ACP implementations reject a clientInfo without
// a non-empty version.
func (s *Session) Initialize(ctx context.Context, client Implementation) (InitializeResult, error) {
	if client.Version == "" {
		client.Version = s.opt.Version
	}
	if client.Version == "" {
		client.Version = "dev"
	}
	caps := map[string]any{}
	if s.opt.OnElicitation != nil {
		caps["elicitation"] = map[string]any{
			"form": map[string]any{},
		}
	}
	var out InitializeResult
	err := s.request(ctx, "initialize", map[string]any{
		"protocolVersion":    ProtocolVersion,
		"clientCapabilities": caps,
		"clientInfo":         client,
	}, &out)
	return out, err
}

// MCPEnvVar is one environment variable for an ACP MCP server.
type MCPEnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// MCPServer describes a stdio MCP server passed to an ACP agent in session/new.
type MCPServer struct {
	Name    string      `json:"name"`
	Command string      `json:"command"`
	Args    []string    `json:"args"`
	Env     []MCPEnvVar `json:"env"`
}

// NewSession creates a conversation rooted at cwd without MCP servers.
func (s *Session) NewSession(ctx context.Context, cwd string) (string, error) {
	info, err := s.NewSessionDetailed(ctx, cwd)
	return info.SessionID, err
}

// NewSessionDetailed creates a conversation rooted at cwd with the given MCP
// servers and returns the full session metadata, including configOptions and models.
func (s *Session) NewSessionDetailed(ctx context.Context, cwd string, mcpServers ...MCPServer) (SessionInfo, error) {
	servers := make([]MCPServer, len(mcpServers))
	for i, server := range mcpServers {
		servers[i] = server
		if servers[i].Args == nil {
			servers[i].Args = []string{}
		}
		if servers[i].Env == nil {
			servers[i].Env = []MCPEnvVar{}
		}
	}
	var out SessionInfo
	if err := s.request(ctx, "session/new", map[string]any{
		"cwd":        cwd,
		"mcpServers": servers,
	}, &out); err != nil {
		return SessionInfo{}, err
	}
	if out.SessionID == "" {
		return SessionInfo{}, errors.New("acp: session/new returned no session id")
	}
	s.mu.Lock()
	s.sessionID = out.SessionID
	s.mu.Unlock()
	return out, nil
}

// SetConfigOption updates one dynamic session config option (such as "model"
// or "thought_level") and returns the refreshed configOptions returned by the
// agent.
func (s *Session) SetConfigOption(ctx context.Context, configID, value string) ([]ConfigOption, error) {
	id := s.SessionID()
	if id == "" {
		return nil, errors.New("acp: no session")
	}
	var out struct {
		ConfigOptions []ConfigOption `json:"configOptions"`
	}
	if err := s.request(ctx, "session/set_config_option", map[string]any{
		"sessionId": id,
		"configId":  configID,
		"value":     value,
	}, &out); err != nil {
		return nil, err
	}
	return out.ConfigOptions, nil
}

// SetModel updates the active model via the legacy session/set_model method
// for agents that expose models without configOptions.
func (s *Session) SetModel(ctx context.Context, modelID string) error {
	id := s.SessionID()
	if id == "" {
		return errors.New("acp: no session")
	}
	return s.request(ctx, "session/set_model", map[string]any{
		"sessionId": id,
		"modelId":   modelID,
	}, nil)
}

// Prompt sends one user message and waits for the turn to finish. The turn's
// progress arrives through OnUpdate; the permission callback may block.
func (s *Session) Prompt(ctx context.Context, text string) (string, error) {
	res, err := s.PromptDetailed(ctx, text)
	return res.StopReason, err
}

// PromptDetailed sends one user message and returns both the stop reason and
// any token usage breakdown included in the agent's session/prompt result.
func (s *Session) PromptDetailed(ctx context.Context, text string) (PromptResult, error) {
	id := s.SessionID()
	if id == "" {
		return PromptResult{}, errors.New("acp: no session")
	}
	var out PromptResult
	err := s.request(ctx, "session/prompt", map[string]any{
		"sessionId": id,
		"prompt":    []ContentBlock{{Type: "text", Text: text}},
	}, &out)
	return out, err
}

// Cancel asks the agent to stop the current turn. It is a notification.
func (s *Session) Cancel() {
	id := s.SessionID()
	if id == "" {
		return
	}
	_ = s.notify("session/cancel", map[string]any{"sessionId": id})
}

// Close stops the agent process. It is safe to call more than once.
func (s *Session) Close() error {
	_ = s.stdin.Close()
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
	}
	return nil
}

func (s *Session) readLoop(stdout io.Reader) {
	reader := bufio.NewReaderSize(stdout, 64<<10)
	for {
		line, err := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			s.handle(line)
		}
		if err != nil {
			return
		}
	}
}

func (s *Session) waitLoop() {
	err := s.cmd.Wait()
	s.failAll(err)
	// Run OnExit before signalling done: handlers close log files and
	// append to the journal, and Close waits on done. Signalling first
	// let that work race with session shutdown and TempDir cleanup.
	if s.opt.OnExit != nil {
		s.opt.OnExit(err)
	}
	close(s.done)
}

// lockedWriter serializes writes from the child stderr copy goroutine
// and from Session.logf.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func (s *Session) logf(format string, args ...any) {
	if s.log == nil {
		return
	}
	s.logmu.Lock()
	defer s.logmu.Unlock()
	fmt.Fprintf(s.log, format, args...)
}

func (s *Session) handle(line []byte) {
	if s.opt.Debug {
		s.logf("<- %s\n", bytes.TrimRight(line, "\r\n"))
	}
	var m message
	if err := json.Unmarshal(line, &m); err != nil {
		s.logf("acp: bad message: %v: %s\n", err, bytes.TrimRight(line, "\r\n"))
		return
	}
	switch {
	case m.Method != "" && len(m.ID) > 0:
		go s.handleRequest(m)
	case m.Method != "":
		s.handleNotification(m)
	default:
		s.handleResponse(m)
	}
}

func (s *Session) handleNotification(m message) {
	if m.Method != "session/update" || s.opt.OnUpdate == nil {
		return
	}
	var p struct {
		SessionID string        `json:"sessionId"`
		Update    SessionUpdate `json:"update"`
	}
	if err := json.Unmarshal(m.Params, &p); err != nil {
		return
	}
	s.opt.OnUpdate(p.Update)
}

func (s *Session) handleResponse(m message) {
	key := string(m.ID)
	s.mu.Lock()
	ch := s.pending[key]
	delete(s.pending, key)
	s.mu.Unlock()
	if ch == nil {
		return
	}
	if m.Error != nil {
		ch <- callResult{err: m.Error}
		return
	}
	ch <- callResult{raw: m.Result}
}

func (s *Session) handleRequest(m message) {
	switch m.Method {
	case "session/request_permission":
		var p PermissionRequest
		if err := json.Unmarshal(m.Params, &p); err != nil {
			s.replyError(m.ID, -32602, "invalid params")
			return
		}
		out := PermissionOutcome{Outcome: "cancelled"}
		if s.opt.OnPermission != nil {
			out = s.opt.OnPermission(p)
		}
		s.reply(m.ID, map[string]any{"outcome": out})
		return
	case "elicitation/create":
		var p ElicitationRequest
		if err := json.Unmarshal(m.Params, &p); err != nil {
			s.replyError(m.ID, -32602, "invalid params")
			return
		}
		if p.Mode != "" && p.Mode != "form" {
			s.replyError(m.ID, -32602, "unsupported elicitation mode: "+p.Mode)
			return
		}
		out := ElicitationResult{Action: "cancel"}
		if s.opt.OnElicitation != nil {
			out = s.opt.OnElicitation(p)
		}
		if out.Action == "" {
			out.Action = "cancel"
		}
		if out.Action != "accept" {
			out.Content = nil
		}
		s.reply(m.ID, out)
		return
	}
	// fs/* and terminal/* are not advertised, but a well-behaved agent may
	// still probe them; answer with the standard "method not found".
	s.replyError(m.ID, -32601, "method not supported by ezh")
}

func (s *Session) reply(id json.RawMessage, result any) {
	if err := s.write(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	}); err != nil {
		s.logf("acp: reply: %v\n", err)
	}
}

func (s *Session) replyError(id json.RawMessage, code int, text string) {
	_ = s.write(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   Error{Code: code, Message: text},
	})
}

func (s *Session) notify(method string, params any) error {
	return s.write(map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	})
}

func (s *Session) request(ctx context.Context, method string, params, out any) error {
	select {
	case <-s.done:
		return ErrClosed
	default:
	}
	id := atomic.AddInt64(&s.next, 1)
	key := strconv.FormatInt(id, 10)
	ch := make(chan callResult, 1)
	s.mu.Lock()
	s.pending[key] = ch
	s.mu.Unlock()
	cleanup := func() {
		s.mu.Lock()
		delete(s.pending, key)
		s.mu.Unlock()
	}
	if err := s.write(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}); err != nil {
		cleanup()
		return err
	}
	select {
	case res := <-ch:
		if res.err != nil {
			return res.err
		}
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(res.raw, out); err != nil {
			return fmt.Errorf("acp: %s: %w", method, err)
		}
		return nil
	case <-ctx.Done():
		cleanup()
		_ = s.notify("$/cancel_request", map[string]any{"requestId": id})
		return ctx.Err()
	case <-s.done:
		cleanup()
		return ErrClosed
	}
}

func (s *Session) write(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.logf("-> %s\n", data)
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, err = s.stdin.Write(append(data, '\n'))
	return err
}

func (s *Session) failAll(cause error) {
	s.mu.Lock()
	pending := s.pending
	s.pending = make(map[string]chan callResult)
	s.mu.Unlock()
	for _, ch := range pending {
		ch <- callResult{err: ErrClosed}
	}
}
