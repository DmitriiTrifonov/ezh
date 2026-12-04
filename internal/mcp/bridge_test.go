package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
	"github.com/DmitriiTrifonov/ezh/internal/server"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestBridgeTools(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "main.go")
	if err := os.WriteFile(path, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := server.New(server.Options{Paths: paths, Name: "mcp-test", Path: path, Editor: config.Default().Editor})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = s.Serve(context.Background())
		close(done)
	}()
	defer func() {
		s.Stop()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("session did not stop")
		}
	}()

	nc, err := server.WaitDial(paths, "mcp-test", 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	core := rpc.NewClient(nc)
	defer core.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := core.Call(ctx, proto.MethodInitialize, proto.InitializeParams{Protocol: proto.Version, Client: "mcp"}, nil); err != nil {
		t.Fatal(err)
	}

	serverTransport, clientTransport := sdk.NewInMemoryTransports()
	serverSession, err := NewServer(core, "test").Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	client := sdk.NewClient(&sdk.Implementation{Name: "test-client", Version: "test"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	for _, want := range []string{"session_info", "buffer_list", "buffer_read", "buffer_edit", "buffer_save", "ui_reveal",
		"git_status", "git_diff", "git_stage", "git_commit",
		"task_list", "task_run", "task_output", "ui_notify", "ui_ask",
		"debug_status", "debug_breakpoints", "debug_start", "debug_stop", "debug_continue",
		"debug_step", "debug_stack", "debug_variables", "debug_evaluate"} {
		if !slices.Contains(names, want) {
			t.Errorf("tool %q is not registered: %v", want, names)
		}
	}

	read := callTool[proto.BufferReadResult](t, ctx, session, "buffer_read", map[string]any{})
	if read.Text != "package main\n" || read.Buffer.Path != path {
		t.Fatalf("buffer_read: %+v", read)
	}
	edited := callTool[proto.BufferEditResult](t, ctx, session, "buffer_edit", map[string]any{
		"version": read.Buffer.Version,
		"start":   0,
		"end":     0,
		"text":    "// edited through MCP\n",
	})
	if edited.Version != read.Buffer.Version+1 {
		t.Fatalf("buffer_edit version: %+v", edited)
	}
	callTool[revealResult](t, ctx, session, "ui_reveal", map[string]any{"line": 1, "col": 3})
	callTool[proto.BufferSaveResult](t, ctx, session, "buffer_save", map[string]any{})
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "// edited through MCP\npackage main\n" {
		t.Fatalf("saved text: %q", body)
	}

	stale, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "buffer_edit", Arguments: map[string]any{
		"version": 0, "start": 0, "end": 0, "text": "stale",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !stale.IsError {
		t.Fatalf("stale edit did not return a tool error: %+v", stale)
	}
}

func callTool[Out any](t *testing.T, ctx context.Context, session *sdk.ClientSession, name string, args map[string]any) Out {
	t.Helper()
	result, err := session.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if result.IsError {
		t.Fatalf("%s: tool error: %+v", name, result.Content)
	}
	if len(result.Content) != 1 {
		t.Fatalf("%s: content: %+v", name, result.Content)
	}
	text, ok := result.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("%s: content type %T", name, result.Content[0])
	}
	var out Out
	if err := json.Unmarshal([]byte(text.Text), &out); err != nil {
		t.Fatalf("%s: decode %q: %v", name, text.Text, err)
	}
	return out
}
