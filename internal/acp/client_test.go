package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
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
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{"sessionId": "s1"},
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
