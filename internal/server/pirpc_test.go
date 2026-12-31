package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/pirpc"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

// TestPiRPCServerHelperProcess is a fake Pi RPC agent used by server tests.
func TestPiRPCServerHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_SERVER_PIRPC") != "1" {
		return
	}
	reader := bufio.NewReaderSize(os.Stdin, 64<<10)
	var wmu sync.Mutex
	emit := func(v any) {
		data, err := json.Marshal(v)
		if err != nil {
			return
		}
		wmu.Lock()
		_, _ = os.Stdout.Write(append(data, '\n'))
		wmu.Unlock()
	}

	models := []pirpc.Model{
		{ID: "deepseek-flash", Name: "DeepSeek Flash", Provider: "deepseek", Reasoning: true, ContextWindow: 1000000},
		{ID: "claude-sonnet-4", Name: "Claude Sonnet 4", Provider: "anthropic", Reasoning: true, ContextWindow: 200000},
		{ID: "claude-haiku-4", Name: "Claude Haiku 4", Provider: "anthropic", Reasoning: false, ContextWindow: 200000},
	}
	current := models[0]
	thinking := "high"
	turns := 0
	var (
		mu        sync.Mutex
		abortCh   chan struct{}
		steered   []string
		followed  []string
		uiReplies = make(chan pirpc.ExtensionUIResponse, 8)
	)
	levelsFor := func(m pirpc.Model) []string {
		if !m.Reasoning {
			return []string{"off"}
		}
		if m.ID == "claude-sonnet-4" {
			return []string{"off", "low", "medium", "high"}
		}
		return []string{"off", "low", "high", "max"}
	}

	for {
		line, err := reader.ReadBytes('\n')
		trimmed := bytes.TrimRight(line, "\r\n")
		if len(bytes.TrimSpace(trimmed)) == 0 {
			if err != nil {
				os.Exit(0)
			}
			continue
		}
		var cmd map[string]any
		if json.Unmarshal(trimmed, &cmd) != nil {
			continue
		}
		cmdType, _ := cmd["type"].(string)
		id, _ := cmd["id"].(string)
		if cmdType == "extension_ui_response" {
			var resp pirpc.ExtensionUIResponse
			_ = json.Unmarshal(trimmed, &resp)
			select {
			case uiReplies <- resp:
			default:
			}
			continue
		}
		switch cmdType {
		case "get_state":
			mu.Lock()
			m := current
			th := thinking
			streaming := abortCh != nil
			mu.Unlock()
			emit(map[string]any{
				"id": id, "type": "response", "command": "get_state", "success": true,
				"data": pirpc.SessionState{
					Model:         &m,
					ThinkingLevel: th,
					IsStreaming:   streaming,
					SessionID:     "pi-server-sess-1",
				},
			})
		case "get_available_models":
			emit(map[string]any{
				"id": id, "type": "response", "command": "get_available_models", "success": true,
				"data": map[string]any{"models": models},
			})
		case "get_available_thinking_levels":
			mu.Lock()
			lvls := levelsFor(current)
			mu.Unlock()
			emit(map[string]any{
				"id": id, "type": "response", "command": "get_available_thinking_levels", "success": true,
				"data": map[string]any{"levels": lvls},
			})
		case "get_commands":
			emit(map[string]any{
				"id": id, "type": "response", "command": "get_commands", "success": true,
				"data": map[string]any{"commands": []pirpc.SlashCommand{
					{Name: "mcp", Description: "Manage MCP", Source: "extension"},
					{Name: "skill:go", Description: "Go skill", Source: "skill"},
				}},
			})
		case "get_session_stats":
			mu.Lock()
			t := turns
			cw := current.ContextWindow
			mu.Unlock()
			used := int64(25000)
			pct := float64(used) * 100 / float64(cw)
			emit(map[string]any{
				"id": id, "type": "response", "command": "get_session_stats", "success": true,
				"data": pirpc.SessionStats{
					SessionID:         "pi-server-sess-1",
					UserMessages:      t,
					AssistantMessages: t,
					Tokens:            pirpc.TokenStats{Input: 20000, Output: 5000, CacheRead: 4000, Total: 25000},
					Cost:              0.085,
					ContextUsage:      &pirpc.ContextUsage{Tokens: &used, ContextWindow: cw, Percent: &pct},
				},
			})
		case "set_model":
			provider, _ := cmd["provider"].(string)
			modelID, _ := cmd["modelId"].(string)
			var found *pirpc.Model
			for i := range models {
				if models[i].Provider == provider && models[i].ID == modelID {
					found = &models[i]
					break
				}
			}
			if found == nil {
				emit(map[string]any{"id": id, "type": "response", "command": "set_model", "success": false, "error": "model not found"})
				continue
			}
			mu.Lock()
			current = *found
			if !current.Reasoning {
				thinking = "off"
			} else if thinking == "max" && current.ID == "claude-sonnet-4" {
				thinking = "high"
			}
			updated := current
			mu.Unlock()
			emit(map[string]any{"id": id, "type": "response", "command": "set_model", "success": true, "data": updated})
		case "set_thinking_level":
			lvl, _ := cmd["level"].(string)
			mu.Lock()
			thinking = lvl
			mu.Unlock()
			emit(map[string]any{"id": id, "type": "response", "command": "set_thinking_level", "success": true})
			emit(map[string]any{"type": "thinking_level_changed", "level": lvl})
		case "new_session":
			mu.Lock()
			turns = 0
			mu.Unlock()
			emit(map[string]any{"id": id, "type": "response", "command": "new_session", "success": true, "data": map[string]any{"cancelled": false}})
		case "compact":
			inst, _ := cmd["customInstructions"].(string)
			emit(map[string]any{"type": "compaction_start", "reason": "manual"})
			res := pirpc.CompactionResult{
				Summary:              "summary " + inst,
				TokensBefore:         80000,
				EstimatedTokensAfter: 16000,
			}
			emit(map[string]any{"type": "compaction_end", "reason": "manual", "result": res, "aborted": false, "willRetry": false})
			emit(map[string]any{"id": id, "type": "response", "command": "compact", "success": true, "data": res})
		case "steer":
			msg, _ := cmd["message"].(string)
			mu.Lock()
			steered = append(steered, msg)
			mu.Unlock()
			emit(map[string]any{"id": id, "type": "response", "command": "steer", "success": true, "data": pirpc.PromptResult{Disposition: "queued"}})
		case "follow_up":
			msg, _ := cmd["message"].(string)
			mu.Lock()
			followed = append(followed, msg)
			mu.Unlock()
			emit(map[string]any{"id": id, "type": "response", "command": "follow_up", "success": true, "data": pirpc.PromptResult{Disposition: "queued"}})
		case "clear_queue":
			mu.Lock()
			st := append([]string(nil), steered...)
			fu := append([]string(nil), followed...)
			steered = nil
			followed = nil
			mu.Unlock()
			emit(map[string]any{"id": id, "type": "response", "command": "clear_queue", "success": true, "data": pirpc.ClearedQueue{Steering: st, FollowUp: fu}})
		case "abort":
			mu.Lock()
			ch := abortCh
			abortCh = nil
			mu.Unlock()
			if ch != nil {
				close(ch)
			}
			emit(map[string]any{"id": id, "type": "response", "command": "abort", "success": true})
		case "prompt":
			msg, _ := cmd["message"].(string)
			switch {
			case msg == "slow":
				ch := make(chan struct{})
				mu.Lock()
				abortCh = ch
				mu.Unlock()
				emit(map[string]any{"id": id, "type": "response", "command": "prompt", "success": true, "data": pirpc.PromptResult{Disposition: "started"}})
				emit(map[string]any{"type": "agent_start"})
				emit(map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant", "stopReason": "pending"}})
				emit(map[string]any{
					"type": "message_update",
					"assistantMessageEvent": map[string]any{
						"type": "text_delta", "contentIndex": 0, "delta": "working...",
					},
				})
				go func() {
					select {
					case <-ch:
						emit(map[string]any{"type": "agent_settled", "aborted": true})
					case <-time.After(10 * time.Second):
						mu.Lock()
						abortCh = nil
						turns++
						mu.Unlock()
						emit(map[string]any{"type": "agent_settled", "aborted": false})
					}
				}()
			case msg == "ui-dialogs":
				emit(map[string]any{"id": id, "type": "response", "command": "prompt", "success": true, "data": pirpc.PromptResult{Disposition: "started"}})
				emit(map[string]any{"type": "agent_start"})
				emit(map[string]any{
					"type": "extension_ui_request", "id": "u-notify", "method": "notify",
					"message": "Heads up from extension", "notifyType": "warning",
				})
				go func() {
					emit(map[string]any{
						"type": "extension_ui_request", "id": "u-sel", "method": "select",
						"title": "Pick mode", "options": []string{"Fast", "Safe"},
					})
					r1 := <-uiReplies
					sel := "cancel"
					if !r1.Cancelled && r1.Value != nil {
						sel = *r1.Value
					}
					emit(map[string]any{
						"type": "extension_ui_request", "id": "u-cfm", "method": "confirm",
						"title": "Proceed?", "message": "Confirm action",
					})
					r2 := <-uiReplies
					cfm := "cancel"
					if !r2.Cancelled && r2.Confirmed != nil {
						if *r2.Confirmed {
							cfm = "yes"
						} else {
							cfm = "no"
						}
					}
					emit(map[string]any{
						"type": "extension_ui_request", "id": "u-inp", "method": "input",
						"title": "Tag name", "placeholder": "v1.0",
					})
					r3 := <-uiReplies
					inp := "cancel"
					if !r3.Cancelled && r3.Value != nil {
						inp = *r3.Value
					}
					emit(map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant", "stopReason": "pending"}})
					emit(map[string]any{
						"type": "message_update",
						"assistantMessageEvent": map[string]any{
							"type": "text_delta", "contentIndex": 0,
							"delta": "ui=" + sel + "/" + cfm + "/" + inp,
						},
					})
					mu.Lock()
					turns++
					mu.Unlock()
					emit(map[string]any{"type": "agent_settled", "aborted": false})
				}()
			default:
				emit(map[string]any{"id": id, "type": "response", "command": "prompt", "success": true, "data": pirpc.PromptResult{Disposition: "started"}})
				emit(map[string]any{"type": "agent_start"})
				emit(map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant", "stopReason": "pending"}})
				emit(map[string]any{
					"type": "message_update",
					"assistantMessageEvent": map[string]any{
						"type": "thinking_delta", "contentIndex": 0, "delta": "checking files",
					},
				})
				emit(map[string]any{
					"type": "tool_execution_start", "toolCallId": "t1", "toolName": "read",
					"args": map[string]any{"path": "main.go"},
				})
				emit(map[string]any{
					"type": "tool_execution_end", "toolCallId": "t1", "toolName": "read",
					"result":  map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}},
					"isError": false, "durationMs": 42,
				})
				emit(map[string]any{
					"type": "tool_execution_start", "toolCallId": "t2", "toolName": "bash",
					"args": map[string]any{"command": "go test ./..."},
				})
				emit(map[string]any{
					"type": "tool_execution_end", "toolCallId": "t2", "toolName": "bash",
					"result":  map[string]any{"content": []map[string]any{{"type": "text", "text": "FAIL: boom\nmore"}}},
					"isError": true, "durationMs": 1200,
				})
				emit(map[string]any{
					"type": "message_update",
					"assistantMessageEvent": map[string]any{
						"type": "text_delta", "contentIndex": 1, "delta": "hello ",
					},
				})
				emit(map[string]any{
					"type": "message_update",
					"assistantMessageEvent": map[string]any{
						"type": "text_delta", "contentIndex": 1, "delta": msg,
					},
				})
				emit(map[string]any{
					"type": "message_end",
					"message": map[string]any{
						"role": "assistant", "stopReason": "stop",
						"usage": map[string]any{"input": 100, "output": 20, "totalTokens": 120, "cost": map[string]any{"total": 0.001}},
					},
				})
				mu.Lock()
				turns++
				mu.Unlock()
				emit(map[string]any{"type": "agent_settled", "aborted": false})
			}
		}
		if err != nil {
			os.Exit(0)
		}
	}
}

func waitRPCLine(t *testing.T, r *piRPCAgent, substr string) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		lines := append([]string(nil), r.lines...)
		r.mu.Unlock()
		for _, l := range lines {
			if strings.Contains(l, substr) {
				return lines
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.mu.Lock()
	lines := append([]string(nil), r.lines...)
	r.mu.Unlock()
	t.Fatalf("timed out waiting for line containing %q; lines=%q", substr, lines)
	return nil
}

func TestPiRPCPresetAndWireMethod(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_PIRPC", "1")
	t.Setenv("EZH_TEST_BINARY", os.Args[0])
	bin := t.TempDir()
	script := filepath.Join(bin, "pi")
	body := "#!/bin/sh\nexec \"$EZH_TEST_BINARY\" -test.run=TestPiRPCServerHelperProcess\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	started := callT[proto.AgentRunResult](t, cli, proto.MethodAgentRPC, proto.AgentRunParams{
		Command: []string{"pi", "--no-session"},
	})
	if started.Agent.Kind != "rpc" || !started.Agent.Running {
		t.Fatalf("started = %+v", started.Agent)
	}
	if strings.Join(started.Agent.Command, " ") != "pi --mode rpc --no-session" {
		t.Fatalf("command = %v", started.Agent.Command)
	}

	list := callT[proto.AgentListResult](t, cli, proto.MethodAgentList, struct{}{})
	if len(list.Agents) != 1 || list.Agents[0].ID != started.Agent.ID || list.Agents[0].Kind != "rpc" {
		t.Fatalf("list = %+v", list.Agents)
	}

	info := callT[proto.SessionInfo](t, cli, proto.MethodSessionInfo, struct{}{})
	if info.Agents != 1 {
		t.Fatalf("session.info agents = %d, want 1", info.Agents)
	}

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: started.Agent.ID})
	if s.rpcAgent(started.Agent.ID) != nil {
		t.Fatal("rpc agent still registered after close")
	}
}

func TestPiRPCStreamingCompactClearAndUsage(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_PIRPC", "1")
	_, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()

	info, err := s.startRPCAgent([]string{os.Args[0], "-test.run=TestPiRPCServerHelperProcess"}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	r := s.rpcAgent(info.ID)
	if r == nil {
		t.Fatal("rpc agent not found")
	}

	// Verify startup banner includes model and effort.
	waitRPCLine(t, r, "model: DeepSeek Flash (deepseek/deepseek-flash) · effort: high")

	// Regular prompt turn with thinking, tools (ok + failed), streaming text.
	s.handleChatRequest(core.ChatRequest{Kind: core.ChatPrompt, ID: info.ID, Text: "world"})
	lines := waitRPCLine(t, r, "— end_turn")
	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		"thinking: checking files",
		"tool: read main.go [running]",
		"tool: read completed (42ms)",
		"tool: bash go test ./... [running]",
		"tool: bash failed (1.2s)",
		"  FAIL: boom",
		"agent: hello world",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("transcript missing %q:\n%s", want, joined)
		}
	}

	// /usage reports model, context bar, cost, tokens, commands.
	s.handleChatRequest(core.ChatRequest{Kind: core.ChatUsage, ID: info.ID, Text: "/usage"})
	lines = waitRPCLine(t, r, "usage: idle")
	joined = strings.Join(lines, "\n")
	for _, want := range []string{
		"model: DeepSeek Flash (deepseek/deepseek-flash) (effort: high)",
		"context: 25,000 / 1,000,000 tokens (2.5%)",
		"cost: 0.0850 USD",
		"tokens: 25,000 total (in 20,000 · out 5,000 · cache 4,000)",
		"commands: /mcp, /skill:go",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("/usage missing %q:\n%s", want, joined)
		}
	}

	// /compact compacts and reports token reduction.
	s.handleChatRequest(core.ChatRequest{Kind: core.ChatPrompt, ID: info.ID, Text: "/compact focus on errors"})
	waitRPCLine(t, r, "— compacted (80,000 -> 16,000 tokens)")

	// /clear starts a new session and wipes transcript.
	s.handleChatRequest(core.ChatRequest{Kind: core.ChatPrompt, ID: info.ID, Text: "/clear"})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		n := len(r.lines)
		busy := r.busy
		r.mu.Unlock()
		if n == 0 && !busy {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.mu.Lock()
	if len(r.lines) != 0 {
		t.Fatalf("lines after /clear = %q, want empty", r.lines)
	}
	r.mu.Unlock()
}

func TestPiRPCModelAndEffortCommands(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_PIRPC", "1")
	_, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()

	info, err := s.startRPCAgent([]string{os.Args[0], "-test.run=TestPiRPCServerHelperProcess"}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	r := s.rpcAgent(info.ID)

	// Direct /model switch.
	s.handleChatRequest(core.ChatRequest{Kind: core.ChatConfig, ID: info.ID, Text: "/model sonnet"})
	waitRPCLine(t, r, "model: Claude Sonnet 4 (anthropic/claude-sonnet-4) · effort: high")

	// Direct /thinking alias for /effort.
	s.handleChatRequest(core.ChatRequest{Kind: core.ChatConfig, ID: info.ID, Text: "/thinking low"})
	waitRPCLine(t, r, "effort: low")

	// Interactive /model picker with multiple matches ("claude" matches Sonnet & Haiku).
	s.handleChatRequest(core.ChatRequest{Kind: core.ChatConfig, ID: info.ID, Text: "/model claude"})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(s.pendingQuestions()) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	qs := s.pendingQuestions()
	if len(qs) != 1 || qs[0].Question != `Select model matching "claude"` {
		t.Fatalf("pending questions = %+v", qs)
	}
	s.resolveQuestion(core.QuestionResult{
		ID: qs[0].ID, Answer: "anthropic/claude-haiku-4",
		Fields: []core.QuestionFieldAnswer{{Key: "model", Value: "anthropic/claude-haiku-4", Index: 1}},
	})
	waitRPCLine(t, r, "model: Claude Haiku 4 (anthropic/claude-haiku-4) · effort: off")

	// Non-reasoning model reports effort unsupported.
	s.handleChatRequest(core.ChatRequest{Kind: core.ChatConfig, ID: info.ID, Text: "/effort"})
	waitRPCLine(t, r, "effort: not supported by this model")
}

func TestPiRPCBusyUsageSteerAndCancel(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_PIRPC", "1")
	_, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()

	info, err := s.startRPCAgent([]string{os.Args[0], "-test.run=TestPiRPCServerHelperProcess"}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	r := s.rpcAgent(info.ID)

	// Start a slow turn.
	s.handleChatRequest(core.ChatRequest{Kind: core.ChatPrompt, ID: info.ID, Text: "slow"})
	waitRPCLine(t, r, "agent: working...")

	// /usage works live while busy.
	s.handleChatRequest(core.ChatRequest{Kind: core.ChatUsage, ID: info.ID, Text: "/usage"})
	waitRPCLine(t, r, "usage: working (")

	// /steer and /followup work while busy.
	s.handleChatRequest(core.ChatRequest{Kind: core.ChatPrompt, ID: info.ID, Text: "/steer change plan"})
	waitRPCLine(t, r, "you (steer): change plan")
	s.handleChatRequest(core.ChatRequest{Kind: core.ChatPrompt, ID: info.ID, Text: "/followup then test"})
	waitRPCLine(t, r, "you (follow-up): then test")

	// A plain prompt while busy is not queued for RPC agents (native pi
	// behavior stays); the core forwards busy submits, so the server answers
	// with a transcript hint instead of dropping silently.
	s.handleChatRequest(core.ChatRequest{Kind: core.ChatPrompt, ID: info.ID, Text: "plain while busy"})
	waitRPCLine(t, r, "agent is busy — message not sent")
	lines := waitRPCLine(t, r, "you (follow-up): then test")
	for _, line := range lines {
		if strings.Contains(line, "you: plain while busy") {
			t.Fatalf("plain busy prompt was sent to the agent:\n%s", strings.Join(lines, "\n"))
		}
	}

	// Ctrl-c cancels the turn via clear_queue + abort.
	s.handleChatRequest(core.ChatRequest{Kind: core.ChatCancel, ID: info.ID})
	waitRPCLine(t, r, "— aborted")
}

func TestPiRPCExtensionUIDialogsAndNotify(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_PIRPC", "1")
	_, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()

	info, err := s.startRPCAgent([]string{os.Args[0], "-test.run=TestPiRPCServerHelperProcess"}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	r := s.rpcAgent(info.ID)

	s.handleChatRequest(core.ChatRequest{Kind: core.ChatPrompt, ID: info.ID, Text: "ui-dialogs"})

	waitQuestion := func(wantTitle string) core.QuestionInfo {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if qs := s.pendingQuestions(); len(qs) > 0 && qs[0].Question == wantTitle {
				return qs[0]
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for question %q; got %+v", wantTitle, s.pendingQuestions())
		return core.QuestionInfo{}
	}

	// 1. select
	q1 := waitQuestion("Pick mode")
	s.resolveQuestion(core.QuestionResult{
		ID: q1.ID, Answer: "Safe",
		Fields: []core.QuestionFieldAnswer{{Key: "option", Value: "Safe", Index: 1}},
	})

	// 2. confirm
	q2 := waitQuestion("Proceed?")
	s.resolveQuestion(core.QuestionResult{
		ID: q2.ID, Answer: "Yes",
		Fields: []core.QuestionFieldAnswer{{Key: "confirm", Value: "Yes", Bool: true, Index: 0}},
	})

	// 3. input
	q3 := waitQuestion("Tag name")
	s.resolveQuestion(core.QuestionResult{
		ID: q3.ID, Answer: "v2.0",
		Fields: []core.QuestionFieldAnswer{{Key: "input", Value: "v2.0", Index: 0}},
	})

	lines := waitRPCLine(t, r, "— end_turn")
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "[warning] Heads up from extension") {
		t.Errorf("missing notify line:\n%s", joined)
	}
	if !strings.Contains(joined, "agent: ui=Safe/yes/v2.0") {
		t.Errorf("extension UI answers not round-tripped:\n%s", joined)
	}
}

func TestPiRPCPermissionsAskAndAuto(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_PIRPC", "1")
	_, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()

	info, err := s.startRPCAgent([]string{os.Args[0], "-test.run=TestPiRPCServerHelperProcess"}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.externalReviewAgent(); got != info.ID {
		t.Fatalf("externalReviewAgent = %q, want %q", got, info.ID)
	}
	if !s.isSessionAutoAgent(info.ID) {
		t.Fatal("RPC agent should support session-auto diff review")
	}
	if err := s.setAgentPermissions(info.ID, config.ACPSemi); err == nil {
		t.Fatal("RPC agent should reject semi permission mode")
	}
	if err := s.setAgentPermissions(info.ID, config.ACPAuto); err != nil {
		t.Fatalf("setAgentPermissions(auto): %v", err)
	}
	if got := s.externalReviewAgent(); got != "" {
		t.Fatalf("externalReviewAgent in auto mode = %q, want empty", got)
	}
	if err := s.setAgentPermissions(info.ID, config.ACPAsk); err != nil {
		t.Fatalf("setAgentPermissions(ask): %v", err)
	}
	if got := s.externalReviewAgent(); got != info.ID {
		t.Fatalf("externalReviewAgent back in ask mode = %q, want %q", got, info.ID)
	}
}

func TestRealPiServerBootstrap(t *testing.T) {
	if os.Getenv("EZH_PI_REAL") != "1" {
		t.Skip("set EZH_PI_REAL=1 to test the real pi CLI in server")
	}
	if _, err := exec.LookPath("pi"); err != nil {
		t.Skip("pi is not installed")
	}
	_, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()

	info, err := s.startRPCAgent([]string{"pi", "--no-session"}, "", "")
	if err != nil {
		t.Fatalf("startRPCAgent(pi): %v", err)
	}
	r := s.rpcAgent(info.ID)
	waitRPCLine(t, r, "connected to pi --mode rpc --no-session")
	s.handleChatRequest(core.ChatRequest{Kind: core.ChatUsage, ID: info.ID, Text: "/usage"})
	waitRPCLine(t, r, "usage: idle")
	if err := s.closeRPCAgent(info.ID); err != nil {
		t.Fatalf("closeRPCAgent: %v", err)
	}
}
