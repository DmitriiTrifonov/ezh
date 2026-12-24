package pirpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPiRPCHelperProcess(t *testing.T) {
	if os.Getenv("EZH_PIRPC_HELPER") != "1" {
		return
	}
	mode := os.Getenv("EZH_PIRPC_MODE")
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

	model := Model{
		ID: "sonnet-4", Name: "Claude Sonnet 4", Provider: "anthropic",
		Reasoning: true, ContextWindow: 200000, MaxTokens: 16384,
	}
	thinking := "medium"
	uiReplies := make(chan ExtensionUIResponse, 8)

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
		if uerr := json.Unmarshal(trimmed, &cmd); uerr != nil {
			emit(map[string]any{"type": "response", "command": "parse", "success": false, "error": uerr.Error()})
			continue
		}
		cmdType, _ := cmd["type"].(string)
		id, _ := cmd["id"].(string)
		if cmdType == "extension_ui_response" {
			var resp ExtensionUIResponse
			_ = json.Unmarshal(trimmed, &resp)
			select {
			case uiReplies <- resp:
			default:
			}
			continue
		}
		switch cmdType {
		case "get_state":
			emit(map[string]any{
				"id": id, "type": "response", "command": "get_state", "success": true,
				"data": SessionState{
					Model:         &model,
					ThinkingLevel: thinking,
					SessionID:     "pi-sess-1",
				},
			})
		case "get_available_models":
			emit(map[string]any{
				"id": id, "type": "response", "command": "get_available_models", "success": true,
				"data": map[string]any{"models": []Model{
					model,
					{ID: "opus-4", Name: "Claude Opus 4", Provider: "anthropic", Reasoning: true, ContextWindow: 200000},
				}},
			})
		case "get_available_thinking_levels":
			emit(map[string]any{
				"id": id, "type": "response", "command": "get_available_thinking_levels", "success": true,
				"data": map[string]any{"levels": []string{"off", "low", "medium", "high"}},
			})
		case "get_commands":
			emit(map[string]any{
				"id": id, "type": "response", "command": "get_commands", "success": true,
				"data": map[string]any{"commands": []SlashCommand{
					{Name: "mcp", Description: "Manage MCP", Source: "extension"},
					{Name: "skill:go", Description: "Go tips", Source: "skill"},
				}},
			})
		case "get_session_stats":
			toks := int64(12000)
			pct := 6.0
			emit(map[string]any{
				"id": id, "type": "response", "command": "get_session_stats", "success": true,
				"data": SessionStats{
					SessionID:         "pi-sess-1",
					UserMessages:      1,
					AssistantMessages: 1,
					Tokens:            TokenStats{Input: 10000, Output: 2000, Total: 12000},
					Cost:              0.12,
					ContextUsage:      &ContextUsage{Tokens: &toks, ContextWindow: 200000, Percent: &pct},
				},
			})
		case "set_model":
			provider, _ := cmd["provider"].(string)
			modelID, _ := cmd["modelId"].(string)
			if modelID == "invalid" {
				emit(map[string]any{"id": id, "type": "response", "command": "set_model", "success": false, "error": "Model not found"})
				continue
			}
			model = Model{ID: modelID, Name: "Model " + modelID, Provider: provider, Reasoning: true, ContextWindow: 200000}
			emit(map[string]any{"id": id, "type": "response", "command": "set_model", "success": true, "data": model})
		case "set_thinking_level":
			thinking, _ = cmd["level"].(string)
			emit(map[string]any{"id": id, "type": "response", "command": "set_thinking_level", "success": true})
			emit(map[string]any{"type": "thinking_level_changed", "level": thinking})
		case "new_session":
			emit(map[string]any{"id": id, "type": "response", "command": "new_session", "success": true, "data": map[string]any{"cancelled": false}})
		case "compact":
			emit(map[string]any{"type": "compaction_start", "reason": "manual"})
			res := CompactionResult{Summary: "Condensed", TokensBefore: 50000, EstimatedTokensAfter: 10000}
			emit(map[string]any{"type": "compaction_end", "reason": "manual", "result": res, "aborted": false, "willRetry": false})
			emit(map[string]any{"id": id, "type": "response", "command": "compact", "success": true, "data": res})
		case "clear_queue":
			emit(map[string]any{"id": id, "type": "response", "command": "clear_queue", "success": true, "data": ClearedQueue{Steering: []string{"s1"}}})
		case "abort":
			emit(map[string]any{"id": id, "type": "response", "command": "abort", "success": true})
			emit(map[string]any{"type": "agent_settled", "aborted": true})
		case "prompt":
			msg, _ := cmd["message"].(string)
			if mode == "ui-select" {
				emit(map[string]any{"id": id, "type": "response", "command": "prompt", "success": true, "data": PromptResult{Disposition: "started"}})
				emit(map[string]any{
					"type": "extension_ui_request", "id": "ui-1", "method": "select",
					"title": "Pick one", "options": []string{"Alpha", "Beta"},
				})
				go func() {
					reply := <-uiReplies
					chosen := "cancelled"
					if !reply.Cancelled && reply.Value != nil {
						chosen = *reply.Value
					}
					emit(map[string]any{
						"type": "message_update",
						"assistantMessageEvent": map[string]any{
							"type": "text_delta", "contentIndex": 0, "delta": "picked: " + chosen,
						},
					})
					emit(map[string]any{"type": "agent_settled", "aborted": false})
				}()
				continue
			}
			// Include U+2028 inside JSON to verify strict LF framing.
			emit(map[string]any{"id": id, "type": "response", "command": "prompt", "success": true, "data": PromptResult{Disposition: "started"}})
			emit(map[string]any{"type": "agent_start"})
			emit(map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant", "stopReason": "pending"}})
			emit(map[string]any{
				"type": "message_update",
				"assistantMessageEvent": map[string]any{
					"type": "thinking_delta", "contentIndex": 0, "delta": "pondering",
				},
			})
			emit(map[string]any{
				"type": "message_update",
				"assistantMessageEvent": map[string]any{
					"type": "text_delta", "contentIndex": 1, "delta": "echo\u2028" + msg,
				},
			})
			emit(map[string]any{
				"type": "tool_execution_start", "toolCallId": "tc-1", "toolName": "read",
				"args": map[string]any{"path": "main.go"},
			})
			emit(map[string]any{
				"type": "tool_execution_end", "toolCallId": "tc-1", "toolName": "read",
				"result":  map[string]any{"content": []map[string]any{{"type": "text", "text": "package main"}}},
				"isError": false, "durationMs": 12,
			})
			emit(map[string]any{"type": "agent_settled", "aborted": false})
		default:
			emit(map[string]any{"id": id, "type": "response", "command": cmdType, "success": false, "error": "unknown command " + cmdType})
		}
		if err != nil {
			os.Exit(0)
		}
	}
}

func startHelper(t *testing.T, mode string, opt Options) *Session {
	t.Helper()
	opt.Command = []string{os.Args[0], "-test.run=TestPiRPCHelperProcess"}
	opt.Env = append(opt.Env, "EZH_PIRPC_HELPER=1")
	if mode != "" {
		opt.Env = append(opt.Env, "EZH_PIRPC_MODE="+mode)
	}
	s, err := Start(opt)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestClientCoreCommandsAndEvents(t *testing.T) {
	var (
		mu      sync.Mutex
		events  []Event
		settled = make(chan Event, 1)
	)
	var logBuf bytes.Buffer
	s := startHelper(t, "", Options{
		Log:   &logBuf,
		Debug: true,
		OnEvent: func(ev Event) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
			if ev.Type == "agent_settled" {
				select {
				case settled <- ev:
				default:
				}
			}
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	state, err := s.GetState(ctx)
	if err != nil {
		t.Fatalf("GetState: %v", err)
	}
	if state.SessionID != "pi-sess-1" || state.Model == nil || state.Model.ID != "sonnet-4" || state.ThinkingLevel != "medium" {
		t.Fatalf("unexpected state: %+v", state)
	}

	models, err := s.GetAvailableModels(ctx)
	if err != nil || len(models) != 2 {
		t.Fatalf("GetAvailableModels = (%v, %v)", models, err)
	}
	levels, err := s.GetAvailableThinkingLevels(ctx)
	if err != nil || len(levels) != 4 {
		t.Fatalf("GetAvailableThinkingLevels = (%v, %v)", levels, err)
	}
	cmds, err := s.GetCommands(ctx)
	if err != nil || len(cmds) != 2 || cmds[1].Name != "skill:go" {
		t.Fatalf("GetCommands = (%v, %v)", cmds, err)
	}
	stats, err := s.GetSessionStats(ctx)
	if err != nil || stats.Tokens.Total != 12000 || stats.ContextUsage == nil || *stats.ContextUsage.Tokens != 12000 {
		t.Fatalf("GetSessionStats = (%+v, %v)", stats, err)
	}

	if _, err := s.SetModel(ctx, "anthropic", "invalid"); err == nil {
		t.Fatal("expected CommandError for invalid model")
	} else {
		var cerr *CommandError
		if !errors.As(err, &cerr) || cerr.Command != "set_model" {
			t.Fatalf("err = %T %v, want *CommandError", err, err)
		}
	}
	newModel, err := s.SetModel(ctx, "anthropic", "opus-4")
	if err != nil || newModel.ID != "opus-4" {
		t.Fatalf("SetModel = (%+v, %v)", newModel, err)
	}
	if err := s.SetThinkingLevel(ctx, "high"); err != nil {
		t.Fatalf("SetThinkingLevel: %v", err)
	}

	res, err := s.Prompt(ctx, "hello", "")
	if err != nil || res.Disposition != "started" {
		t.Fatalf("Prompt = (%+v, %v)", res, err)
	}
	select {
	case ev := <-settled:
		if ev.Aborted {
			t.Fatal("expected non-aborted settle")
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for agent_settled")
	}

	mu.Lock()
	var sawText, sawTool bool
	for _, ev := range events {
		if ev.Type == "message_update" && ev.AssistantMessageEvent != nil && ev.AssistantMessageEvent.Type == "text_delta" {
			if ev.AssistantMessageEvent.Delta == "echo\u2028hello" {
				sawText = true
			}
		}
		if ev.Type == "tool_execution_end" && ev.ToolName == "read" && ev.ToolResultValue().Text() == "package main" {
			sawTool = true
		}
	}
	mu.Unlock()
	if !sawText {
		t.Fatal("did not receive text_delta containing U+2028")
	}
	if !sawTool {
		t.Fatal("did not receive tool_execution_end with result text")
	}
	if !strings.Contains(logBuf.String(), "<- ") {
		t.Fatal("debug log did not capture incoming lines")
	}

	comp, err := s.Compact(ctx, "focus on tests")
	if err != nil || comp.TokensBefore != 50000 || comp.EstimatedTokensAfter != 10000 {
		t.Fatalf("Compact = (%+v, %v)", comp, err)
	}
	ns, err := s.NewSession(ctx)
	if err != nil || ns.Cancelled {
		t.Fatalf("NewSession = (%+v, %v)", ns, err)
	}
}

func TestClientExtensionUIRoundTrip(t *testing.T) {
	var (
		mu      sync.Mutex
		reply   strings.Builder
		settled = make(chan struct{}, 1)
	)
	var sess *Session
	sess = startHelper(t, "ui-select", Options{
		OnEvent: func(ev Event) {
			if ev.Type == "message_update" && ev.AssistantMessageEvent != nil && ev.AssistantMessageEvent.Type == "text_delta" {
				mu.Lock()
				reply.WriteString(ev.AssistantMessageEvent.Delta)
				mu.Unlock()
			}
			if ev.Type == "agent_settled" {
				select {
				case settled <- struct{}{}:
				default:
				}
			}
		},
		OnExtensionUI: func(req ExtensionUIRequest) {
			if req.Method != "select" || req.ID != "ui-1" || len(req.Options) != 2 {
				t.Errorf("unexpected extension ui request: %+v", req)
				return
			}
			val := req.Options[1]
			if err := sess.ReplyExtensionUI(ExtensionUIResponse{ID: req.ID, Value: &val}); err != nil {
				t.Errorf("ReplyExtensionUI: %v", err)
			}
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := sess.Prompt(ctx, "ask me", ""); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	select {
	case <-settled:
	case <-ctx.Done():
		t.Fatal("timed out waiting for agent_settled")
	}
	mu.Lock()
	got := reply.String()
	mu.Unlock()
	if got != "picked: Beta" {
		t.Fatalf("reply = %q, want %q", got, "picked: Beta")
	}
}

func TestClientCloseOrderly(t *testing.T) {
	exitCh := make(chan error, 1)
	s := startHelper(t, "", Options{
		OnExit: func(err error) {
			exitCh <- err
		},
	})
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case <-exitCh:
	case <-time.After(3 * time.Second):
		t.Fatal("OnExit not called after Close")
	}
	if _, err := s.GetState(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("GetState after Close = %v, want ErrClosed", err)
	}
	// Calling Close twice must be safe.
	if err := s.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	_ = fmt.Sprint(s.PID())
}
