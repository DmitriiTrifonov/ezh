package server

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

// TestACPServerHelperProcess is the fake agent used by the tests below. The
// test binary re-executes itself with GO_WANT_SERVER_ACP=1.
func TestACPServerHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_SERVER_ACP") != "1" {
		return
	}
	enc := json.NewEncoder(os.Stdout)
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 64<<10), 8<<20)
	var promptID json.RawMessage
	for in.Scan() {
		var m struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id,omitempty"`
			Method  string          `json:"method,omitempty"`
			Params  json.RawMessage `json:"params,omitempty"`
		}
		if json.Unmarshal(in.Bytes(), &m) != nil {
			continue
		}
		switch m.Method {
		case "initialize":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{
					"protocolVersion": 1,
					"agentInfo":       map[string]string{"name": "fake-acp", "version": "1"},
				},
			})
		case "session/new":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{"sessionId": "s1"},
			})
		case "session/prompt":
			promptID = append(json.RawMessage(nil), m.ID...)
			var p struct {
				Prompt []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(m.Params, &p)
			text := ""
			if len(p.Prompt) > 0 {
				text = p.Prompt[0].Text
			}
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "method": "session/update",
				"params": map[string]any{
					"sessionId": "s1",
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"messageId":     "m1",
						"content":       map[string]string{"type": "text", "text": "hello from acp"},
					},
				},
			})
			if strings.Contains(text, "permission") {
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0", "id": 500,
					"method": "session/request_permission",
					"params": map[string]any{
						"sessionId": "s1",
						"toolCall":  map[string]any{"toolCallId": "c1", "title": "edit main.go", "kind": "edit"},
						"options": []map[string]string{
							{"optionId": "allow", "name": "Allow", "kind": "allow_once"},
							{"optionId": "reject", "name": "Reject", "kind": "reject_once"},
						},
					},
				})
				continue
			}
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "id": promptID,
				"result": map[string]any{"stopReason": "end_turn"},
			})
		case "":
			if string(m.ID) == "500" {
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0", "method": "session/update",
					"params": map[string]any{
						"sessionId": "s1",
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "c1",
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

func TestACPChatWindow(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 100, 20, "")

	// The ACP agent is started directly; the RPC path is covered by the CLI
	// and by the chat test below.
	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if info.Kind != "acp" || !info.Running {
		t.Fatalf("acp info: %+v", info)
	}
	waitForFrame(t, frames, "connected to")

	for _, k := range []string{"h", "i", "<CR>"} {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: k})
	}
	waitForFrame(t, frames, "agent: hello from acp")

	list := callT[proto.AgentListResult](t, cli, proto.MethodAgentList, struct{}{})
	found := false
	for _, a := range list.Agents {
		if a.ID == info.ID && a.Kind == "acp" && a.Running {
			found = true
		}
	}
	if !found {
		t.Fatalf("agent list does not contain %s: %+v", info.ID, list.Agents)
	}

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: info.ID})
	deadline := time.Now().Add(3 * time.Second)
	for s.acpAgent(info.ID) != nil {
		if time.Now().After(deadline) {
			t.Fatal("ACP agent did not stop")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestACPPermissionUsesApprovalWindow(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 100, 20, "")

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "")
	if err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "connected to")

	for _, k := range []string{"p", "e", "r", "m", "i", "s", "s", "i", "o", "n", "<CR>"} {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: k})
	}
	waitForFrame(t, frames, "edit main.go")
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "y"})
	waitForFrame(t, frames, "tool: c1 completed")

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: info.ID})
}
