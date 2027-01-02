package server

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/acp"
	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// TestACPServerHelperProcess is the fake agent used by the tests below. The
// test binary re-executes itself with GO_WANT_SERVER_ACP=1.
func TestACPServerHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_SERVER_ACP") != "1" {
		return
	}
	enc := json.NewEncoder(os.Stdout)
	// Prompt goroutines (cancellable slow tasks) emit concurrently with the
	// scan loop, so every Encode goes through a mutex.
	var encMu sync.Mutex
	emit := func(v any) {
		encMu.Lock()
		_ = enc.Encode(v)
		encMu.Unlock()
	}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 64<<10), 8<<20)
	var promptID json.RawMessage
	// promptCancel is closed by session/cancel to abort the running prompt;
	// only the scan loop reads or replaces it.
	var promptCancel chan struct{}
	sessionID := ""
	sessionCount := 0
	cfgModel := "gemini-4-neon"
	cfgEffort := "high"
	buildConfigOptions := func() []map[string]any {
		effortOpts := []map[string]string{
			{"value": "low", "name": "Low"},
			{"value": "medium", "name": "Medium"},
			{"value": "high", "name": "High"},
			{"value": "xhigh", "name": "Extra"},
		}
		if cfgModel == "gemini-4-carbon" {
			effortOpts = effortOpts[:3]
			if cfgEffort == "xhigh" {
				cfgEffort = "high"
			}
		}
		return []map[string]any{
			{
				"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": cfgModel,
				"options": []map[string]string{
					{"value": "gemini-4-neon", "name": "Gemini Neon"},
					{"value": "gemini-4-carbon", "name": "Gemini Carbon"},
					{"value": "claude-opus-5-5", "name": "Claude Opus 5.5"},
				},
			},
			{
				"id": "thought_level", "name": "Thinking Level", "category": "thought_level", "type": "select", "currentValue": cfgEffort,
				"options": effortOpts,
			},
		}
	}
	for in.Scan() {
		var m struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id,omitempty"`
			Method  string          `json:"method,omitempty"`
			Params  json.RawMessage `json:"params,omitempty"`
			Result  json.RawMessage `json:"result,omitempty"`
		}
		if json.Unmarshal(in.Bytes(), &m) != nil {
			continue
		}
		switch m.Method {
		case "initialize":
			// Strict ACP agents require a non-empty clientInfo.version; reject
			// the handshake without it so the tests catch a regression.
			var p struct {
				ClientInfo struct {
					Name    string `json:"name"`
					Version string `json:"version"`
				} `json:"clientInfo"`
			}
			_ = json.Unmarshal(m.Params, &p)
			if p.ClientInfo.Version == "" {
				emit(map[string]any{
					"jsonrpc": "2.0", "id": m.ID,
					"error": map[string]any{
						"code":    -32602,
						"message": `Invalid params: clientInfo.version._errors: ["Invalid input: expected string, received undefined"]`,
					},
				})
				continue
			}
			if want := os.Getenv("EZH_TEST_ACP_VERSION"); want != "" && p.ClientInfo.Version != want {
				emit(map[string]any{
					"jsonrpc": "2.0", "id": m.ID,
					"error": map[string]any{
						"code":    -32602,
						"message": "Invalid params: clientInfo.version is " + p.ClientInfo.Version + ", want " + want,
					},
				})
				continue
			}
			emit(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{
					"protocolVersion": 1,
					"agentInfo":       map[string]string{"name": "fake-acp", "version": "1"},
				},
			})
		case "session/new":
			if path := os.Getenv("EZH_TEST_ACP_MCP_FILE"); path != "" {
				if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
					_, _ = f.Write(append(append([]byte(nil), m.Params...), '\n'))
					_ = f.Close()
				}
			}
			sessionCount++
			sessionID = fmt.Sprintf("s%d", sessionCount)
			res := map[string]any{"sessionId": sessionID}
			if os.Getenv("EZH_TEST_ACP_CONFIG") == "1" {
				res["configOptions"] = buildConfigOptions()
			}
			if os.Getenv("EZH_TEST_ACP_LEGACY_MODELS") == "1" {
				res["models"] = map[string]any{
					"currentModelId": "legacy-fast",
					"availableModels": []map[string]string{
						{"modelId": "legacy-fast", "name": "Legacy Fast"},
						{"modelId": "legacy-pro", "name": "Legacy Pro"},
					},
				}
			}
			emit(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": res,
			})
			if rawCmds := os.Getenv("EZH_TEST_ACP_COMMANDS"); rawCmds != "" {
				var cmds []map[string]string
				for _, name := range strings.Split(rawCmds, ",") {
					name = strings.TrimSpace(name)
					if name != "" {
						cmds = append(cmds, map[string]string{"name": name, "description": name + " command"})
					}
				}
				emit(map[string]any{
					"jsonrpc": "2.0", "method": "session/update",
					"params": map[string]any{
						"sessionId": sessionID,
						"update": map[string]any{
							"sessionUpdate":     "available_commands_update",
							"availableCommands": cmds,
						},
					},
				})
			}
		case "session/set_config_option":
			var p struct {
				SessionID string `json:"sessionId"`
				ConfigID  string `json:"configId"`
				Value     string `json:"value"`
			}
			_ = json.Unmarshal(m.Params, &p)
			switch p.ConfigID {
			case "model":
				cfgModel = p.Value
			case "thought_level":
				cfgEffort = p.Value
			}
			opts := buildConfigOptions()
			emit(map[string]any{
				"jsonrpc": "2.0", "method": "session/update",
				"params": map[string]any{
					"sessionId": p.SessionID,
					"update": map[string]any{
						"sessionUpdate": "config_option_update",
						"configOptions": opts,
					},
				},
			})
			emit(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{"configOptions": opts},
			})
		case "session/set_model":
			emit(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{},
			})
		case "session/cancel":
			// A notification: abort the running prompt, if any.
			if promptCancel != nil {
				select {
				case <-promptCancel:
				default:
					close(promptCancel)
				}
			}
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
			if strings.HasPrefix(text, "/compact") || strings.HasPrefix(text, "/compress") {
				emit(map[string]any{
					"jsonrpc": "2.0", "method": "session/update",
					"params": map[string]any{
						"sessionId": sessionID,
						"update": map[string]any{
							"sessionUpdate": "usage_update",
							"used":          53000,
							"size":          200000,
							"cost":          map[string]any{"amount": 0.045, "currency": "USD"},
						},
					},
				})
				if os.Getenv("EZH_TEST_ACP_SLOW_COMPACT") == "1" {
					time.Sleep(450 * time.Millisecond)
				}
				emit(map[string]any{
					"jsonrpc": "2.0", "method": "session/update",
					"params": map[string]any{
						"sessionId": sessionID,
						"update": map[string]any{
							"sessionUpdate": "compaction_summary_chunk",
							"messageId":     "cmp1",
							"content":       map[string]string{"type": "text", "text": "received:" + text},
						},
					},
				})
				emit(map[string]any{
					"jsonrpc": "2.0", "method": "session/update",
					"params": map[string]any{
						"sessionId": sessionID,
						"update": map[string]any{
							"sessionUpdate": "usage_update",
							"used":          18000,
							"size":          200000,
							"cost":          map[string]any{"amount": 0.05, "currency": "USD"},
						},
					},
				})
				emit(map[string]any{
					"jsonrpc": "2.0", "id": promptID,
					"result": map[string]any{
						"stopReason": "end_turn",
						"usage":      map[string]any{"inputTokens": 1200, "outputTokens": 300, "totalTokens": 1500},
					},
				})
				continue
			}
			if strings.Contains(text, "slowtask") {
				id := append(json.RawMessage(nil), promptID...)
				ch := make(chan struct{})
				promptCancel = ch
				go func() {
					emit(map[string]any{
						"jsonrpc": "2.0", "method": "session/update",
						"params": map[string]any{
							"sessionId": sessionID,
							"update": map[string]any{
								"sessionUpdate": "usage_update",
								"used":          80000,
								"size":          200000,
								"cost":          map[string]any{"amount": 0.12, "currency": "USD"},
							},
						},
					})
					select {
					case <-time.After(450 * time.Millisecond):
					case <-ch:
						emit(map[string]any{
							"jsonrpc": "2.0", "id": id,
							"result": map[string]any{"stopReason": "cancelled"},
						})
						return
					}
					emit(map[string]any{
						"jsonrpc": "2.0", "method": "session/update",
						"params": map[string]any{
							"sessionId": sessionID,
							"update": map[string]any{
								"sessionUpdate": "agent_message_chunk",
								"messageId":     "slow1",
								"content":       map[string]string{"type": "text", "text": "slowtask done"},
							},
						},
					})
					emit(map[string]any{
						"jsonrpc": "2.0", "id": id,
						"result": map[string]any{
							"stopReason": "end_turn",
							"usage":      map[string]any{"inputTokens": 5000, "outputTokens": 1000, "totalTokens": 6000},
						},
					})
				}()
				continue
			}
			replyText := "hello from acp"
			if strings.HasPrefix(text, "reply:") {
				replyText = text
			}
			emit(map[string]any{
				"jsonrpc": "2.0", "method": "session/update",
				"params": map[string]any{
					"sessionId": sessionID,
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"messageId":     "m1",
						"content":       map[string]string{"type": "text", "text": replyText},
					},
				},
			})
			if strings.Contains(text, "elicit") {
				emit(map[string]any{
					"jsonrpc": "2.0", "id": 600,
					"method": "elicitation/create",
					"params": map[string]any{
						"sessionId": sessionID,
						"mode":      "form",
						"message":   "Configure release",
						"requestedSchema": json.RawMessage(`{
							"type": "object",
							"properties": {
								"target": {
									"type": "string",
									"title": "Target",
									"oneOf": [
										{"const": "staging", "title": "Staging"},
										{"const": "prod", "title": "Production"}
									]
								},
								"checks": {
									"type": "array",
									"title": "Checks",
									"items": {
										"type": "string",
										"anyOf": [
											{"const": "vet", "title": "Go vet"},
											{"const": "test", "title": "Go test"}
										]
									}
								},
								"note": {
									"type": "string",
									"title": "Release note"
								}
							},
							"required": ["target", "checks"]
						}`),
					},
				})
				continue
			}
			if strings.Contains(text, "choice") {
				emit(map[string]any{
					"jsonrpc": "2.0", "id": 700,
					"method": "session/request_permission",
					"params": map[string]any{
						"sessionId": sessionID,
						"toolCall":  map[string]any{"toolCallId": "q1", "title": "Choose database", "kind": "other"},
						"options": []map[string]string{
							{"optionId": "sqlite", "name": "SQLite", "kind": "allow_once"},
							{"optionId": "postgres", "name": "Postgres", "kind": "allow_once"},
							{"optionId": "cancel", "name": "Cancel", "kind": "reject_once"},
						},
					},
				})
				continue
			}
			if strings.Contains(text, "permission") {
				kind := "edit"
				if strings.Contains(text, "read") {
					kind = "read"
				}
				emit(map[string]any{
					"jsonrpc": "2.0", "id": 500,
					"method": "session/request_permission",
					"params": map[string]any{
						"sessionId": sessionID,
						"toolCall":  map[string]any{"toolCallId": "c1", "title": kind + " main.go", "kind": kind},
						"options": []map[string]string{
							{"optionId": "allow", "name": "Allow", "kind": "allow_once"},
							{"optionId": "always", "name": "Always", "kind": "allow_always"},
							{"optionId": "reject", "name": "Reject", "kind": "reject_once"},
						},
					},
				})
				continue
			}
			emit(map[string]any{
				"jsonrpc": "2.0", "id": promptID,
				"result": map[string]any{"stopReason": "end_turn"},
			})
		case "":
			switch string(m.ID) {
			case "500":
				emit(map[string]any{
					"jsonrpc": "2.0", "method": "session/update",
					"params": map[string]any{
						"sessionId": sessionID,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "c1",
							"status":        "completed",
						},
					},
				})
				emit(map[string]any{
					"jsonrpc": "2.0", "id": promptID,
					"result": map[string]any{"stopReason": "end_turn"},
				})
			case "600":
				emit(map[string]any{
					"jsonrpc": "2.0", "method": "session/update",
					"params": map[string]any{
						"sessionId": sessionID,
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"messageId":     "m2",
							"content":       map[string]string{"type": "text", "text": "elicit_res=" + string(m.Result)},
						},
					},
				})
				emit(map[string]any{
					"jsonrpc": "2.0", "id": promptID,
					"result": map[string]any{"stopReason": "end_turn"},
				})
			case "700":
				emit(map[string]any{
					"jsonrpc": "2.0", "method": "session/update",
					"params": map[string]any{
						"sessionId": sessionID,
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"messageId":     "m3",
							"content":       map[string]string{"type": "text", "text": "choice_res=" + string(m.Result)},
						},
					},
				})
				emit(map[string]any{
					"jsonrpc": "2.0", "id": promptID,
					"result": map[string]any{"stopReason": "end_turn"},
				})
			}
		}
	}
}

func TestACPPresetAntigravity(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	t.Setenv("EZH_TEST_BINARY", os.Args[0])
	bin := t.TempDir()
	script := filepath.Join(bin, "agy")
	body := "#!/bin/sh\nexec \"$EZH_TEST_BINARY\" -test.run=TestACPServerHelperProcess\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	_, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()

	info, err := s.startACPAgent([]string{"antigravity"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Command) != 2 || info.Command[0] != "agy" || info.Command[1] != "acp" {
		t.Fatalf("preset command = %v", info.Command)
	}
	if info.Kind != "acp" || !info.Running {
		t.Fatalf("preset info = %+v", info)
	}
	if err := s.closeACPAgent(info.ID); err != nil {
		t.Fatal(err)
	}
}

func TestACPAbsoluteCommandUsesBaseNameInTitle(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	t.Setenv("EZH_TEST_BINARY", os.Args[0])
	dir := t.TempDir()
	script := filepath.Join(dir, "demo")
	body := "#!/bin/sh\nexec \"$EZH_TEST_BINARY\" -test.run=TestACPServerHelperProcess\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}

	_, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()

	info, err := s.startACPAgent([]string{script, "acp"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != "demo-acp-1" {
		t.Fatalf("agent ID = %q, want demo-acp-1", info.ID)
	}
	a := s.acpAgent(info.ID)
	if a == nil {
		t.Fatalf("agent %s not registered", info.ID)
	}
	a.mu.Lock()
	title := a.title
	lines := append([]string(nil), a.lines...)
	a.mu.Unlock()
	if title != "demo acp [demo-acp-1]" {
		t.Fatalf("chat title = %q, want %q", title, "demo acp [demo-acp-1]")
	}
	connected := false
	for _, line := range lines {
		if line == "connected to demo acp" {
			connected = true
			break
		}
	}
	if !connected {
		t.Fatalf("transcript has no base-name connected line: %q", lines)
	}
	if err := s.closeACPAgent(info.ID); err != nil {
		t.Fatal(err)
	}
}

func TestACPClientVersion(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	t.Setenv("EZH_TEST_ACP_VERSION", "9.9.9")
	_, s, _, cleanup := newTestSessionWith(t, "package main\n", func(o *Options) {
		o.Version = "9.9.9"
	})
	defer cleanup()

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.closeACPAgent(info.ID); err != nil {
		t.Fatal(err)
	}
}

func TestACPAuthHint(t *testing.T) {
	if got := acpAuthHint([]string{"agy", "acp"}); !strings.Contains(got, "agy acp --login") {
		t.Fatalf("Antigravity hint = %q", got)
	}
	if got := acpAuthHint([]string{"kimi", "acp"}); !strings.Contains(got, "authenticate the agent outside ezh") {
		t.Fatalf("generic hint = %q", got)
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
	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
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

func TestACPClearPromptClearsTranscript(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	_, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	a := s.acpAgent(info.ID)
	a.prompt("first message")
	if len(a.lines) == 0 {
		t.Fatal("first prompt produced no transcript")
	}
	oldSession := a.cli.SessionID()
	a.prompt(" /clear ")
	if got := a.cli.SessionID(); got == oldSession || got != "s2" {
		t.Fatalf("/clear session = %q, want a new session after %q", got, oldSession)
	}
	a.mu.Lock()
	if len(a.lines) != 0 {
		t.Fatalf("/clear left old transcript lines: %q", a.lines)
	}
	a.mu.Unlock()
	a.prompt("second message")
	if got := a.cli.SessionID(); got != "s2" {
		t.Fatalf("prompt after clear changed session to %q", got)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	found := false
	for _, line := range a.lines {
		if line == "you: second message" {
			found = true
		}
		if strings.HasPrefix(line, "connected to") || line == "you: first message" || strings.Contains(line, "/clear") {
			t.Fatalf("new chat contains old transcript lines: %q", a.lines)
		}
	}
	if !found {
		t.Fatalf("prompt after clear was not accepted: %q", a.lines)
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

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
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

func TestACPAutoPermissionSkipsApprovalWindow(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSessionWith(t, "package main\n", func(o *Options) {
		o.Agents.ACP.Permissions = config.ACPAuto
	})
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 100, 20, "")

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "permissions: auto")

	for _, k := range []string{"p", "e", "r", "m", "i", "s", "s", "i", "o", "n", "<CR>"} {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: k})
	}
	waitForFrame(t, frames, "auto-approved: edit main.go")
	waitForACPLine(t, s, info.ID, "tool: c1 completed")
	if pending := s.pendingApprovals(); len(pending) != 0 {
		t.Fatalf("auto mode queued approvals: %+v", pending)
	}

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: info.ID})
}

func TestACPSemiPermissionAsksForEdits(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSessionWith(t, "package main\n", func(o *Options) {
		o.Agents.ACP.Permissions = config.ACPSemi
	})
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 100, 20, "")

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "permissions: semi")

	for _, k := range []string{"p", "e", "r", "m", "i", "s", "s", "i", "o", "n", " ", "r", "e", "a", "d", "<CR>"} {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: k})
	}
	waitForFrame(t, frames, "auto-approved: read main.go")
	waitForACPLine(t, s, info.ID, "tool: c1 completed")

	for _, k := range []string{"p", "e", "r", "m", "i", "s", "s", "i", "o", "n", "<CR>"} {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: k})
	}
	waitForApprovals(t, s, 1)
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "y"})
	waitForACPLineCount(t, s, info.ID, "tool: c1 completed", 2)

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: info.ID})
}

// waitForACPLine polls the server-side ACP transcript. Completion updates can
// arrive between frames, so tests should not depend on one particular frame.
func waitForACPLine(t *testing.T, s *Session, id, want string) {
	t.Helper()
	waitForACPLineCount(t, s, id, want, 1)
}

func waitForACPLineCount(t *testing.T, s *Session, id, want string, count int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		a := s.acpAgent(id)
		if a != nil {
			found := 0
			a.mu.Lock()
			for _, line := range a.lines {
				if strings.Contains(line, want) {
					found++
				}
			}
			a.mu.Unlock()
			if found >= count {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("ACP transcript has %q fewer than %d times", want, count)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitForApprovals waits until the approval queue reaches want entries.
func waitForApprovals(t *testing.T, s *Session, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if pending := s.pendingApprovals(); len(pending) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("approvals = %+v, want %d", s.pendingApprovals(), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestACPPermissionModeSwitchAtRuntime(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 100, 20, "")

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "connected to")
	a := s.acpAgent(info.ID)
	if a == nil {
		t.Fatal("ACP agent is not running")
	}
	if got := a.permissionMode(); got != config.ACPAsk {
		t.Fatalf("initial mode = %q", got)
	}

	s.run(func(c *core.Core) {
		before, text, _ := c.BufferTextPath("")
		after, _ := c.EditAtPath("", before.Version, 0, 0, "// proposed\n", core.AuthorAgent)
		c.NoteAgentEdit(info.ID, before.Path, text, before.Version, after.Version)
		_, _ = c.OpenChangeset(info.ID)
	})
	callT[bool](t, cli, proto.MethodAgentPermissions, proto.AgentPermissionsParams{
		ID: info.ID, Permissions: config.ACPAuto,
	})
	s.run(func(c *core.Core) {
		if c.ChangesetPending(info.ID) {
			t.Error("auto mode left pending changesets")
		}
		if _, active := c.ActiveReview(); active {
			t.Error("auto mode left the changeset review open")
		}
	})
	if got := a.permissionMode(); got != config.ACPAuto {
		t.Fatalf("switched mode = %q", got)
	}
	list := callT[proto.AgentListResult](t, cli, proto.MethodAgentList, struct{}{})
	found := false
	for _, item := range list.Agents {
		if item.ID == info.ID && item.Permissions == config.ACPAuto {
			found = true
		}
	}
	if !found {
		t.Fatalf("agent list does not show the mode: %+v", list.Agents)
	}

	req := acp.PermissionRequest{}
	req.ToolCall.Kind = "edit"
	req.Options = []acp.PermissionOption{
		{OptionID: "once", Kind: "allow_once"},
		{OptionID: "always", Kind: "allow_always"},
		{OptionID: "no", Kind: "reject_once"},
	}
	if out := a.permission(req); out.OptionID != "always" {
		t.Fatalf("auto outcome = %+v", out)
	}

	callT[bool](t, cli, proto.MethodAgentPermissions, proto.AgentPermissionsParams{
		ID: info.ID, Permissions: config.ACPAsk,
	})
	outcome := make(chan acp.PermissionOutcome, 1)
	go func() { outcome <- a.permission(req) }()
	waitForApprovals(t, s, 1)
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "y"})
	select {
	case out := <-outcome:
		if out.OptionID != "once" {
			t.Fatalf("ask outcome = %+v", out)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("permission request was not answered")
	}

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: info.ID})
}

func TestACPDiffAutoSessionKeepsToolPermissions(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 110, 20, "")

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", config.ACPAsk, "")
	if err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "connected to")
	a := s.acpAgent(info.ID)
	if a == nil {
		t.Fatal("ACP agent is not running")
	}
	if !s.isSessionAutoAgent(info.ID) {
		t.Fatal("running ACP agent should support session-auto diff review")
	}

	read := callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
	// 1. Disk edit while ACP agent runs opens a diff with [Auto session] and `a auto`.
	if err := os.WriteFile(read.Buffer.Path, []byte("package main\n// one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "[Auto session]")

	// Pressing 'a' accepts the diff and disables diff review for this session
	// WITHOUT escalating ACP tool permissions to auto.
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "a"})
	waitForFrame(t, frames, "auto-accepting diffs for this session")
	if !s.agentAuto(info.ID) {
		t.Fatal("ACP agent diff auto was not enabled after pressing 'a'")
	}
	if got := s.externalReviewAgent(); got != "" {
		t.Fatalf("externalReviewAgent with diffAuto = %q, want empty", got)
	}
	if got := a.permissionMode(); got != config.ACPAsk {
		t.Fatalf("ACP permissionMode escalated to %q, want %q", got, config.ACPAsk)
	}

	// Incoming ACP tool permission request must STILL ask for approval.
	req := acp.PermissionRequest{}
	req.ToolCall.Kind = "execute"
	req.ToolCall.Title = "rm -rf /tmp/demo"
	req.Options = []acp.PermissionOption{
		{OptionID: "once", Kind: "allow_once"},
		{OptionID: "no", Kind: "reject_once"},
	}
	outcome := make(chan acp.PermissionOutcome, 1)
	go func() { outcome <- a.permission(req) }()
	waitForApprovals(t, s, 1)
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "y"})
	select {
	case out := <-outcome:
		if out.OptionID != "once" {
			t.Fatalf("permission outcome = %+v, want once", out)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ACP permission request was not answered")
	}

	// Subsequent disk edit reloads silently without opening a diff review.
	if err := os.WriteFile(read.Buffer.Path, []byte("package main\n// two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		updated := callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
		if updated.Text == "package main\n// two\n" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("second edit did not reload: %q", updated.Text)
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.run(func(c *core.Core) {
		if _, active := c.ActiveReview(); active {
			t.Fatal("second edit opened a diff review while diffAuto was active")
		}
	})

	// 2. Switching permissions back to ask restores diff review; clicking
	// [Auto session] re-enables diffAuto without changing permissionMode.
	callT[bool](t, cli, proto.MethodAgentPermissions, proto.AgentPermissionsParams{
		ID: info.ID, Permissions: config.ACPAsk,
	})
	if s.agentAuto(info.ID) {
		t.Fatal("agentAuto stayed true after :agent permissions ask")
	}
	if got := s.externalReviewAgent(); got != info.ID {
		t.Fatalf("externalReviewAgent after ask = %q, want %q", got, info.ID)
	}
	if err := os.WriteFile(read.Buffer.Path, []byte("package main\n// three\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "[Auto session]")

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: info.ID})
}

func TestACPPermissionAutoKeyFromApprovalWindow(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 100, 20, "")

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "connected to")
	a := s.acpAgent(info.ID)
	if a == nil {
		t.Fatal("ACP agent is not running")
	}

	req := acp.PermissionRequest{}
	req.ToolCall.Kind = "edit"
	req.Options = []acp.PermissionOption{
		{OptionID: "once", Kind: "allow_once"},
		{OptionID: "always", Kind: "allow_always"},
		{OptionID: "no", Kind: "reject_once"},
	}
	outcome := make(chan acp.PermissionOutcome, 1)
	go func() { outcome <- a.permission(req) }()
	waitForApprovals(t, s, 1)
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "a"})
	select {
	case out := <-outcome:
		if out.OptionID != "once" {
			t.Fatalf("allowed outcome = %+v", out)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("permission request was not answered")
	}
	if got := a.permissionMode(); got != config.ACPAuto {
		t.Fatalf("mode after the a key = %q", got)
	}
	if out := a.permission(req); out.OptionID != "always" {
		t.Fatalf("next request was not auto-approved: %+v", out)
	}
	if pending := s.pendingApprovals(); len(pending) != 0 {
		t.Fatalf("auto mode queued approvals: %+v", pending)
	}

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: info.ID})
}

func TestACPPermissionModeOptions(t *testing.T) {
	p := acp.PermissionRequest{}
	p.ToolCall.Kind = "edit"
	p.Options = []acp.PermissionOption{
		{OptionID: "once", Kind: "allow_once"},
		{OptionID: "always", Kind: "allow_always"},
		{OptionID: "no", Kind: "reject_once"},
	}
	if got, ok := autoPermissionOption(config.ACPAuto, config.ACPAgents{}, p); !ok || got != "always" {
		t.Fatalf("auto option = %q, ok=%v", got, ok)
	}
	p.ToolCall.Kind = "read"
	if got, ok := autoPermissionOption(config.ACPSemi, config.ACPAgents{}, p); !ok || got != "once" {
		t.Fatalf("semi read option = %q, ok=%v", got, ok)
	}
	p.ToolCall.Kind = "execute"
	if _, ok := autoPermissionOption(config.ACPSemi, config.ACPAgents{}, p); ok {
		t.Fatal("semi mode auto-approved execute")
	}
	if _, ok := autoPermissionOption(config.ACPAsk, config.ACPAgents{}, p); ok {
		t.Fatal("ask mode auto-approved a tool call")
	}
}

func startACPTestAgent(t *testing.T, s *Session) *acpAgent {
	t.Helper()
	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	a := s.acpAgent(info.ID)
	if a == nil {
		t.Fatal("ACP agent is not running")
	}
	return a
}

func TestACPPermissionAllowAlwaysChoice(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 110, 24, "")

	a := startACPTestAgent(t, s)
	waitForFrame(t, frames, "connected to")

	req := acp.PermissionRequest{}
	req.ToolCall.Kind = "edit"
	req.ToolCall.Title = "edit main.go"
	req.Options = []acp.PermissionOption{
		{OptionID: "once", Kind: "allow_once"},
		{OptionID: "always", Kind: "allow_always"},
		{OptionID: "no", Kind: "reject_once"},
		{OptionID: "ban", Kind: "reject_always"},
	}
	outcome := make(chan acp.PermissionOutcome, 1)
	go func() { outcome <- a.permission(req) }()
	waitForApprovals(t, s, 1)
	// The approvals window lists every standard option of the request.
	waitForFrameAll(t, frames, "Allow always", "Reject always")
	if pending := s.pendingApprovals(); len(pending) != 1 || len(pending[0].Options) != 4 {
		t.Fatalf("queued approvals = %+v", pending)
	}

	// Digit 2 answers with the allow_always option and journals it distinctly.
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "2"})
	select {
	case out := <-outcome:
		if out.Outcome != "selected" || out.OptionID != "always" {
			t.Fatalf("allow_always outcome = %+v", out)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("permission request was not answered")
	}
	journal, err := s.journal.Read(a.id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(journal, "[allowed-always]") {
		t.Fatalf("journal missing allowed-always:\n%s", journal)
	}

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: a.id})
}

func TestACPPermissionRejectAlwaysAndOnceFallback(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 110, 24, "")

	a := startACPTestAgent(t, s)
	waitForFrame(t, frames, "connected to")

	req := acp.PermissionRequest{}
	req.ToolCall.Kind = "edit"
	req.ToolCall.Title = "edit main.go"
	req.Options = []acp.PermissionOption{
		{OptionID: "once", Kind: "allow_once"},
		{OptionID: "always", Kind: "allow_always"},
		{OptionID: "no", Kind: "reject_once"},
		{OptionID: "ban", Kind: "reject_always"},
	}

	answer := func(key, wantOption, wantResult string) {
		t.Helper()
		outcome := make(chan acp.PermissionOutcome, 1)
		go func() { outcome <- a.permission(req) }()
		waitForApprovals(t, s, 1)
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: key})
		select {
		case out := <-outcome:
			if out.Outcome != "selected" || out.OptionID != wantOption {
				t.Fatalf("key %q outcome = %+v, want option %q", key, out, wantOption)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("permission request was not answered by %q", key)
		}
		journal, err := s.journal.Read(a.id)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(journal, "["+wantResult+"]") {
			t.Fatalf("journal missing %s:\n%s", wantResult, journal)
		}
	}

	// reject_always is selectable and recorded distinctly.
	answer("4", "ban", "rejected-always")
	// Plain keys keep their binary meaning on the extended prompt: y falls
	// back to allow_once, n/Esc reject with reject_once.
	answer("y", "once", "allowed")
	answer("<Esc>", "no", "rejected")

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: a.id})
}

func TestACPPermissionBinaryPromptStaysCompact(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 110, 24, "")

	a := startACPTestAgent(t, s)
	waitForFrame(t, frames, "connected to")

	// A request without *_always options keeps the binary prompt: no choices
	// are queued and y still picks allow_once.
	req := acp.PermissionRequest{}
	req.ToolCall.Kind = "read"
	req.ToolCall.Title = "read main.go"
	req.Options = []acp.PermissionOption{
		{OptionID: "once", Kind: "allow_once"},
		{OptionID: "no", Kind: "reject_once"},
	}
	outcome := make(chan acp.PermissionOutcome, 1)
	go func() { outcome <- a.permission(req) }()
	waitForApprovals(t, s, 1)
	if pending := s.pendingApprovals(); len(pending) != 1 || len(pending[0].Options) != 0 {
		t.Fatalf("binary request queued choices: %+v", pending)
	}
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "y"})
	select {
	case out := <-outcome:
		if out.Outcome != "selected" || out.OptionID != "once" {
			t.Fatalf("binary outcome = %+v", out)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("permission request was not answered")
	}
	journal, err := s.journal.Read(a.id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(journal, "[allowed]") || strings.Contains(journal, "[allowed-always]") {
		t.Fatalf("journal result mismatch:\n%s", journal)
	}

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: a.id})
}

func TestACPPermissionEscWithoutRejectOptionCancels(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 110, 24, "")

	a := startACPTestAgent(t, s)
	waitForFrame(t, frames, "connected to")

	// With no reject option at all, Esc cannot pick one and the request ends
	// with the cancelled outcome instead of a fabricated selection.
	req := acp.PermissionRequest{}
	req.ToolCall.Kind = "edit"
	req.ToolCall.Title = "edit main.go"
	req.Options = []acp.PermissionOption{
		{OptionID: "once", Kind: "allow_once"},
		{OptionID: "always", Kind: "allow_always"},
	}
	outcome := make(chan acp.PermissionOutcome, 1)
	go func() { outcome <- a.permission(req) }()
	waitForApprovals(t, s, 1)
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<Esc>"})
	select {
	case out := <-outcome:
		if out.Outcome != "cancelled" {
			t.Fatalf("esc outcome = %+v, want cancelled", out)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("permission request was not answered")
	}

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: a.id})
}

func TestACPCtrlQXClosesTileWithoutCollapsedChip(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 100, 20, "")

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "connected to")

	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<C-q>"})
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "x"})

	deadline := time.Now().Add(3 * time.Second)
	for s.acpAgent(info.ID) != nil {
		if time.Now().After(deadline) {
			t.Fatal("Ctrl-q x did not stop the ACP agent")
		}
		time.Sleep(10 * time.Millisecond)
	}
	waitForFrame(t, frames, "agent "+info.ID+" closed")
	var (
		chatActive bool
		gridText   string
	)
	s.run(func(c *core.Core) {
		chatActive = c.ChatActive()
		var g ui.Grid
		c.Render(&g)
		var b strings.Builder
		y := g.H - 2
		for x := 0; x < g.W; x++ {
			b.WriteRune(g.At(x, y).Ch)
		}
		gridText = b.String()
	})
	if chatActive {
		t.Fatal("chat remained active after Ctrl-q x")
	}
	if strings.Contains(gridText, "▶") {
		t.Fatalf("collapsed chip remained in status bar after Ctrl-q x:\n%s", gridText)
	}
}

func waitForQuestions(t *testing.T, s *Session, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for len(s.pendingQuestions()) != want {
		if time.Now().After(deadline) {
			t.Fatalf("pending questions = %d, want %d", len(s.pendingQuestions()), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestACPElicitationFormInteractive(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 110, 24, "")

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", config.ACPAuto, "")
	if err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "connected to")

	for _, r := range "elicit" {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: string(r)})
	}
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})

	waitForQuestions(t, s, 1)
	waitForFrame(t, frames, "Configure release")

	// Q1 (target): move to 2nd option ("Production") and confirm -> advances to Q2.
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "j"})
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
	// Q2 (checks): toggle both options ("vet", "test") and confirm -> advances to Q3.
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "1"})
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "2"})
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
	// Q3 (note): paste text and submit.
	notify(t, cli, proto.MethodInputPasteText, proto.InputPasteText{Text: "ship it"})
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})

	waitForQuestions(t, s, 0)
	waitForFrame(t, frames, "elicit_res=")

	a := s.acpAgent(info.ID)
	a.mu.Lock()
	transcript := strings.Join(a.lines, "\n")
	a.mu.Unlock()
	if !strings.Contains(transcript, `"action":"accept"`) ||
		!strings.Contains(transcript, `"target":"prod"`) ||
		!strings.Contains(transcript, `"checks":["vet","test"]`) ||
		!strings.Contains(transcript, `"note":"ship it"`) {
		t.Fatalf("unexpected elicitation transcript:\n%s", transcript)
	}
	if !strings.Contains(transcript, "question: Configure release") || !strings.Contains(transcript, "answer: ") {
		t.Fatalf("transcript missing question/answer log:\n%s", transcript)
	}
	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: info.ID})
}

func TestACPElicitationCustomAnswer(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 110, 24, "")

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", config.ACPAuto, "")
	if err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "connected to")

	for _, r := range "elicit" {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: string(r)})
	}
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})

	waitForQuestions(t, s, 1)
	waitForFrame(t, frames, "Other (type custom answer)")

	// Q1 (target): pick option 3 ("Other"), enter custom target "canary", submit -> advances to Q2.
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "3"})
	notify(t, cli, proto.MethodInputPasteText, proto.InputPasteText{Text: "canary"})
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
	// Q2 (checks): check option 1 ("vet"), press 3 ("Other"), enter "smoke", submit -> advances to Q3.
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "1"})
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "3"})
	notify(t, cli, proto.MethodInputPasteText, proto.InputPasteText{Text: "smoke"})
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
	// Q3 (note): leave empty and submit.
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})

	waitForQuestions(t, s, 0)
	waitForFrame(t, frames, "elicit_res=")

	a := s.acpAgent(info.ID)
	a.mu.Lock()
	transcript := strings.Join(a.lines, "\n")
	a.mu.Unlock()
	if !strings.Contains(transcript, `"target":"canary"`) ||
		!strings.Contains(transcript, `"checks":["vet","smoke"]`) {
		t.Fatalf("unexpected custom elicitation transcript:\n%s", transcript)
	}
	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: info.ID})
}

func TestACPChoicePermissionCustomFollowUp(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 110, 24, "")

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", config.ACPAuto, "")
	if err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "connected to")

	for _, r := range "choice" {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: string(r)})
	}
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})

	waitForQuestions(t, s, 1)
	waitForFrame(t, frames, "Other (type custom answer)")

	// Pick option 4 ("Other"), type custom response and submit.
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "4"})
	notify(t, cli, proto.MethodInputPasteText, proto.InputPasteText{Text: "use duckdb"})
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})

	waitForQuestions(t, s, 0)
	// Permission returns cancelled and the custom text is sent as a follow-up prompt.
	waitForFrame(t, frames, "you: use duckdb")

	a := s.acpAgent(info.ID)
	a.mu.Lock()
	transcript := strings.Join(a.lines, "\n")
	a.mu.Unlock()
	if !strings.Contains(transcript, `"outcome":"cancelled"`) || !strings.Contains(transcript, "you: use duckdb") {
		t.Fatalf("unexpected choice custom follow-up transcript:\n%s", transcript)
	}
	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: info.ID})
}

func TestACPChoicePermissionInteractiveInAutoMode(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 110, 24, "")

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", config.ACPAuto, "")
	if err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "connected to")

	for _, r := range "choice" {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: string(r)})
	}
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})

	// Even in auto permission mode, a multi-choice permission must ask the human.
	waitForQuestions(t, s, 1)
	waitForFrame(t, frames, "Choose database")

	// Find Postgres row on screen and click it with the mouse.
	var clickX, clickY int
	deadline := time.Now().Add(3 * time.Second)
	for {
		var found bool
		s.run(func(c *core.Core) {
			var g ui.Grid
			c.Render(&g)
			for y := 0; y < g.H; y++ {
				var b strings.Builder
				for x := 0; x < g.W; x++ {
					b.WriteRune(g.At(x, y).Ch)
				}
				if col := strings.Index(b.String(), "Postgres"); col >= 0 {
					clickX, clickY = col, y
					found = true
					return
				}
			}
		})
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Postgres option not rendered")
		}
		time.Sleep(10 * time.Millisecond)
	}
	notify(t, cli, proto.MethodInputMouse, proto.InputMouse{X: clickX, Y: clickY, Action: "press"})

	waitForQuestions(t, s, 0)
	waitForFrame(t, frames, "choice_res=")

	a := s.acpAgent(info.ID)
	a.mu.Lock()
	transcript := strings.Join(a.lines, "\n")
	a.mu.Unlock()
	if !strings.Contains(transcript, `"optionId":"postgres"`) {
		t.Fatalf("unexpected choice result in transcript:\n%s", transcript)
	}
	if !strings.Contains(transcript, "answer: Postgres") {
		t.Fatalf("missing answer line in transcript:\n%s", transcript)
	}
	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: info.ID})
}

func TestACPElicitationCancelOnEsc(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 110, 24, "")

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", config.ACPAsk, "")
	if err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "connected to")

	for _, r := range "elicit" {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: string(r)})
	}
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})

	waitForQuestions(t, s, 1)
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<Esc>"})

	waitForQuestions(t, s, 0)
	waitForFrame(t, frames, "elicit_res=")

	a := s.acpAgent(info.ID)
	a.mu.Lock()
	transcript := strings.Join(a.lines, "\n")
	a.mu.Unlock()
	if !strings.Contains(transcript, `"action":"cancel"`) {
		t.Fatalf("expected cancel response in transcript:\n%s", transcript)
	}
	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: info.ID})
}

func TestACPCompactAndCompressForwardingAndAlias(t *testing.T) {
	cases := []struct {
		name       string
		advertised string
		input      string
		wantSent   string
	}{
		{name: "compress_maps_to_compact", advertised: "compact,help", input: "/compress focus auth", wantSent: "/compact focus auth"},
		{name: "compact_maps_to_compress", advertised: "compress,help", input: "/compact", wantSent: "/compress"},
		{name: "verbatim_without_advertised", advertised: "", input: "/compress keep tests", wantSent: "/compress keep tests"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GO_WANT_SERVER_ACP", "1")
			t.Setenv("EZH_TEST_ACP_COMMANDS", tc.advertised)
			_, s, _, cleanup := newTestSession(t, "package main\n")
			defer cleanup()

			info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
			if err != nil {
				t.Fatal(err)
			}
			a := s.acpAgent(info.ID)
			if tc.advertised != "" {
				deadline := time.Now().Add(2 * time.Second)
				for {
					a.mu.Lock()
					n := len(a.availableCommands)
					a.mu.Unlock()
					if n > 0 {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("timed out waiting for available_commands_update")
					}
					time.Sleep(10 * time.Millisecond)
				}
			}

			a.prompt(tc.input)
			a.mu.Lock()
			transcript := strings.Join(a.lines, "\n")
			compactions := a.usage.compactions
			used := a.usage.contextUsed
			a.mu.Unlock()
			if !strings.Contains(transcript, "received:"+tc.wantSent) {
				t.Fatalf("transcript did not receive %q:\n%s", tc.wantSent, transcript)
			}
			if !strings.Contains(transcript, "— compacted") {
				t.Fatalf("transcript missing compacted marker:\n%s", transcript)
			}
			if compactions != 1 || used != 18000 {
				t.Fatalf("usage after compact: compactions=%d used=%d", compactions, used)
			}
		})
	}
}

func TestACPUsageDoesNotBlockDuringTaskOrCompact(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	t.Setenv("EZH_TEST_ACP_COMMANDS", "compact,help")
	t.Setenv("EZH_TEST_ACP_SLOW_COMPACT", "1")

	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 110, 26, "")

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "connected to")
	a := s.acpAgent(info.ID)

	sendKeys := func(text string) {
		for _, r := range text {
			notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: string(r)})
		}
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
	}

	// 1. Start a slow agent task, then immediately query /usage while it is still busy.
	sendKeys("slowtask")
	deadline := time.Now().Add(2 * time.Second)
	for {
		a.mu.Lock()
		ready := a.busy && a.usage.hasContext
		a.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("slowtask did not become busy with usage_update")
		}
		time.Sleep(10 * time.Millisecond)
	}

	sendKeys("/usage")
	waitForFrame(t, frames, "80,000 / 200,000")
	// Verify slowtask is STILL running when /usage already answered (proves non-blocking!).
	a.mu.Lock()
	stillBusyDuringTask := a.busy
	transcript1 := strings.Join(a.lines, "\n")
	a.mu.Unlock()
	if !stillBusyDuringTask {
		t.Fatal("expected /usage to respond while slowtask was still busy")
	}
	if !strings.Contains(transcript1, "usage: working") {
		t.Fatalf("missing working status in /usage:\n%s", transcript1)
	}

	// Wait for slowtask to finish.
	waitForFrame(t, frames, "slowtask done")
	deadline = time.Now().Add(2 * time.Second)
	for {
		a.mu.Lock()
		busy := a.busy
		a.mu.Unlock()
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("slowtask did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 2. Start slow /compress (mapped to /compact), and query /usage while compacting.
	sendKeys("/compress")
	deadline = time.Now().Add(2 * time.Second)
	for {
		a.mu.Lock()
		compacting := a.busy && a.usage.activeTask == "compacting" && a.usage.contextUsed == 53000
		a.mu.Unlock()
		if compacting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("/compress did not enter compacting state")
		}
		time.Sleep(10 * time.Millisecond)
	}

	sendKeys("/usage")
	waitForFrame(t, frames, "53,000 / 200,000")
	a.mu.Lock()
	stillCompacting := a.busy
	transcript2 := strings.Join(a.lines, "\n")
	a.mu.Unlock()
	if !stillCompacting {
		t.Fatal("expected /usage to respond while /compact was still running")
	}
	if !strings.Contains(transcript2, "usage: compacting") {
		t.Fatalf("missing compacting status in /usage:\n%s", transcript2)
	}

	// 3. Wait for compact to complete, then check updated post-compaction /usage.
	waitForFrame(t, frames, "— compacted")
	sendKeys("/usage")
	waitForFrame(t, frames, "18,000 / 200,000")
	a.mu.Lock()
	transcript3 := strings.Join(a.lines, "\n")
	a.mu.Unlock()
	if !strings.Contains(transcript3, "1 compact") {
		t.Fatalf("post-compaction /usage missing compaction count:\n%s", transcript3)
	}

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: info.ID})
}

func TestACPPromptResetsMessageKeyAndSupportsReplyNewline(t *testing.T) {
	_, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	a := &acpAgent{
		s:            s,
		id:           "corp-acp-1",
		replyNewline: true,
		messageKey:   "agent:",
		lines:        []string{"you: first", "agent: one", "— end_turn"},
	}

	// Simulate starting a second turn when the agent reuses/omits messageId.
	a.mu.Lock()
	a.messageKey = ""
	a.lines = append(a.lines, "you: second")
	if a.replyNewline {
		a.lines = append(a.lines, "")
	}
	a.mu.Unlock()

	a.chunk("agent:", "agent: ", "two")

	a.mu.Lock()
	got := append([]string(nil), a.lines...)
	a.mu.Unlock()

	want := []string{"you: first", "agent: one", "— end_turn", "you: second", "", "agent: two"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("lines =\n%q\nwant\n%q", got, want)
	}
}

// sendACPKeys types text into the chat composer and presses Enter.
func sendACPKeys(t *testing.T, cli *rpc.Client, text string) {
	t.Helper()
	for _, r := range text {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: string(r)})
	}
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
}

// waitACPBusy waits until the agent reports a running turn.
func waitACPBusy(t *testing.T, a *acpAgent) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		a.mu.Lock()
		busy := a.busy
		a.mu.Unlock()
		if busy {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("ACP agent did not become busy")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitACPQueueLen waits until the follow-up queue holds want messages.
func waitACPQueueLen(t *testing.T, a *acpAgent, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		a.mu.Lock()
		n := len(a.queue)
		a.mu.Unlock()
		if n == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("queue length = %d, want %d", n, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// acpLineIndex returns the first transcript line containing want, or -1.
func acpLineIndex(lines []string, want string) int {
	for i, line := range lines {
		if strings.Contains(line, want) {
			return i
		}
	}
	return -1
}

func startQueueTestAgent(t *testing.T) (*Session, *rpc.Client, *acpAgent) {
	t.Helper()
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	t.Cleanup(cleanup)
	cli := dialSession(t, opt.Paths, opt.Name)
	t.Cleanup(func() { cli.Close() })
	initialize(t, cli)
	attachTUI(t, cli, 110, 26, "")
	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	a := s.acpAgent(info.ID)
	if a == nil {
		t.Fatal("ACP agent is not running")
	}
	return s, cli, a
}

// TestACPFollowUpQueueDispatchesAfterTurn covers the default follow-up
// queue: submissions while busy wait and go out as the next prompts in FIFO
// order once the active turn finishes.
func TestACPFollowUpQueueDispatchesAfterTurn(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	s, cli, a := startQueueTestAgent(t)

	sendACPKeys(t, cli, "slowtask")
	waitACPBusy(t, a)
	sendACPKeys(t, cli, "reply:first")
	sendACPKeys(t, cli, "reply:second")
	waitACPQueueLen(t, a, 2)
	waitForACPLine(t, s, a.id, "you (queued): reply:first")
	waitForACPLine(t, s, a.id, "you (queued): reply:second")

	// The active turn still finishes on its own, then both follow-ups are
	// dispatched automatically, in order.
	waitForACPLine(t, s, a.id, "agent: slowtask done")
	waitForACPLine(t, s, a.id, "agent: reply:first")
	waitForACPLine(t, s, a.id, "agent: reply:second")
	waitACPQueueLen(t, a, 0)

	a.mu.Lock()
	lines := append([]string(nil), a.lines...)
	a.mu.Unlock()
	if i, j := acpLineIndex(lines, "agent: reply:first"), acpLineIndex(lines, "agent: reply:second"); i < 0 || j < 0 || i > j {
		t.Fatalf("follow-ups dispatched out of order:\n%s", strings.Join(lines, "\n"))
	}
}

// TestACPQueueClearKeepsActiveTurn covers /queue clear: queued follow-ups
// are dropped without touching the running turn.
func TestACPQueueClearKeepsActiveTurn(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	s, cli, a := startQueueTestAgent(t)

	sendACPKeys(t, cli, "slowtask")
	waitACPBusy(t, a)
	sendACPKeys(t, cli, "reply:first")
	sendACPKeys(t, cli, "reply:second")
	waitACPQueueLen(t, a, 2)

	sendACPKeys(t, cli, "/queue clear")
	waitForACPLine(t, s, a.id, "queue: cleared 2 message(s)")
	waitACPQueueLen(t, a, 0)

	// The active turn is untouched and still finishes; nothing queued is
	// dispatched afterwards.
	waitForACPLine(t, s, a.id, "agent: slowtask done")
	waitForACPLine(t, s, a.id, "— end_turn")
	a.mu.Lock()
	joined := strings.Join(a.lines, "\n")
	a.mu.Unlock()
	if strings.Contains(joined, "agent: reply:first") || strings.Contains(joined, "agent: reply:second") {
		t.Fatalf("cleared follow-up was still dispatched:\n%s", joined)
	}
}

// TestACPSteerCancelsActiveTurnAndRunsBeforeQueue covers /steer: the active
// turn is cancelled and the steering message is dispatched ahead of the
// queued follow-ups.
func TestACPSteerCancelsActiveTurnAndRunsBeforeQueue(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	s, cli, a := startQueueTestAgent(t)

	sendACPKeys(t, cli, "slowtask")
	waitACPBusy(t, a)
	sendACPKeys(t, cli, "reply:queued")
	waitACPQueueLen(t, a, 1)

	sendACPKeys(t, cli, "/steer reply:steered")
	waitForACPLine(t, s, a.id, "you (steer): reply:steered")
	// The cancel stops the active turn...
	waitForACPLine(t, s, a.id, "— cancelled")
	// ...and the steering message runs before the queued follow-up.
	waitForACPLine(t, s, a.id, "agent: reply:steered")
	waitForACPLine(t, s, a.id, "agent: reply:queued")
	waitACPQueueLen(t, a, 0)

	a.mu.Lock()
	lines := append([]string(nil), a.lines...)
	a.mu.Unlock()
	if i, j := acpLineIndex(lines, "agent: reply:steered"), acpLineIndex(lines, "agent: reply:queued"); i < 0 || j < 0 || i > j {
		t.Fatalf("steer did not run before the queued follow-up:\n%s", strings.Join(lines, "\n"))
	}
}

// TestACPQueueClearedOnAgentClose covers shutdown: closing the agent while
// messages are queued drains the queue without hanging.
func TestACPQueueClearedOnAgentClose(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	_, cli, a := startQueueTestAgent(t)

	sendACPKeys(t, cli, "slowtask")
	waitACPBusy(t, a)
	sendACPKeys(t, cli, "reply:first")
	waitACPQueueLen(t, a, 1)

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: a.id})
	deadline := time.Now().Add(5 * time.Second)
	for {
		a.mu.Lock()
		n, closed := len(a.queue), a.closed
		a.mu.Unlock()
		if n == 0 && closed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("agent close left %d queued message(s), closed=%v", n, closed)
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.mu.Lock()
	joined := strings.Join(a.lines, "\n")
	a.mu.Unlock()
	if strings.Contains(joined, "agent: reply:first") {
		t.Fatalf("queued message was dispatched during shutdown:\n%s", joined)
	}
}

// TestACPFollowUpCommandAndCancelClearsQueue checks explicit /followup
// queueing and verifies Ctrl-c clears queued follow-ups immediately.
func TestACPFollowUpCommandAndCancelClearsQueue(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	_, cli, a := startQueueTestAgent(t)

	sendACPKeys(t, cli, "slowtask")
	waitACPBusy(t, a)
	sendACPKeys(t, cli, "/followup reply:first")
	waitACPQueueLen(t, a, 1)
	sendACPKeys(t, cli, "reply:second")
	waitACPQueueLen(t, a, 2)

	// Cancel active turn: queued follow-ups must be cleared immediately.
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<C-c>"})
	waitACPQueueLen(t, a, 0)
	deadline := time.Now().Add(5 * time.Second)
	for {
		a.mu.Lock()
		busy := a.busy
		a.mu.Unlock()
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for cancelled turn to finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.mu.Lock()
	joined := strings.Join(a.lines, "\n")
	a.mu.Unlock()
	if strings.Contains(joined, "agent: reply:first") || strings.Contains(joined, "agent: reply:second") {
		t.Fatalf("queued messages should not have been dispatched after Ctrl-c:\n%s", joined)
	}
}
