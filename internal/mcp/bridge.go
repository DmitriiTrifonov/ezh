package mcp

import (
	"context"
	"fmt"

	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// NewServer exposes the connected session through MCP tools. The RPC client
// must already have completed the Core API initialize handshake.
func NewServer(client *rpc.Client, version string) *sdk.Server {
	if version == "" {
		version = "dev"
	}
	s := sdk.NewServer(&sdk.Implementation{Name: "ezh", Version: version}, nil)

	sdk.AddTool(s, &sdk.Tool{
		Name:        "session_info",
		Description: "Get the connected ezh session, its project directory, open file and clients.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, proto.SessionInfo, error) {
		return call[proto.SessionInfo](ctx, client, proto.MethodSessionInfo, struct{}{})
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "buffer_list",
		Description: "List buffers open in the ezh session, including dirty state and edit version.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, proto.BufferListResult, error) {
		return call[proto.BufferListResult](ctx, client, proto.MethodBufferList, struct{}{})
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "buffer_read",
		Description: "Read the current text and version of an ezh buffer. Use this version for buffer_edit.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.BufferReadParams) (*sdk.CallToolResult, proto.BufferReadResult, error) {
		return call[proto.BufferReadResult](ctx, client, proto.MethodBufferRead, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "buffer_edit",
		Description: "Replace the byte range [start, end) in an ezh buffer. The edit is rejected if version is stale.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.BufferEditParams) (*sdk.CallToolResult, proto.BufferEditResult, error) {
		if in.Author == "" {
			in.Author = "agent:mcp"
		}
		return call[proto.BufferEditResult](ctx, client, proto.MethodBufferEdit, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "buffer_save",
		Description: "Save an ezh buffer to its file without discarding unsaved editor changes.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.BufferSaveParams) (*sdk.CallToolResult, proto.BufferSaveResult, error) {
		return call[proto.BufferSaveResult](ctx, client, proto.MethodBufferSave, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "ui_reveal",
		Description: "Move the editor cursor to a 1-based line and column and scroll them into view.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.RevealParams) (*sdk.CallToolResult, revealResult, error) {
		if _, _, err := call[bool](ctx, client, proto.MethodUIReveal, in); err != nil {
			return nil, revealResult{}, err
		}
		return nil, revealResult{Revealed: true}, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "ui_notify",
		Description: "Show a message in the editor, and a desktop notification when no client is attached.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.UINotifyParams) (*sdk.CallToolResult, notifyResult, error) {
		if _, _, err := call[bool](ctx, client, proto.MethodUINotify, in); err != nil {
			return nil, notifyResult{}, err
		}
		return nil, notifyResult{Notified: true}, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "ui_ask",
		Description: "Ask the human a question with options. Blocks until answered; the question is queued while the editor is detached.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.UIAskParams) (*sdk.CallToolResult, proto.UIAskResult, error) {
		return call[proto.UIAskResult](ctx, client, proto.MethodUIAsk, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "diagnostics_get",
		Description: "Read language-server diagnostics for one buffer, or for every open buffer when path is empty. Positions are 1-based.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.LSPDiagnosticsParams) (*sdk.CallToolResult, proto.LSPDiagnosticsResult, error) {
		return call[proto.LSPDiagnosticsResult](ctx, client, proto.MethodLSPDiagnostics, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "lsp_hover",
		Description: "Ask the language server for documentation at a 1-based line and character column.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.LSPPositionParams) (*sdk.CallToolResult, proto.LSPHoverResult, error) {
		return call[proto.LSPHoverResult](ctx, client, proto.MethodLSPHover, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "lsp_definition",
		Description: "Find the definition of the symbol at a 1-based line and character column.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.LSPPositionParams) (*sdk.CallToolResult, proto.LSPLocationsResult, error) {
		return call[proto.LSPLocationsResult](ctx, client, proto.MethodLSPDefinition, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "lsp_references",
		Description: "Find references to the symbol at a 1-based line and character column.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.LSPPositionParams) (*sdk.CallToolResult, proto.LSPLocationsResult, error) {
		return call[proto.LSPLocationsResult](ctx, client, proto.MethodLSPReferences, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "lsp_rename",
		Description: "Rename the symbol at a 1-based line and character column across every file the language server reports.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.LSPRenameParams) (*sdk.CallToolResult, proto.LSPRenameResult, error) {
		return call[proto.LSPRenameResult](ctx, client, proto.MethodLSPRename, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "lsp_code_actions",
		Description: "List code actions (quick fixes and refactors) at a 1-based line and character column.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.LSPCodeActionsParams) (*sdk.CallToolResult, proto.LSPCodeActionsResult, error) {
		return call[proto.LSPCodeActionsResult](ctx, client, proto.MethodLSPCodeActions, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "lsp_apply_code_action",
		Description: "Apply one action returned by lsp_code_actions.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.LSPApplyCodeActionParams) (*sdk.CallToolResult, proto.LSPRenameResult, error) {
		return call[proto.LSPRenameResult](ctx, client, proto.MethodLSPApplyCodeAction, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "git_status",
		Description: "Read the branch, ahead/behind counts and changed files of the session's git repository.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.GitStatusParams) (*sdk.CallToolResult, proto.GitStatusResult, error) {
		return call[proto.GitStatusResult](ctx, client, proto.MethodGitStatus, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "git_diff",
		Description: "Read a parsed unified diff of one file, or of the whole repository when path is empty. Set staged for index-vs-HEAD.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.GitDiffParams) (*sdk.CallToolResult, proto.GitDiffResult, error) {
		return call[proto.GitDiffResult](ctx, client, proto.MethodGitDiff, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "git_stage",
		Description: "Stage a whole file, or one hunk returned by git_diff when hunk is set.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.GitStageParams) (*sdk.CallToolResult, gitStageResult, error) {
		if _, _, err := call[bool](ctx, client, proto.MethodGitStage, in); err != nil {
			return nil, gitStageResult{}, err
		}
		return nil, gitStageResult{Staged: true}, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "git_commit",
		Description: "Commit the selected repository-relative paths with a message. An empty paths list commits every change; amend rewrites the last commit.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.GitCommitParams) (*sdk.CallToolResult, proto.GitCommitResult, error) {
		return call[proto.GitCommitResult](ctx, client, proto.MethodGitCommit, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "task_list",
		Description: "List tasks configured in the project's .ezh.toml and recent runs.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, proto.TaskListResult, error) {
		return call[proto.TaskListResult](ctx, client, proto.MethodTaskList, struct{}{})
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "task_run",
		Description: "Start a named build, test or lint task from the project's .ezh.toml.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.TaskRunParams) (*sdk.CallToolResult, proto.TaskInfo, error) {
		return call[proto.TaskInfo](ctx, client, proto.MethodTaskRun, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "task_output",
		Description: "Read the output tail of a task run; an empty id means the latest run.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.TaskOutputParams) (*sdk.CallToolResult, proto.TaskOutputResult, error) {
		return call[proto.TaskOutputResult](ctx, client, proto.MethodTaskOutput, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "debug_status",
		Description: "Read the debugger state, breakpoints, call stack and program output.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, proto.DebugStatusResult, error) {
		return call[proto.DebugStatusResult](ctx, client, proto.MethodDebugStatus, struct{}{})
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "debug_breakpoints",
		Description: "List breakpoints, or replace the breakpoint lines of one file by setting path and lines.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.DebugBreakpointsParams) (*sdk.CallToolResult, proto.DebugBreakpointsResult, error) {
		return call[proto.DebugBreakpointsResult](ctx, client, proto.MethodDebugBreakpoints, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "debug_start",
		Description: "Start the configured DAP adapter for the active file. Program overrides the adapter's launch program.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.DebugStartParams) (*sdk.CallToolResult, proto.DebugStatusResult, error) {
		return call[proto.DebugStatusResult](ctx, client, proto.MethodDebugStart, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "debug_stop",
		Description: "Stop the debugger and terminate the debuggee.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, proto.DebugStatusResult, error) {
		return call[proto.DebugStatusResult](ctx, client, proto.MethodDebugStop, struct{}{})
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "debug_continue",
		Description: "Resume a paused debuggee.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, proto.DebugStatusResult, error) {
		return call[proto.DebugStatusResult](ctx, client, proto.MethodDebugContinue, struct{}{})
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "debug_step",
		Description: "Run one debugger command: over, into, out or pause.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.DebugStepParams) (*sdk.CallToolResult, proto.DebugStatusResult, error) {
		return call[proto.DebugStatusResult](ctx, client, proto.MethodDebugStep, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "debug_stack",
		Description: "Read the call stack and the scopes of the current frame. A nonzero frameId selects another frame first.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.DebugStackParams) (*sdk.CallToolResult, proto.DebugStackResult, error) {
		return call[proto.DebugStackResult](ctx, client, proto.MethodDebugStack, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "debug_variables",
		Description: "Read the children of a scope or structured value returned by debug_stack or debug_variables.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.DebugVariablesParams) (*sdk.CallToolResult, proto.DebugVariablesResult, error) {
		return call[proto.DebugVariablesResult](ctx, client, proto.MethodDebugVariables, in)
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "debug_evaluate",
		Description: "Evaluate an expression in the current stack frame while the program is paused.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proto.DebugEvaluateParams) (*sdk.CallToolResult, proto.DebugEvaluateResult, error) {
		return call[proto.DebugEvaluateResult](ctx, client, proto.MethodDebugEvaluate, in)
	})
	return s
}

type revealResult struct {
	Revealed bool `json:"revealed"`
}

type notifyResult struct {
	Notified bool `json:"notified"`
}

type gitStageResult struct {
	Staged bool `json:"staged"`
}

func call[Out any](ctx context.Context, client *rpc.Client, method string, params any) (*sdk.CallToolResult, Out, error) {
	var out Out
	if err := client.Call(ctx, method, params, &out); err != nil {
		return nil, out, fmt.Errorf("ezh %s: %w", method, err)
	}
	return nil, out, nil
}

// Run serves MCP over stdin and stdout until the client disconnects or ctx is
// cancelled. Diagnostics must go to stderr, never to the stdout transport.
func Run(ctx context.Context, client *rpc.Client, version string) error {
	return NewServer(client, version).Run(ctx, &sdk.StdioTransport{})
}
