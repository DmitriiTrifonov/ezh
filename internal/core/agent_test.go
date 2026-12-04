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
	} {
		c, _ := newCore(t, "hello\n")
		keys(c, line)
		if _, ok := c.TakeAgentRequest(); ok {
			t.Fatalf("%q produced a request", line)
		}
		if msg, isErr := c.Message(); !isErr || !strings.Contains(msg, ":agent") {
			t.Fatalf("%q: message %q, error=%v", line, msg, isErr)
		}
	}
}
