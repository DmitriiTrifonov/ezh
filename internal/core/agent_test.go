package core

import (
	"strings"
	"testing"
)

func TestAgentCommandParsing(t *testing.T) {
	c, _ := newCore(t, "hello\n")

	keys(c, ":agent run -- kimi --continue<CR>")
	req, ok := c.TakeAgentRequest()
	if !ok || req.Action != AgentRun || strings.Join(req.Command, " ") != "kimi --continue" {
		t.Fatalf("run request: %+v, ok=%v", req, ok)
	}
	if _, ok := c.TakeAgentRequest(); ok {
		t.Fatal("the request was not cleared")
	}

	keys(c, ":agent run --worktree feature-x -- kimi<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentRun || req.Worktree != "feature-x" || strings.Join(req.Command, " ") != "kimi" {
		t.Fatalf("run in a worktree: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent run -w feature/y kimi<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Worktree != "feature/y" || strings.Join(req.Command, " ") != "kimi" {
		t.Fatalf("run in a slashed worktree: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent acp --worktree review -- kimi acp<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentACP || req.Worktree != "review" || strings.Join(req.Command, " ") != "kimi acp" {
		t.Fatalf("acp in a worktree: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent acp --permissions semi -- kimi acp<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentACP || req.Permissions != "semi" || strings.Join(req.Command, " ") != "kimi acp" {
		t.Fatalf("acp with permissions: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent acp --worktree review -p auto antigravity<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Worktree != "review" || req.Permissions != "auto" || strings.Join(req.Command, " ") != "antigravity" {
		t.Fatalf("acp with both flags: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent acp --mcp-profile coding -- kimi acp<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentACP || req.MCPProfile != "coding" || strings.Join(req.Command, " ") != "kimi acp" {
		t.Fatalf("acp with mcp profile: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent acp -w review --mcp-profile coding -p auto antigravity<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Worktree != "review" || req.Permissions != "auto" || req.MCPProfile != "coding" || strings.Join(req.Command, " ") != "antigravity" {
		t.Fatalf("acp with all flags: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent run<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentRun || len(req.Command) != 0 {
		t.Fatalf("run with the default command: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentRun || len(req.Command) != 0 {
		t.Fatalf("bare :agent: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent kimi --continue<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentRun || strings.Join(req.Command, " ") != "kimi --continue" {
		t.Fatalf("shorthand :agent kimi: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent -- kimi<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentRun || strings.Join(req.Command, " ") != "kimi" {
		t.Fatalf("shorthand :agent -- kimi: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent antigravity<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentRun || strings.Join(req.Command, " ") != "antigravity" {
		t.Fatalf("antigravity preset: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent acp antigravity<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentACP || strings.Join(req.Command, " ") != "antigravity" {
		t.Fatalf("antigravity ACP preset: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent agy<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentRun || strings.Join(req.Command, " ") != "agy" {
		t.Fatalf("agy preset: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent acp agy<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentACP || strings.Join(req.Command, " ") != "agy" {
		t.Fatalf("agy ACP preset: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent pi<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentRun || strings.Join(req.Command, " ") != "pi" {
		t.Fatalf("pi preset: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent rpc pi<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentRPC || strings.Join(req.Command, " ") != "pi" {
		t.Fatalf("pi RPC preset: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent rpc --worktree review -p auto -- pi --mode rpc --no-session<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentRPC || req.Worktree != "review" || req.Permissions != "auto" || strings.Join(req.Command, " ") != "pi --mode rpc --no-session" {
		t.Fatalf("rpc with flags: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent permissions opencode-acp-1 auto<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentPermissions || req.ID != "opencode-acp-1" || req.Permissions != "auto" {
		t.Fatalf("permissions request: %+v, ok=%v", req, ok)
	}

	c.ShowChat("kimi-acp-1", "kimi acp", nil, false, "")
	c.FocusEditor()
	keys(c, ":agent permissions semi<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentPermissions || req.ID != "kimi-acp-1" || req.Permissions != "semi" {
		t.Fatalf("permissions request for the open chat: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent list<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentList {
		t.Fatalf("list request: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent show kimi-2<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentShow || req.ID != "kimi-2" {
		t.Fatalf("show request: %+v, ok=%v", req, ok)
	}

	keys(c, ":agent close kimi-2<CR>")
	if req, ok = c.TakeAgentRequest(); !ok || req.Action != AgentClose || req.ID != "kimi-2" {
		t.Fatalf("close request: %+v, ok=%v", req, ok)
	}
}

func TestAgentCommandErrors(t *testing.T) {
	for _, line := range []string{
		":agent help<CR>",
		":agent show<CR>",
		":agent close<CR>",
		":agent list extra<CR>",
		":agent acp --permissions chaos -- kimi acp<CR>",
		":agent acp --permissions<CR>",
		":agent acp --mcp-profile<CR>",
		":agent rpc --mcp-profile coding pi<CR>",
		":agent rpc<CR>",
		":agent rpc --permissions semi -- pi<CR>",
		":agent rpc --permissions<CR>",
		":agent permissions kimi-acp-1 chaos<CR>",
	} {
		c, _ := newCore(t, "hello\n")
		keys(c, line)
		if _, ok := c.TakeAgentRequest(); ok {
			t.Fatalf("%q produced a request", line)
		}
		if msg, isErr := c.Message(); !isErr || (!strings.Contains(msg, ":agent") && !strings.Contains(msg, "permission")) {
			t.Fatalf("%q: message %q, error=%v", line, msg, isErr)
		}
	}
}

func TestAgentPermissionsDefaultsToFocusedPTY(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	c.terminal.id = "kimi-1"
	c.terminal.kind = panelTerminal
	c.agentCommand("permissions auto")
	if c.agentReq == nil || c.agentReq.Action != AgentPermissions || c.agentReq.ID != "kimi-1" || c.agentReq.Permissions != "auto" {
		t.Fatalf("request = %+v", c.agentReq)
	}
}
