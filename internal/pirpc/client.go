package pirpc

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
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ErrClosed means the Pi process exited and the connection is gone.
var ErrClosed = errors.New("pirpc: agent process closed")

// Options configure a Pi RPC subprocess.
type Options struct {
	Command []string
	Dir     string
	Env     []string
	Log     io.Writer // raw stderr and protocol traffic; nil discards it
	Debug   bool      // log incoming JSONL lines (<- ...) to Log

	OnEvent       func(Event)
	OnExtensionUI func(ExtensionUIRequest)
	OnExit        func(error)
}

// CommandError is returned when Pi responds with success=false.
type CommandError struct {
	Command string
	Message string
}

func (e *CommandError) Error() string {
	if e.Command == "" {
		return fmt.Sprintf("pirpc: %s", e.Message)
	}
	return fmt.Sprintf("pirpc: %s: %s", e.Command, e.Message)
}

// Model describes one model returned by get_state, set_model, or
// get_available_models.
type Model struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	API           string `json:"api,omitempty"`
	Provider      string `json:"provider"`
	Reasoning     bool   `json:"reasoning,omitempty"`
	ContextWindow int64  `json:"contextWindow,omitempty"`
	MaxTokens     int64  `json:"maxTokens,omitempty"`
}

// DisplayName returns the human-readable model label.
func (m Model) DisplayName() string {
	if s := strings.TrimSpace(m.Name); s != "" {
		return s
	}
	return m.ID
}

// FullID returns "provider/id" when Provider is set, otherwise ID.
func (m Model) FullID() string {
	if m.Provider != "" && m.ID != "" {
		return m.Provider + "/" + m.ID
	}
	return m.ID
}

// SessionState is returned by get_state.
type SessionState struct {
	Model                 *Model `json:"model,omitempty"`
	ThinkingLevel         string `json:"thinkingLevel,omitempty"`
	IsStreaming           bool   `json:"isStreaming"`
	IsCompacting          bool   `json:"isCompacting"`
	SteeringMode          string `json:"steeringMode,omitempty"`
	FollowUpMode          string `json:"followUpMode,omitempty"`
	SessionFile           string `json:"sessionFile,omitempty"`
	SessionID             string `json:"sessionId"`
	SessionName           string `json:"sessionName,omitempty"`
	AutoCompactionEnabled bool   `json:"autoCompactionEnabled"`
	MessageCount          int    `json:"messageCount"`
	PendingMessageCount   int    `json:"pendingMessageCount"`
}

// SlashCommand is one discoverable command returned by get_commands.
type SlashCommand struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source,omitempty"` // "extension", "prompt", "skill"
}

// TokenStats is the cumulative token breakdown in get_session_stats.
type TokenStats struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cacheRead"`
	CacheWrite int64 `json:"cacheWrite"`
	Total      int64 `json:"total"`
}

// ContextUsage is the current context-window estimate in get_session_stats.
// Tokens and Percent can be nil immediately after compaction.
type ContextUsage struct {
	Tokens        *int64   `json:"tokens"`
	ContextWindow int64    `json:"contextWindow"`
	Percent       *float64 `json:"percent"`
}

// SessionStats is returned by get_session_stats.
type SessionStats struct {
	SessionFile       string        `json:"sessionFile,omitempty"`
	SessionID         string        `json:"sessionId,omitempty"`
	UserMessages      int           `json:"userMessages"`
	AssistantMessages int           `json:"assistantMessages"`
	ToolCalls         int           `json:"toolCalls"`
	ToolResults       int           `json:"toolResults"`
	TotalMessages     int           `json:"totalMessages"`
	Tokens            TokenStats    `json:"tokens"`
	Cost              float64       `json:"cost"`
	ContextUsage      *ContextUsage `json:"contextUsage,omitempty"`
}

// PromptResult is returned by prompt, steer, and follow_up.
type PromptResult struct {
	Disposition string `json:"disposition,omitempty"` // "started", "queued", "handled"
}

// ClearedQueue is returned by clear_queue.
type ClearedQueue struct {
	Steering []string `json:"steering"`
	FollowUp []string `json:"followUp"`
}

// NewSessionResult is returned by new_session.
type NewSessionResult struct {
	Cancelled bool `json:"cancelled"`
}

// UsageCost is the cost breakdown on a message or compaction usage object.
type UsageCost struct {
	Input      float64 `json:"input,omitempty"`
	Output     float64 `json:"output,omitempty"`
	CacheRead  float64 `json:"cacheRead,omitempty"`
	CacheWrite float64 `json:"cacheWrite,omitempty"`
	Total      float64 `json:"total,omitempty"`
}

// MessageUsage is the usage object on assistant messages and message_update.
type MessageUsage struct {
	Input       int64     `json:"input,omitempty"`
	Output      int64     `json:"output,omitempty"`
	CacheRead   int64     `json:"cacheRead,omitempty"`
	CacheWrite  int64     `json:"cacheWrite,omitempty"`
	Reasoning   int64     `json:"reasoning,omitempty"`
	TotalTokens int64     `json:"totalTokens,omitempty"`
	Cost        UsageCost `json:"cost,omitempty"`
}

// CompactionResult is returned by compact and compaction_end.
type CompactionResult struct {
	Summary              string        `json:"summary,omitempty"`
	FirstKeptEntryID     string        `json:"firstKeptEntryId,omitempty"`
	TokensBefore         int64         `json:"tokensBefore,omitempty"`
	EstimatedTokensAfter int64         `json:"estimatedTokensAfter,omitempty"`
	Usage                *MessageUsage `json:"usage,omitempty"`
}

// BashResult is returned by bash.
type BashResult struct {
	Output         string `json:"output"`
	ExitCode       *int   `json:"exitCode,omitempty"`
	Cancelled      bool   `json:"cancelled"`
	Truncated      bool   `json:"truncated"`
	FullOutputPath string `json:"fullOutputPath,omitempty"`
}

// ContentBlock is a text or image block inside tool results or messages.
type ContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Thinking string `json:"thinking,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

// ToolCall describes a completed tool call in an assistant message event.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// AssistantMessageEvent is the nested delta event inside message_update.
type AssistantMessageEvent struct {
	Type         string    `json:"type"`
	ContentIndex int       `json:"contentIndex,omitempty"`
	Delta        string    `json:"delta,omitempty"`
	Content      string    `json:"content,omitempty"`
	ID           string    `json:"id,omitempty"`
	ToolName     string    `json:"toolName,omitempty"`
	ToolCall     *ToolCall `json:"toolCall,omitempty"`
	Reason       string    `json:"reason,omitempty"`
	Error        *Message  `json:"error,omitempty"`
}

// Message is the message payload on message_start / message_end / turn_end.
type Message struct {
	Role         string          `json:"role"`
	Content      json.RawMessage `json:"content,omitempty"`
	StopReason   string          `json:"stopReason,omitempty"`
	ErrorMessage string          `json:"errorMessage,omitempty"`
	Usage        *MessageUsage   `json:"usage,omitempty"`
	Model        string          `json:"model,omitempty"`
	Provider     string          `json:"provider,omitempty"`
}

// ToolResult is the result payload on tool_execution_update / tool_execution_end.
type ToolResult struct {
	Content []ContentBlock `json:"content,omitempty"`
}

// Text concatenates all text blocks in the tool result.
func (r *ToolResult) Text() string {
	if r == nil || len(r.Content) == 0 {
		return ""
	}
	var b strings.Builder
	for _, c := range r.Content {
		if c.Type == "text" && c.Text != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

// Event is one session event emitted on stdout by Pi RPC mode.
type Event struct {
	Type string `json:"type"`

	// agent_end / agent_settled / compaction_end
	Aborted   bool `json:"aborted,omitempty"`
	WillRetry bool `json:"willRetry,omitempty"`

	// message_start / message_end / turn_end
	Message *Message `json:"message,omitempty"`

	// message_update
	Usage                 *MessageUsage          `json:"usage,omitempty"`
	AssistantMessageEvent *AssistantMessageEvent `json:"assistantMessageEvent,omitempty"`

	// tool_execution_*
	ToolCallID    string          `json:"toolCallId,omitempty"`
	ToolName      string          `json:"toolName,omitempty"`
	Args          json.RawMessage `json:"args,omitempty"`
	PartialResult *ToolResult     `json:"partialResult,omitempty"`
	Result        json.RawMessage `json:"result,omitempty"`
	IsError       bool            `json:"isError,omitempty"`
	DurationMs    int64           `json:"durationMs,omitempty"`

	// compaction_start / compaction_end / summarization_retry_*
	Reason       string `json:"reason,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`
	Source       string `json:"source,omitempty"`

	// auto_retry_* / summarization_retry_scheduled
	Attempt     int    `json:"attempt,omitempty"`
	MaxAttempts int    `json:"maxAttempts,omitempty"`
	DelayMs     int64  `json:"delayMs,omitempty"`
	Success     bool   `json:"success,omitempty"`
	FinalError  string `json:"finalError,omitempty"`

	// thinking_level_changed / session_info_changed
	Level string `json:"level,omitempty"`
	Name  string `json:"name,omitempty"`

	// queue_update
	Steering []string `json:"steering,omitempty"`
	FollowUp []string `json:"followUp,omitempty"`

	// bash_execution_update
	ID    string `json:"id,omitempty"`
	Delta string `json:"delta,omitempty"`

	// extension_error
	ExtensionPath string `json:"extensionPath,omitempty"`
	Event         string `json:"event,omitempty"`
	Error         string `json:"error,omitempty"`
}

// ToolResultValue decodes Event.Result as a ToolResult when the event is
// tool_execution_end.
func (e Event) ToolResultValue() *ToolResult {
	if len(e.Result) == 0 || string(e.Result) == "null" {
		return nil
	}
	var out ToolResult
	if err := json.Unmarshal(e.Result, &out); err != nil {
		return nil
	}
	return &out
}

// CompactionResultValue decodes Event.Result as a CompactionResult when the
// event is compaction_end.
func (e Event) CompactionResultValue() *CompactionResult {
	if len(e.Result) == 0 || string(e.Result) == "null" {
		return nil
	}
	var out CompactionResult
	if err := json.Unmarshal(e.Result, &out); err != nil {
		return nil
	}
	return &out
}

// ExtensionUIRequest is an extension UI record emitted by Pi.
type ExtensionUIRequest struct {
	Type            string   `json:"type"`
	ID              string   `json:"id"`
	Method          string   `json:"method"`
	Title           string   `json:"title,omitempty"`
	Message         string   `json:"message,omitempty"`
	Options         []string `json:"options,omitempty"`
	Placeholder     string   `json:"placeholder,omitempty"`
	Prefill         string   `json:"prefill,omitempty"`
	Timeout         int      `json:"timeout,omitempty"`
	NotifyType      string   `json:"notifyType,omitempty"`
	StatusKey       string   `json:"statusKey,omitempty"`
	StatusText      *string  `json:"statusText,omitempty"`
	WidgetKey       string   `json:"widgetKey,omitempty"`
	WidgetLines     []string `json:"widgetLines,omitempty"`
	WidgetPlacement string   `json:"widgetPlacement,omitempty"`
	Text            string   `json:"text,omitempty"`
}

// IsDialog reports whether this request expects an extension_ui_response.
func (r ExtensionUIRequest) IsDialog() bool {
	switch r.Method {
	case "select", "confirm", "input", "editor":
		return true
	default:
		return false
	}
}

// ExtensionUIResponse answers a blocking extension UI dialog request.
type ExtensionUIResponse struct {
	Type      string  `json:"type"`
	ID        string  `json:"id"`
	Value     *string `json:"value,omitempty"`
	Confirmed *bool   `json:"confirmed,omitempty"`
	Cancelled bool    `json:"cancelled,omitempty"`
}

// Session is one running Pi RPC subprocess.
type Session struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	opt   Options
	log   io.Writer

	wmu   sync.Mutex
	logmu sync.Mutex

	mu      sync.Mutex
	next    int64
	pending map[string]chan callResult

	closeOnce sync.Once
	done      chan struct{}
}

type callResult struct {
	raw json.RawMessage
	err error
}

type wireEnvelope struct {
	Type    string          `json:"type"`
	ID      string          `json:"id,omitempty"`
	Command string          `json:"command,omitempty"`
	Success bool            `json:"success,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
	Error   string          `json:"error,omitempty"`
}

// Start launches Pi in RPC mode and begins reading JSONL records from stdout.
func Start(opt Options) (*Session, error) {
	if len(opt.Command) == 0 {
		return nil, errors.New("pirpc: empty command")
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
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	s := &Session{
		cmd:     cmd,
		stdin:   stdin,
		opt:     opt,
		log:     log,
		pending: make(map[string]chan callResult),
		done:    make(chan struct{}),
	}
	go s.readLoop(stdout)
	go s.waitLoop()
	return s, nil
}

// PID is the process id of the agent, or 0 before it starts.
func (s *Session) PID() int {
	if s.cmd.Process == nil {
		return 0
	}
	return s.cmd.Process.Pid
}

// Done is closed once the Pi subprocess has exited.
func (s *Session) Done() <-chan struct{} {
	return s.done
}

// Close requests an orderly Pi shutdown by closing stdin, then kills the
// process if it does not exit within the grace period. Safe to call repeatedly.
func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.wmu.Lock()
		_ = s.stdin.Close()
		s.wmu.Unlock()
		select {
		case <-s.done:
			return
		case <-time.After(2 * time.Second):
		}
		if s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
		select {
		case <-s.done:
		case <-time.After(time.Second):
		}
	})
	return nil
}

// GetState returns the current Pi session state.
func (s *Session) GetState(ctx context.Context) (SessionState, error) {
	var out SessionState
	err := s.call(ctx, "get_state", nil, &out)
	return out, err
}

// GetAvailableModels returns all configured models.
func (s *Session) GetAvailableModels(ctx context.Context) ([]Model, error) {
	var out struct {
		Models []Model `json:"models"`
	}
	err := s.call(ctx, "get_available_models", nil, &out)
	return out.Models, err
}

// GetAvailableThinkingLevels returns the thinking levels supported by the
// current model.
func (s *Session) GetAvailableThinkingLevels(ctx context.Context) ([]string, error) {
	var out struct {
		Levels []string `json:"levels"`
	}
	err := s.call(ctx, "get_available_thinking_levels", nil, &out)
	return out.Levels, err
}

// GetCommands returns discoverable slash commands (extensions, prompts, skills).
func (s *Session) GetCommands(ctx context.Context) ([]SlashCommand, error) {
	var out struct {
		Commands []SlashCommand `json:"commands"`
	}
	err := s.call(ctx, "get_commands", nil, &out)
	return out.Commands, err
}

// GetSessionStats returns cumulative token usage, cost, and context estimate.
func (s *Session) GetSessionStats(ctx context.Context) (SessionStats, error) {
	var out SessionStats
	err := s.call(ctx, "get_session_stats", nil, &out)
	return out, err
}

// Prompt submits a user prompt. streamingBehavior may be "", "steer", or
// "followUp".
func (s *Session) Prompt(ctx context.Context, message, streamingBehavior string) (PromptResult, error) {
	fields := map[string]any{"message": message}
	if streamingBehavior != "" {
		fields["streamingBehavior"] = streamingBehavior
	}
	var out PromptResult
	err := s.call(ctx, "prompt", fields, &out)
	return out, err
}

// Steer queues a steering message while Pi is streaming.
func (s *Session) Steer(ctx context.Context, message string) (PromptResult, error) {
	var out PromptResult
	err := s.call(ctx, "steer", map[string]any{"message": message}, &out)
	return out, err
}

// FollowUp queues a follow-up message to run after Pi finishes the current run.
func (s *Session) FollowUp(ctx context.Context, message string) (PromptResult, error) {
	var out PromptResult
	err := s.call(ctx, "follow_up", map[string]any{"message": message}, &out)
	return out, err
}

// Abort stops the current run and waits for the session to become idle.
func (s *Session) Abort(ctx context.Context) error {
	return s.call(ctx, "abort", nil, nil)
}

// ClearQueue drops queued steering and follow-up messages and returns them.
func (s *Session) ClearQueue(ctx context.Context) (ClearedQueue, error) {
	var out ClearedQueue
	err := s.call(ctx, "clear_queue", nil, &out)
	return out, err
}

// NewSession starts a fresh Pi conversation.
func (s *Session) NewSession(ctx context.Context) (NewSessionResult, error) {
	var out NewSessionResult
	err := s.call(ctx, "new_session", nil, &out)
	return out, err
}

// Compact compacts the conversation context with optional custom instructions.
func (s *Session) Compact(ctx context.Context, customInstructions string) (CompactionResult, error) {
	var fields map[string]any
	if customInstructions != "" {
		fields = map[string]any{"customInstructions": customInstructions}
	}
	var out CompactionResult
	err := s.call(ctx, "compact", fields, &out)
	return out, err
}

// SetModel switches Pi to provider/modelID and returns the new Model.
func (s *Session) SetModel(ctx context.Context, provider, modelID string) (Model, error) {
	var out Model
	err := s.call(ctx, "set_model", map[string]any{
		"provider": provider,
		"modelId":  modelID,
	}, &out)
	return out, err
}

// SetThinkingLevel updates the active thinking/reasoning level.
func (s *Session) SetThinkingLevel(ctx context.Context, level string) error {
	return s.call(ctx, "set_thinking_level", map[string]any{"level": level}, nil)
}

// Bash executes a shell command inside Pi's session.
func (s *Session) Bash(ctx context.Context, command string, excludeFromContext bool) (BashResult, error) {
	fields := map[string]any{"command": command}
	if excludeFromContext {
		fields["excludeFromContext"] = true
	}
	var out BashResult
	err := s.call(ctx, "bash", fields, &out)
	return out, err
}

// AbortBash aborts a running bash command.
func (s *Session) AbortBash(ctx context.Context) error {
	return s.call(ctx, "abort_bash", nil, nil)
}

// ReplyExtensionUI sends an extension_ui_response for a blocking dialog request.
func (s *Session) ReplyExtensionUI(resp ExtensionUIResponse) error {
	resp.Type = "extension_ui_response"
	return s.write(resp)
}

// readLoop reads strictly LF-delimited JSONL records (splitting only on 0x0A,
// stripping an optional preceding CR) so U+2028/U+2029 inside JSON strings are
// never treated as record boundaries.
func (s *Session) readLoop(stdout io.Reader) {
	reader := bufio.NewReaderSize(stdout, 64<<10)
	for {
		line, err := reader.ReadBytes('\n')
		trimmed := bytes.TrimRight(line, "\r\n")
		if len(bytes.TrimSpace(trimmed)) > 0 {
			s.handle(trimmed)
		}
		if err != nil {
			return
		}
	}
}

func (s *Session) waitLoop() {
	err := s.cmd.Wait()
	s.failAll()
	close(s.done)
	if s.opt.OnExit != nil {
		s.opt.OnExit(err)
	}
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
		s.logf("<- %s\n", line)
	}
	var env wireEnvelope
	if err := json.Unmarshal(line, &env); err != nil {
		s.logf("pirpc: bad message: %v: %s\n", err, line)
		return
	}
	switch env.Type {
	case "response":
		s.handleResponse(env)
	case "extension_ui_request":
		if s.opt.OnExtensionUI == nil {
			// Auto-cancel blocking dialogs when no UI handler is installed so
			// Pi does not hang waiting for a response.
			var req ExtensionUIRequest
			if err := json.Unmarshal(line, &req); err == nil && req.IsDialog() {
				go func() {
					_ = s.ReplyExtensionUI(ExtensionUIResponse{ID: req.ID, Cancelled: true})
				}()
			}
			return
		}
		var req ExtensionUIRequest
		if err := json.Unmarshal(line, &req); err != nil {
			s.logf("pirpc: bad extension_ui_request: %v\n", err)
			return
		}
		go s.opt.OnExtensionUI(req)
	default:
		if s.opt.OnEvent == nil {
			return
		}
		var ev Event
		if err := json.Unmarshal(line, &ev); err != nil {
			s.logf("pirpc: bad event %q: %v\n", env.Type, err)
			return
		}
		s.opt.OnEvent(ev)
	}
}

func (s *Session) handleResponse(env wireEnvelope) {
	if env.ID == "" {
		if !env.Success && env.Error != "" {
			s.logf("pirpc: response error (%s): %s\n", env.Command, env.Error)
		}
		return
	}
	s.mu.Lock()
	ch := s.pending[env.ID]
	delete(s.pending, env.ID)
	s.mu.Unlock()
	if ch == nil {
		return
	}
	if !env.Success {
		msg := env.Error
		if msg == "" {
			msg = "command failed"
		}
		ch <- callResult{err: &CommandError{Command: env.Command, Message: msg}}
		return
	}
	ch <- callResult{raw: env.Data}
}

func (s *Session) call(ctx context.Context, command string, fields map[string]any, out any) error {
	select {
	case <-s.done:
		return ErrClosed
	default:
	}
	id := "req-" + strconv.FormatInt(atomic.AddInt64(&s.next, 1), 10)
	payload := make(map[string]any, len(fields)+2)
	for k, v := range fields {
		payload[k] = v
	}
	payload["id"] = id
	payload["type"] = command

	ch := make(chan callResult, 1)
	s.mu.Lock()
	s.pending[id] = ch
	s.mu.Unlock()
	cleanup := func() {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
	}

	if err := s.write(payload); err != nil {
		cleanup()
		return err
	}

	select {
	case res := <-ch:
		if res.err != nil {
			return res.err
		}
		if out == nil || len(res.raw) == 0 || string(res.raw) == "null" {
			return nil
		}
		if err := json.Unmarshal(res.raw, out); err != nil {
			return fmt.Errorf("pirpc: %s: %w", command, err)
		}
		return nil
	case <-ctx.Done():
		cleanup()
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

func (s *Session) failAll() {
	s.mu.Lock()
	pending := s.pending
	s.pending = make(map[string]chan callResult)
	s.mu.Unlock()
	for _, ch := range pending {
		ch <- callResult{err: ErrClosed}
	}
}
