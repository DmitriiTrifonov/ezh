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
	return s
}

type revealResult struct {
	Revealed bool `json:"revealed"`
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
