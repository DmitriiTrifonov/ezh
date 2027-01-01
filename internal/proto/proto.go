// Package proto defines the versioned client-server wire protocol: the
// handshake, input events, cell-diff frames and the Core API types.
//
// The transport is JSON-RPC 2.0 (package rpc). A TUI client attaches, sends
// input and resizes, and paints the ui.frame notifications the server sends;
// agents use the buffer.*, ui.* and events methods directly.
//
// See docs/ARCHITECTURE.md, sections 3, 4.2 and 13.
package proto

// Version is the protocol version. Clients and servers with different major
// versions refuse to talk to each other.
const Version = 1

// CodeStale is the error code of buffer.edit when the caller's version is
// older than the buffer; Data carries a fresh BufferReadResult.
const CodeStale = -32010

// CodeDenied is returned when an agent policy forbids a Core API method.
const CodeDenied = -32013

// CodeApproval is returned when a policy requires a human decision and none
// arrived (the client went away).
const CodeApproval = -32014

// Methods of the protocol. Input and frame traffic are notifications; the
// Core API methods take requests.
const (
	MethodInitialize    = "initialize" // handshake, see InitializeParams
	MethodSessionInfo   = "session.info"
	MethodSessionKill   = "session.kill"
	MethodSessionDetach = "session.detach" // server -> client notification
	MethodSessionQuit   = "session.quit"   // server -> client notification
	MethodSessionKeys   = "session.keys"   // change the keymap of the session

	MethodBufferList = "buffer.list"
	MethodBufferRead = "buffer.read"
	MethodBufferEdit = "buffer.edit"
	MethodBufferSave = "buffer.save"

	MethodUIReveal    = "ui.reveal"
	MethodUIMerge     = "ui.merge" // open the 3-way view for a conflicted file
	MethodUINotify    = "ui.notify"
	MethodUIAsk       = "ui.ask"
	MethodUIAttach    = "ui.attach" // a TUI client starts receiving frames
	MethodUIResize    = "ui.resize"
	MethodUIFrame     = "ui.frame"     // server -> client notification
	MethodUIClipboard = "ui.clipboard" // server -> client notification
	MethodUIOpenURL   = "ui.open_url"  // server -> client notification

	MethodInputKey       = "input.key"
	MethodInputMouse     = "input.mouse"
	MethodInputPaste     = "input.paste"
	MethodInputPasteText = "input.paste_text"

	MethodBufferChanged      = "buffer.changed"    // server -> client event
	MethodBufferSaved        = "buffer.saved"      // server -> client event
	MethodSelectionChanged   = "selection.changed" // server -> client event
	MethodEditorSelection    = "editor.selection"
	MethodDiagnosticsChanged = "diagnostics.changed" // server -> client event

	MethodLSPDiagnostics     = "lsp.diagnostics"
	MethodLSPHover           = "lsp.hover"
	MethodLSPDefinition      = "lsp.definition"
	MethodLSPReferences      = "lsp.references"
	MethodLSPRename          = "lsp.rename"
	MethodLSPCodeActions     = "lsp.codeActions"
	MethodLSPApplyCodeAction = "lsp.applyCodeAction"

	MethodGitStatus = "git.status"
	MethodGitDiff   = "git.diff"
	MethodGitStage  = "git.stage"
	MethodGitCommit = "git.commit"

	MethodDebugStatus      = "debug.status"
	MethodDebugBreakpoints = "debug.breakpoints"
	MethodDebugStart       = "debug.start"
	MethodDebugStop        = "debug.stop"
	MethodDebugContinue    = "debug.continue"
	MethodDebugStep        = "debug.step"
	MethodDebugStack       = "debug.stack"
	MethodDebugVariables   = "debug.variables"
	MethodDebugEvaluate    = "debug.evaluate"
	MethodDebugChanged     = "debug.changed" // server -> client event

	MethodEventsSubscribe = "events.subscribe"

	MethodAgentRun         = "agent.run"
	MethodAgentACP         = "agent.acp"
	MethodAgentRPC         = "agent.rpc"
	MethodAgentList        = "agent.list"
	MethodAgentShow        = "agent.show"
	MethodAgentClose       = "agent.close"
	MethodAgentLog         = "agent.log"
	MethodAgentPermissions = "agent.permissions"
	MethodAgentSend        = "agent.send"
	MethodAgentWait        = "agent.wait"
	MethodAgentStatus      = "agent.status"
	MethodAgentTranscript  = "agent.transcript"

	MethodTaskList     = "task.list"
	MethodTaskRun      = "task.run"
	MethodTaskOutput   = "task.output"
	MethodTaskStop     = "task.stop"
	MethodTaskFinished = "task.finished" // server -> client event
)

// InitializeParams is the first request a client sends. Protocol must equal
// Version; Keys is honoured when the client creates a session.
type InitializeParams struct {
	Protocol int    `json:"protocol"`
	Client   string `json:"client,omitempty"`  // "tui", "agent", ...
	Version  string `json:"version,omitempty"` // ezh build
	Keys     string `json:"keys,omitempty"`    // "vim" or "select"
	// Agent is the identity used for policies, changesets and the action log
	// by an MCP or ACP agent connection. Empty for a TUI client.
	Agent string `json:"agent,omitempty"`
}

// InitializeResult tells the client which session it reached.
type InitializeResult struct {
	Protocol int         `json:"protocol"`
	Session  SessionInfo `json:"session"`
}

// SessionInfo describes a running session for ezh ls and the handshake.
type SessionInfo struct {
	Name    string `json:"name"`
	PID     int    `json:"pid"`
	Dir     string `json:"dir"`
	Path    string `json:"path,omitempty"` // the open file, "" for a scratch buffer
	Keys    string `json:"keys"`
	Clients int    `json:"clients"` // attached TUI clients
	Agents  int    `json:"agents"`  // running server-owned agents (PTY and ACP)
}

// SessionQuit tells an attached client whether the server will restart.
type SessionQuit struct {
	Restart bool `json:"restart,omitempty"`
}

// AttachParams tells the server the client's screen size and preferences.
type AttachParams struct {
	Width  int  `json:"width"`
	Height int  `json:"height"`
	Mouse  bool `json:"mouse,omitempty"`
	// WatchAgent detaches this client when that agent exits; `ezh agent run`
	// uses it to return to the shell.
	WatchAgent string `json:"watch_agent,omitempty"`
}

// InputKey is one key in the keymaps' notation ("x", "<Esc>", "<C-r>").
type InputKey struct {
	Key string `json:"key"`
}

// InputMouse is a mouse event in screen cells.
type InputMouse struct {
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Action string `json:"action"` // press, drag, release, wheel_up, wheel_down
	Ctrl   bool   `json:"ctrl,omitempty"`
	Shift  bool   `json:"shift,omitempty"`
}

// InputPaste brackets a terminal paste.
type InputPaste struct {
	Start bool `json:"start"`
}

// InputPasteText inserts clipboard text as one paste operation.
type InputPasteText struct {
	Text string `json:"text"`
}

// Resize is a terminal resize from an attached client.
type Resize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Style is a cell style on the wire. Fg and Bg are ui.Color values: 0 is the
// terminal default, 1..256 a palette index, and ColorRGB|r<<16|g<<8|b true
// color.
type Style struct {
	Fg   uint32 `json:"fg,omitempty"`
	Bg   uint32 `json:"bg,omitempty"`
	Attr uint8  `json:"attr,omitempty"`
}

// Cell is one changed cell. Wide characters send the glyph and then a
// continuation cell with Ch 0, exactly like ui.Grid.
type Cell struct {
	X     int   `json:"x"`
	Y     int   `json:"y"`
	Ch    rune  `json:"ch"`
	Style Style `json:"style"`
}

// CursorShape mirrors ui.CursorShape on the wire.
const (
	CursorHidden uint8 = iota
	CursorBlock
	CursorBar
)

// Cursor is where the terminal cursor goes after a frame.
type Cursor struct {
	X     int   `json:"x"`
	Y     int   `json:"y"`
	Shape uint8 `json:"shape"`
}

// Frame is one rendered frame: either full (after attach or resize) or a
// diff against the previous frame for this client. Cells are row-major from
// the server's point of view; X and Y say where each changed cell goes.
type Frame struct {
	Seq    uint64 `json:"seq"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Full   bool   `json:"full,omitempty"`
	Cells  []Cell `json:"cells,omitempty"`
	Cursor Cursor `json:"cursor"`
	Title  string `json:"title,omitempty"`
	// Mouse tells the client whether to capture the mouse. It mirrors
	// `:set mouse=on|off`, so a client can give the pointing device back to
	// the surrounding terminal for native text selection.
	Mouse bool `json:"mouse,omitempty"`
}

// Clipboard asks a TUI client to place text onto the user's system clipboard.
type Clipboard struct {
	Text string `json:"text"`
}

// OpenURL asks a TUI client to open an external URL in the user's browser.
type OpenURL struct {
	URL string `json:"url"`
}

// BufferInfo describes the session buffer for buffer.list and events.
type BufferInfo struct {
	Path    string `json:"path"` // "" for a scratch buffer
	Name    string `json:"name"`
	Dirty   bool   `json:"dirty"`
	Version uint64 `json:"version"`
}

// BufferListResult is the result of buffer.list.
type BufferListResult struct {
	Buffers []BufferInfo `json:"buffers"`
}

// BufferReadParams selects the buffer; an empty path means the open one.
type BufferReadParams struct {
	Path string `json:"path,omitempty"`
}

// BufferReadResult is the text and version a caller edits against.
type BufferReadResult struct {
	Buffer BufferInfo `json:"buffer"`
	Text   string     `json:"text"`
}

// BufferEditParams is one versioned edit: replace bytes [Start, End) with
// Text. The edit is rejected with the fresh version when Version is stale.
type BufferEditParams struct {
	Path    string `json:"path,omitempty"`
	Version uint64 `json:"version"`
	Start   int    `json:"start"`
	End     int    `json:"end"`
	Text    string `json:"text"`
	Author  string `json:"author,omitempty"` // "agent:claude-1", "user", ...
}

// BufferEditResult is the version after the edit.
type BufferEditResult struct {
	Version uint64 `json:"version"`
}

// BufferSaveParams selects the buffer; an empty path means the open one.
type BufferSaveParams struct {
	Path string `json:"path,omitempty"`
}

// BufferSaveResult reports what was written.
type BufferSaveResult struct {
	Version uint64 `json:"version"`
	Bytes   int64  `json:"bytes"`
}

// RevealParams moves the cursor and scrolls it into view. Line and Col are
// 1-based, as in the status bar.
type RevealParams struct {
	Path string `json:"path,omitempty"`
	Line int    `json:"line"`
	Col  int    `json:"col"`
}

// UIMergeParams opens the 3-way merge view for a file with conflict markers.
// An empty path means the active buffer, like :git merge.
type UIMergeParams struct {
	Path string `json:"path,omitempty"`
}

// UINotifyParams asks the editor to show a notification.
type UINotifyParams struct {
	Title string `json:"title,omitempty"`
	Body  string `json:"body"`
}

// UIAskParams asks the human a question with a list of answers. The agent
// call blocks until the answer arrives, queued across detach/attach.
type UIAskParams struct {
	Question string   `json:"question"`
	Options  []string `json:"options,omitempty"`
}

// UIAskResult is the chosen option; Index is -1 when cancelled.
type UIAskResult struct {
	Answer    string `json:"answer,omitempty"`
	Index     int    `json:"index"`
	Cancelled bool   `json:"cancelled"`
}

// BufferChanged is the buffer.changed event.
type BufferChanged struct {
	Buffer BufferInfo `json:"buffer"`
	Author string     `json:"author,omitempty"`
}

// BufferSaved is the buffer.saved event.
type BufferSaved struct {
	Buffer BufferInfo `json:"buffer"`
	Bytes  int64      `json:"bytes"`
}

// KeysParams changes the keymap for the session.
type KeysParams struct {
	Keys string `json:"keys"` // "vim" or "select"
}

// SubscribeParams selects the events a connection wants. An empty list
// leaves the subscription unchanged; known event names are buffer.changed,
// buffer.saved and diagnostics.changed.
type SubscribeParams struct {
	Events []string `json:"events"`
}

// AgentRunParams starts a command in a server-owned PTY and shows its panel.
// Worktree, when set, creates an isolated git worktree on a new branch of that
// name and runs the agent with it as the working directory. Permissions and
// MCPProfile are ACP only: Permissions is "ask", "semi" or "auto" (empty uses
// the configured default); MCPProfile narrows the shared MCP server set to one
// [mcp] profile, overriding the session-level selection (empty uses the
// configured default_profile chain).
type AgentRunParams struct {
	Command     []string `json:"command"`
	Worktree    string   `json:"worktree,omitempty"`
	Permissions string   `json:"permissions,omitempty"`
	MCPProfile  string   `json:"mcp_profile,omitempty"`
}

// AgentInfo describes a server-owned agent process.
type AgentInfo struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind,omitempty"`
	Command     []string `json:"command"`
	Dir         string   `json:"dir,omitempty"`
	Worktree    string   `json:"worktree,omitempty"`
	Permissions string   `json:"permissions,omitempty"` // ACP: ask, semi or auto
	PID         int      `json:"pid"`
	Running     bool     `json:"running"`
	ExitCode    int      `json:"exit_code"`
	Error       string   `json:"error,omitempty"`
	Log         string   `json:"log"`
}

// AgentRunResult is the started process.
type AgentRunResult struct {
	Agent AgentInfo `json:"agent"`
}

// AgentListResult lists both running and finished agents.
type AgentListResult struct {
	Agents []AgentInfo `json:"agents"`
}

// AgentParams selects an agent by ID.
type AgentParams struct {
	ID string `json:"id"`
}

// AgentPermissionsParams changes the permission mode of a running ACP agent.
type AgentPermissionsParams struct {
	ID          string `json:"id"`
	Permissions string `json:"permissions"`
}

// AgentLogResult is the structured action log of one agent.
type AgentLogResult struct {
	Agent string `json:"agent"`
	Text  string `json:"text"`
}

// AgentSendParams submits a prompt or slash command to a running ACP or RPC agent.
type AgentSendParams struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// AgentSendResult acknowledges that a prompt was dispatched to the agent.
type AgentSendResult struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Turns  int    `json:"turns"`
	Status string `json:"status"`
}

// AgentWaitParams waits until an ACP or RPC agent becomes idle or exits.
type AgentWaitParams struct {
	ID        string `json:"id"`
	TimeoutMS int64  `json:"timeout_ms,omitempty"`
}

// AgentTranscriptParams asks for the recorded chat lines of an ACP or RPC agent.
type AgentTranscriptParams struct {
	ID   string `json:"id"`
	Tail int    `json:"tail,omitempty"`
}

// AgentTranscriptResult contains the recorded chat transcript lines.
type AgentTranscriptResult struct {
	ID    string   `json:"id"`
	Kind  string   `json:"kind"`
	Lines []string `json:"lines"`
}

// AgentStatusResult is a structured non-blocking snapshot of an agent's state.
type AgentStatusResult struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"`
	Command       []string `json:"command"`
	Dir           string   `json:"dir,omitempty"`
	Worktree      string   `json:"worktree,omitempty"`
	Permissions   string   `json:"permissions,omitempty"`
	PID           int      `json:"pid"`
	Running       bool     `json:"running"`
	ExitCode      int      `json:"exit_code"`
	Busy          bool     `json:"busy"`
	State         string   `json:"state"`
	Model         string   `json:"model,omitempty"`
	Effort        string   `json:"effort,omitempty"`
	Turns         int      `json:"turns"`
	Compactions   int      `json:"compactions"`
	ContextUsed   int64    `json:"context_used,omitempty"`
	ContextSize   int64    `json:"context_size,omitempty"`
	InputTokens   int64    `json:"input_tokens"`
	OutputTokens  int64    `json:"output_tokens"`
	ThoughtTokens int64    `json:"thought_tokens,omitempty"`
	CachedRead    int64    `json:"cached_read"`
	CachedWrite   int64    `json:"cached_write,omitempty"`
	TotalTokens   int64    `json:"total_tokens"`
	CostAmount    float64  `json:"cost_amount,omitempty"`
	CostCurrency  string   `json:"cost_currency,omitempty"`
	LastStop      string   `json:"last_stop,omitempty"`
	LastError     string   `json:"last_error,omitempty"`
	LastTurnMS    int64    `json:"last_turn_ms,omitempty"`
	Log           string   `json:"log,omitempty"`
}

// TaskInfo describes a configured task or one of its runs.
type TaskInfo struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Command  []string `json:"command"`
	Running  bool     `json:"running"`
	ExitCode int      `json:"exit_code"`
	Error    string   `json:"error,omitempty"`
	Log      string   `json:"log,omitempty"`
	Dir      string   `json:"dir,omitempty"`
}

// TaskListResult lists configured task names and recent runs.
type TaskListResult struct {
	Tasks []string   `json:"tasks"`
	Runs  []TaskInfo `json:"runs"`
}

// TaskRunParams starts a configured task.
type TaskRunParams struct {
	Name string `json:"name"`
}

// TaskOutputParams selects a run by ID; an empty ID means the latest run.
type TaskOutputParams struct {
	ID string `json:"id,omitempty"`
}

// TaskOutputResult is one run and its in-memory output tail.
type TaskOutputResult struct {
	Task   TaskInfo `json:"task"`
	Output string   `json:"output"`
}

// TaskFinished is the task.finished event.
type TaskFinished struct {
	Task TaskInfo `json:"task"`
}

// TextPosition is a 0-based line and UTF-8 byte column.
type TextPosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

// TextSelection has an exclusive end position.
type TextSelection struct {
	Start   TextPosition `json:"start"`
	End     TextPosition `json:"end"`
	IsEmpty bool         `json:"isEmpty"`
}

// SelectionResult is the primary selection in the active editor.
type SelectionResult struct {
	Text      string        `json:"text"`
	FilePath  string        `json:"filePath"`
	FileURL   string        `json:"fileUrl"`
	Selection TextSelection `json:"selection"`
}

// LSPPositionParams selects a position by 1-based line and character column,
// the same convention as ui.reveal. An empty path means the active buffer.
type LSPPositionParams struct {
	Path string `json:"path,omitempty"`
	Line int    `json:"line"`
	Col  int    `json:"col"`
}

// LSPDiagnosticsParams selects diagnostics; an empty path returns them for
// every open buffer.
type LSPDiagnosticsParams struct {
	Path string `json:"path,omitempty"`
}

// LSPDiagnostic is one language-server problem with 1-based positions.
type LSPDiagnostic struct {
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Col      int    `json:"col"`
	EndLine  int    `json:"endLine"`
	EndCol   int    `json:"endCol"`
	Severity int    `json:"severity"` // 1 error, 2 warning, 3 information, 4 hint
	Source   string `json:"source,omitempty"`
	Code     string `json:"code,omitempty"`
	Message  string `json:"message"`
}

// LSPServerInfo reports one configured language server.
type LSPServerInfo struct {
	Language string `json:"language"`
	Status   string `json:"status"`
}

// LSPDiagnosticsResult is the diagnostics of one or all buffers.
type LSPDiagnosticsResult struct {
	Diagnostics []LSPDiagnostic `json:"diagnostics"`
	Servers     []LSPServerInfo `json:"servers"`
}

// LSPLocation is a location in a file with 1-based positions.
type LSPLocation struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Col     int    `json:"col"`
	EndLine int    `json:"endLine"`
	EndCol  int    `json:"endCol"`
}

// LSPLocationsResult lists definitions or references.
type LSPLocationsResult struct {
	Locations []LSPLocation `json:"locations"`
}

// LSPHoverResult is plain-text documentation under the cursor.
type LSPHoverResult struct {
	Text string `json:"text"`
}

// LSPRenameParams renames the symbol at a position.
type LSPRenameParams struct {
	Path    string `json:"path,omitempty"`
	Line    int    `json:"line"`
	Col     int    `json:"col"`
	NewName string `json:"newName"`
}

// LSPRenameResult reports what a rename changed.
type LSPRenameResult struct {
	Files int `json:"files"`
	Edits int `json:"edits"`
}

// LSPCodeActionsParams asks for fixes at a position.
type LSPCodeActionsParams struct {
	Path string `json:"path,omitempty"`
	Line int    `json:"line"`
	Col  int    `json:"col"`
}

// LSPCodeAction is one fix offered by a server.
type LSPCodeAction struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	Kind  string `json:"kind,omitempty"`
}

// LSPCodeActionsResult lists fixes at a position.
type LSPCodeActionsResult struct {
	Actions []LSPCodeAction `json:"actions"`
}

// LSPApplyCodeActionParams applies an action returned by lsp.codeActions.
type LSPApplyCodeActionParams struct {
	Path string `json:"path,omitempty"`
	ID   int    `json:"id"`
}

// GitStatusParams selects the repository state. An empty path uses the
// session's repository.
type GitStatusParams struct {
	Path string `json:"path,omitempty"`
}

// GitFileStatus is one changed file in git status.
type GitFileStatus struct {
	Path       string `json:"path"`
	OldPath    string `json:"oldPath,omitempty"`
	Status     string `json:"status"`
	Staged     bool   `json:"staged"`
	Unstaged   bool   `json:"unstaged"`
	Untracked  bool   `json:"untracked,omitempty"`
	Conflicted bool   `json:"conflicted,omitempty"`
}

// GitStatusResult is the branch and changed files of a repository.
type GitStatusResult struct {
	Root     string          `json:"root"`
	Branch   string          `json:"branch"`
	Upstream string          `json:"upstream,omitempty"`
	Ahead    int             `json:"ahead,omitempty"`
	Behind   int             `json:"behind,omitempty"`
	Files    []GitFileStatus `json:"files"`
}

// GitDiffParams asks for the diff of one file. Without a path the whole
// repository is diffed. Staged compares the index with HEAD.
type GitDiffParams struct {
	Path   string `json:"path,omitempty"`
	Staged bool   `json:"staged,omitempty"`
}

// GitDiffLine is one line of a hunk; kind is " ", "+" or "-".
type GitDiffLine struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// GitHunk is one @@ block. Patch is the exact text to apply, so an agent can
// stage a hunk without rebuilding it.
type GitHunk struct {
	OldStart int           `json:"oldStart"`
	OldLines int           `json:"oldLines"`
	NewStart int           `json:"newStart"`
	NewLines int           `json:"newLines"`
	Section  string        `json:"section,omitempty"`
	Lines    []GitDiffLine `json:"lines"`
	Patch    string        `json:"patch"`
}

// GitDiffResult is a parsed diff plus its raw text.
type GitDiffResult struct {
	Path  string        `json:"path,omitempty"`
	Hunks []GitHunk     `json:"hunks"`
	Text  string        `json:"text"`
	Files []GitFileDiff `json:"files,omitempty"`
}

// GitFileDiff groups hunks by file when the request covered the repository.
type GitFileDiff struct {
	Path    string    `json:"path"`
	OldPath string    `json:"oldPath,omitempty"`
	Hunks   []GitHunk `json:"hunks"`
}

// GitStageParams stages a whole file, or one hunk when Hunk is set.
type GitStageParams struct {
	Path string   `json:"path"`
	Hunk *GitHunk `json:"hunk,omitempty"`
}

// GitCommitParams commits the selected repository-relative paths.
type GitCommitParams struct {
	Message string   `json:"message"`
	Paths   []string `json:"paths,omitempty"`
	Amend   bool     `json:"amend,omitempty"`
}

// GitCommitResult is the new commit hash.
type GitCommitResult struct {
	Commit string `json:"commit"`
}

// DiagnosticsChanged is the diagnostics.changed event.
type DiagnosticsChanged struct {
	Path        string          `json:"path"`
	Diagnostics []LSPDiagnostic `json:"diagnostics"`
}

// DebugBreakpoint is one line marked in a source file.
type DebugBreakpoint struct {
	Path string `json:"path"`
	Line int    `json:"line"`
}

// DebugFrame is one stack frame. Line and Column are 1-based, like DAP.
type DebugFrame struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Path   string `json:"path,omitempty"`
	Line   int    `json:"line,omitempty"`
	Column int    `json:"column,omitempty"`
}

// DebugScope is one variable scope of a frame.
type DebugScope struct {
	Name      string `json:"name"`
	Reference int    `json:"reference"`
	Expensive bool   `json:"expensive,omitempty"`
}

// DebugVariable is one value in a scope or a structured value's children.
type DebugVariable struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	Type      string `json:"type,omitempty"`
	Reference int    `json:"reference,omitempty"`
}

// DebugStatusResult describes the debugger and the last pause.
type DebugStatusResult struct {
	State       string            `json:"state"` // idle, starting, running, paused, terminated
	Reason      string            `json:"reason,omitempty"`
	ThreadID    int               `json:"threadId,omitempty"`
	FrameID     int               `json:"frameId,omitempty"`
	Frames      []DebugFrame      `json:"frames,omitempty"`
	Scopes      []DebugScope      `json:"scopes,omitempty"`
	Breakpoints []DebugBreakpoint `json:"breakpoints,omitempty"`
	Output      []string          `json:"output,omitempty"`
}

// DebugBreakpointsParams lists breakpoints, or replaces the lines of one file
// when Path is set.
type DebugBreakpointsParams struct {
	Path  string `json:"path,omitempty"`
	Lines []int  `json:"lines,omitempty"`
}

// DebugBreakpointsResult is the current set of breakpoints.
type DebugBreakpointsResult struct {
	Breakpoints []DebugBreakpoint `json:"breakpoints"`
}

// DebugStartParams starts a debug session. Program overrides the adapter's
// configured launch program.
type DebugStartParams struct {
	Program string `json:"program,omitempty"`
}

// DebugStepParams is the kind of execution command: over, into, out or pause.
type DebugStepParams struct {
	Kind string `json:"kind"`
}

// DebugStackParams selects a frame; 0 means the current one.
type DebugStackParams struct {
	FrameID int `json:"frameId,omitempty"`
}

// DebugStackResult is a thread's call stack and the scopes of one frame.
type DebugStackResult struct {
	Frames []DebugFrame `json:"frames"`
	Scopes []DebugScope `json:"scopes,omitempty"`
}

// DebugVariablesParams asks for the children of a scope or value reference.
type DebugVariablesParams struct {
	Reference int `json:"reference"`
}

// DebugVariablesResult is the children of one reference.
type DebugVariablesResult struct {
	Variables []DebugVariable `json:"variables"`
}

// DebugEvaluateParams evaluates an expression in the current frame.
type DebugEvaluateParams struct {
	Expression string `json:"expression"`
}

// DebugEvaluateResult is the value of an expression.
type DebugEvaluateResult struct {
	Value string `json:"value"`
	Type  string `json:"type,omitempty"`
}

// DebugChanged is the debug.changed event.
type DebugChanged struct {
	Status DebugStatusResult `json:"status"`
}
