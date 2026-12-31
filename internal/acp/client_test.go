package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type testMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   json.RawMessage `json:"error,omitempty"`
}

// TestACPHelperProcess is not a real test: the test binary re-executes itself
// with GO_WANT_ACP_HELPER=1 and this function speaks the agent side of ACP.
func TestACPHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_ACP_HELPER") != "1" {
		return
	}
	enc := json.NewEncoder(os.Stdout)
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 64<<10), 8<<20)
	var promptID json.RawMessage
	for in.Scan() {
		var m testMessage
		if json.Unmarshal(in.Bytes(), &m) != nil {
			continue
		}
		switch m.Method {
		case "initialize":
			var p struct {
				ClientInfo struct {
					Name    string `json:"name"`
					Version string `json:"version"`
				} `json:"clientInfo"`
			}
			_ = json.Unmarshal(m.Params, &p)
			if p.ClientInfo.Version == "" {
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0", "id": m.ID,
					"error": map[string]any{
						"code":    -32602,
						"message": `Invalid params: clientInfo.version._errors: ["Invalid input: expected string, received undefined"]`,
					},
				})
				continue
			}
			if want := os.Getenv("GO_WANT_ACP_VERSION"); want != "" && p.ClientInfo.Version != want {
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0", "id": m.ID,
					"error": map[string]any{
						"code":    -32602,
						"message": "Invalid params: clientInfo.version is " + p.ClientInfo.Version + ", want " + want,
					},
				})
				continue
			}
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{
					"protocolVersion": 1,
					"agentInfo":       map[string]string{"name": "fake-agent", "version": "1.0"},
				},
			})
		case "session/new":
			if path := os.Getenv("GO_WANT_ACP_MCP_FILE"); path != "" {
				var p struct {
					MCPServers json.RawMessage `json:"mcpServers"`
				}
				if json.Unmarshal(m.Params, &p) == nil {
					if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
						_, _ = f.Write(append(append([]byte(nil), p.MCPServers...), '\n'))
						_ = f.Close()
					}
				}
			}
			res := map[string]any{"sessionId": "s1"}
			if os.Getenv("GO_WANT_ACP_CONFIG") == "1" {
				res["configOptions"] = []map[string]any{
					{
						"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": "gemini-4-neon",
						"options": []map[string]any{
							{"group": "gemini", "name": "Gemini", "options": []map[string]string{
								{"value": "gemini-4-neon", "name": "Gemini Neon"},
								{"value": "gemini-4-carbon", "name": "Gemini Carbon"},
							}},
						},
					},
					{
						"id": "thought_level", "name": "Thinking Level", "category": "thought_level", "type": "select", "currentValue": "high",
						"options": []map[string]string{
							{"value": "low", "name": "Low"},
							{"value": "medium", "name": "Medium"},
							{"value": "high", "name": "High"},
							{"value": "xhigh", "name": "Extra"},
						},
					},
				}
			}
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": res,
			})
		case "session/set_config_option":
			var p struct {
				SessionID string `json:"sessionId"`
				ConfigID  string `json:"configId"`
				Value     string `json:"value"`
			}
			_ = json.Unmarshal(m.Params, &p)
			modelVal := "gemini-4-neon"
			effortVal := "high"
			effortOpts := []map[string]string{
				{"value": "low", "name": "Low"},
				{"value": "medium", "name": "Medium"},
				{"value": "high", "name": "High"},
				{"value": "xhigh", "name": "Extra"},
			}
			if p.ConfigID == "model" {
				modelVal = p.Value
				if modelVal == "gemini-4-carbon" {
					effortOpts = effortOpts[:3]
				}
			}
			if p.ConfigID == "thought_level" {
				effortVal = p.Value
			}
			opts := []map[string]any{
				{
					"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": modelVal,
					"options": []map[string]string{
						{"value": "gemini-4-neon", "name": "Gemini Neon"},
						{"value": "gemini-4-carbon", "name": "Gemini Carbon"},
					},
				},
				{
					"id": "thought_level", "name": "Thinking Level", "category": "thought_level", "type": "select", "currentValue": effortVal,
					"options": effortOpts,
				},
			}
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "method": "session/update",
				"params": map[string]any{
					"sessionId": p.SessionID,
					"update": map[string]any{
						"sessionUpdate": "config_option_update",
						"configOptions": opts,
					},
				},
			})
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{"configOptions": opts},
			})
		case "session/set_model":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{},
			})
		case "session/prompt":
			promptID = append(json.RawMessage(nil), m.ID...)
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "method": "session/update",
				"params": map[string]any{
					"sessionId": "s1",
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"messageId":     "m1",
						"content":       map[string]string{"type": "text", "text": "hello"},
					},
				},
			})
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "id": 100,
				"method": "session/request_permission",
				"params": map[string]any{
					"sessionId": "s1",
					"toolCall":  map[string]any{"toolCallId": "c1", "title": "run tests", "kind": "execute"},
					"options": []map[string]string{
						{"optionId": "allow", "name": "Allow", "kind": "allow_once"},
						{"optionId": "reject", "name": "Reject", "kind": "reject_once"},
					},
				},
			})
		case "":
			// A response from the client to our permission request.
			if string(m.ID) == "100" {
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0", "method": "session/update",
					"params": map[string]any{
						"sessionId": "s1",
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "c1",
							"title":         "run tests",
							"status":        "completed",
						},
					},
				})
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0", "id": promptID,
					"result": map[string]any{"stopReason": "end_turn"},
				})
			}
		}
	}
}

func startTestSession(t *testing.T, updates *[]SessionUpdate, perms *[]PermissionRequest) *Session {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=TestACPHelperProcess")
	cmd.Env = append(os.Environ(), "GO_WANT_ACP_HELPER=1")
	s, err := Start(Options{
		Command: cmd.Args,
		Env:     []string{"GO_WANT_ACP_HELPER=1"},
		OnUpdate: func(u SessionUpdate) {
			*updates = append(*updates, u)
		},
		OnPermission: func(p PermissionRequest) PermissionOutcome {
			*perms = append(*perms, p)
			return PermissionOutcome{Outcome: "selected", OptionID: "allow"}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestInitializeFillsClientVersion(t *testing.T) {
	t.Setenv("GO_WANT_ACP_VERSION", "2.3.4")
	s, err := Start(Options{
		Command: []string{os.Args[0], "-test.run=TestACPHelperProcess"},
		Env:     []string{"GO_WANT_ACP_HELPER=1"},
		Version: "2.3.4",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := s.Initialize(ctx, Implementation{Name: "ezh"}); err != nil {
		t.Fatalf("initialize without an explicit client version: %v", err)
	}
}

func TestInitializePromptAndPermission(t *testing.T) {
	var updates []SessionUpdate
	var perms []PermissionRequest
	s := startTestSession(t, &updates, &perms)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	info, err := s.Initialize(ctx, Implementation{Name: "ezh", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if info.ProtocolVersion != 1 || info.AgentInfo.Name != "fake-agent" {
		t.Fatalf("initialize: %+v", info)
	}
	id, err := s.NewSession(ctx, t.TempDir())
	if err != nil || id != "s1" {
		t.Fatalf("new session: %q, %v", id, err)
	}
	stop, err := s.Prompt(ctx, "please work")
	if err != nil {
		t.Fatal(err)
	}
	if stop != "end_turn" {
		t.Fatalf("stop reason = %q", stop)
	}
	if len(perms) != 1 || perms[0].ToolCall.ToolCallID != "c1" {
		t.Fatalf("permission requests: %+v", perms)
	}
	if len(updates) < 2 {
		t.Fatalf("updates: %+v", updates)
	}
	if updates[0].SessionUpdate != "agent_message_chunk" || updates[0].Content == nil || updates[0].Content.Text != "hello" {
		t.Fatalf("first update: %+v", updates[0])
	}
	if updates[1].SessionUpdate != "tool_call" || updates[1].Status != "completed" {
		t.Fatalf("tool update: %+v", updates[1])
	}
}

func TestConfigOptionsAndSetConfigOption(t *testing.T) {
	t.Setenv("GO_WANT_ACP_CONFIG", "1")
	var updates []SessionUpdate
	var perms []PermissionRequest
	s := startTestSession(t, &updates, &perms)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := s.Initialize(ctx, Implementation{Name: "ezh", Version: "test"}); err != nil {
		t.Fatal(err)
	}
	sess, err := s.NewSessionDetailed(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(sess.ConfigOptions) != 2 {
		t.Fatalf("configOptions = %+v, want 2", sess.ConfigOptions)
	}
	if len(sess.ConfigOptions[0].Options) != 2 || sess.ConfigOptions[0].Options[0].Group != "Gemini" {
		t.Fatalf("grouped options did not flatten: %+v", sess.ConfigOptions[0].Options)
	}
	updated, err := s.SetConfigOption(ctx, "model", "gemini-4-carbon")
	if err != nil {
		t.Fatal(err)
	}
	if len(updated) != 2 || updated[0].CurrentValue != "gemini-4-carbon" || len(updated[1].Options) != 3 {
		t.Fatalf("updated configOptions = %+v", updated)
	}
	if err := s.SetModel(ctx, "gemini-4-carbon"); err != nil {
		t.Fatalf("SetModel error: %v", err)
	}
	foundUpdate := false
	for _, u := range updates {
		if u.SessionUpdate == "config_option_update" && len(u.ConfigOptions) == 2 {
			foundUpdate = true
		}
	}
	if !foundUpdate {
		t.Fatalf("expected config_option_update notification, got %+v", updates)
	}
}

func TestNewSessionDetailedMCPServers(t *testing.T) {
	recordPath := filepath.Join(t.TempDir(), "mcp-servers.jsonl")
	t.Setenv("GO_WANT_ACP_MCP_FILE", recordPath)

	s, err := Start(Options{
		Command: []string{os.Args[0], "-test.run=TestACPHelperProcess"},
		Env:     []string{"GO_WANT_ACP_HELPER=1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := s.Initialize(ctx, Implementation{Name: "ezh", Version: "test"}); err != nil {
		t.Fatal(err)
	}
	input := MCPServer{Name: "bare", Command: "bare-cmd"}
	full := MCPServer{
		Name: "spannercg", Command: "spannercg", Args: []string{"serve", "--mcp"},
		Env: []MCPEnvVar{{Name: "B", Value: "2"}, {Name: "A", Value: "1"}},
	}
	if _, err := s.NewSessionDetailed(ctx, t.TempDir(), input, full); err != nil {
		t.Fatal(err)
	}
	if input.Args != nil || input.Env != nil {
		t.Fatalf("NewSessionDetailed mutated caller entry: %+v", input)
	}
	if _, err := s.NewSessionDetailed(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.NewSession(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 {
		t.Fatalf("recorded %d requests, want 3: %s", len(lines), data)
	}

	var first []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 {
		t.Fatalf("first servers = %s", lines[0])
	}
	if string(first[0]["args"]) != "[]" || string(first[0]["env"]) != "[]" {
		t.Fatalf("nil args/env were not normalized to []: %s", lines[0])
	}
	var gotFull MCPServer
	one, _ := json.Marshal(first[1])
	if err := json.Unmarshal(one, &gotFull); err != nil {
		t.Fatal(err)
	}
	if gotFull.Name != "spannercg" || gotFull.Command != "spannercg" ||
		!reflect.DeepEqual(gotFull.Args, full.Args) || !reflect.DeepEqual(gotFull.Env, full.Env) {
		t.Fatalf("full server = %+v, want %+v", gotFull, full)
	}
	for _, key := range []string{"name", "command", "args", "env"} {
		if _, ok := first[1][key]; !ok {
			t.Fatalf("missing %q in %s", key, one)
		}
	}
	var keys map[string]any
	_ = json.Unmarshal(one, &keys)
	if len(keys) != 4 {
		t.Fatalf("unexpected extra fields (such as type): %s", one)
	}
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) != "[]" {
			t.Fatalf("mcpServers without servers = %s, want []", line)
		}
	}
}

func TestDebugLogsIncomingMessages(t *testing.T) {
	run := func(debug bool) string {
		var buf bytes.Buffer
		s, err := Start(Options{
			Command: []string{os.Args[0], "-test.run=TestACPHelperProcess"},
			Env:     []string{"GO_WANT_ACP_HELPER=1"},
			Log:     &buf,
			Debug:   debug,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := s.Initialize(ctx, Implementation{Name: "ezh", Version: "test"}); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}

	off := run(false)
	if strings.Contains(off, "<- ") {
		t.Fatalf("expected no incoming traffic logged with Debug=false, got:\n%s", off)
	}
	if !strings.Contains(off, "-> ") {
		t.Fatalf("expected outgoing traffic logged with Debug=false, got:\n%s", off)
	}

	on := run(true)
	if !strings.Contains(on, "<- ") || !strings.Contains(on, "fake-agent") {
		t.Fatalf("expected incoming traffic logged with Debug=true, got:\n%s", on)
	}
}
