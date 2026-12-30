package core

import (
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func TestApprovalAutoKeys(t *testing.T) {
	c, _ := newCore(t, "hello\n")

	c.SetApprovals([]ApprovalInfo{{
		ID: "a1", Agent: "kimi-acp-1", Method: ApprovalMethodACPTool, Detail: "edit main.go",
	}})
	c.Key("a")
	id, allow, permissions, option, ok := c.TakeApprovalDecision()
	if !ok || id != "a1" || !allow || permissions != "auto" || option != "" {
		t.Fatalf("a decision: id=%q allow=%v permissions=%q option=%q ok=%v", id, allow, permissions, option, ok)
	}
	if len(c.Approvals()) != 0 {
		t.Fatalf("approval stayed queued: %+v", c.Approvals())
	}

	c.SetApprovals([]ApprovalInfo{{
		ID: "a2", Agent: "kimi-acp-1", Method: ApprovalMethodACPTool, Detail: "run tests",
	}})
	c.Key("s")
	id, allow, permissions, option, ok = c.TakeApprovalDecision()
	if !ok || id != "a2" || !allow || permissions != "semi" || option != "" {
		t.Fatalf("s decision: id=%q allow=%v permissions=%q option=%q ok=%v", id, allow, permissions, option, ok)
	}

	// a/s must not decide an MCP policy request.
	c.SetApprovals([]ApprovalInfo{{
		ID: "a3", Agent: "mcp", Method: "buffer.edit", Detail: "main.go",
	}})
	c.Key("a")
	if _, _, _, _, ok := c.TakeApprovalDecision(); ok {
		t.Fatal("a decided a non-ACP request")
	}
	if len(c.Approvals()) != 1 {
		t.Fatalf("non-ACP request disappeared: %+v", c.Approvals())
	}
	c.Key("y")
	if id, allow, permissions, option, ok := c.TakeApprovalDecision(); !ok || id != "a3" || !allow || permissions != "" || option != "" {
		t.Fatalf("y decision: id=%q allow=%v permissions=%q option=%q ok=%v", id, allow, permissions, option, ok)
	}
}

func TestApprovalChoiceKeys(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	choices := []ApprovalOption{
		{Value: ApprovalAllowOnce, Label: "Allow once"},
		{Value: ApprovalAllowAlways, Label: "Allow always"},
		{Value: ApprovalRejectOnce, Label: "Reject once"},
		{Value: ApprovalRejectAlways, Label: "Reject always"},
	}

	// A number key answers the selected request with the matching option.
	c.SetApprovals([]ApprovalInfo{{
		ID: "c1", Agent: "opencode", Method: ApprovalMethodACPTool, Detail: "edit main.go",
		Options: choices,
	}})
	c.Key("2")
	id, allow, permissions, option, ok := c.TakeApprovalDecision()
	if !ok || id != "c1" || !allow || permissions != "" || option != ApprovalAllowAlways {
		t.Fatalf("digit 2 decision: id=%q allow=%v permissions=%q option=%q ok=%v", id, allow, permissions, option, ok)
	}
	if len(c.Approvals()) != 0 {
		t.Fatalf("approval stayed queued: %+v", c.Approvals())
	}

	// reject_always is a deny decision.
	c.SetApprovals([]ApprovalInfo{{
		ID: "c2", Agent: "opencode", Method: ApprovalMethodACPTool, Detail: "rm -rf /",
		Options: choices,
	}})
	c.Key("4")
	id, allow, _, option, ok = c.TakeApprovalDecision()
	if !ok || id != "c2" || allow || option != ApprovalRejectAlways {
		t.Fatalf("digit 4 decision: id=%q allow=%v option=%q ok=%v", id, allow, option, ok)
	}

	// A digit beyond the option list is a no-op and keeps the modal open.
	c.SetApprovals([]ApprovalInfo{{
		ID: "c3", Agent: "opencode", Method: ApprovalMethodACPTool, Detail: "edit main.go",
		Options: choices[:2],
	}})
	c.Key("9")
	if _, _, _, _, ok := c.TakeApprovalDecision(); ok {
		t.Fatal("digit 9 decided a request with two options")
	}
	if len(c.Approvals()) != 1 {
		t.Fatalf("request disappeared: %+v", c.Approvals())
	}

	// Number keys do nothing for entries without choices (binary prompt).
	c.SetApprovals([]ApprovalInfo{{
		ID: "c4", Agent: "mcp", Method: "buffer.edit", Detail: "main.go",
	}})
	c.Key("1")
	if _, _, _, _, ok := c.TakeApprovalDecision(); ok {
		t.Fatal("digit decided a request without options")
	}
	// y/n still work next to the choices.
	c.Key("n")
	if id, allow, _, option, ok := c.TakeApprovalDecision(); !ok || id != "c4" || allow || option != "" {
		t.Fatalf("n decision: id=%q allow=%v option=%q ok=%v", id, allow, option, ok)
	}
}

func TestApprovalChoiceHintRendered(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.Resize(100, 20)
	c.SetApprovals([]ApprovalInfo{{
		ID: "c1", Agent: "opencode", Method: ApprovalMethodACPTool, Detail: "edit main.go",
		Options: []ApprovalOption{
			{Value: ApprovalAllowOnce, Label: "Allow once"},
			{Value: ApprovalAllowAlways, Label: "Allow always"},
			{Value: ApprovalRejectOnce, Label: "Reject once"},
		},
	}})
	var g ui.Grid
	c.Render(&g)
	var b strings.Builder
	for y := 0; y < g.H; y++ {
		for x := 0; x < g.W; x++ {
			b.WriteRune(g.At(x, y).Ch)
		}
		b.WriteByte('\n')
	}
	screen := b.String()
	if !strings.Contains(screen, "1 Allow once · 2 Allow always · 3 Reject once") {
		t.Fatalf("option hint not rendered:\n%s", screen)
	}
	if !strings.Contains(screen, "1-9 pick option") {
		t.Fatalf("choice footer not rendered:\n%s", screen)
	}

	// A binary entry keeps the compact prompt without a hint line.
	c.SetApprovals([]ApprovalInfo{{
		ID: "c2", Agent: "kimi-acp-1", Method: ApprovalMethodACPTool, Detail: "edit main.go",
	}})
	g = ui.Grid{}
	c.Render(&g)
	b.Reset()
	for y := 0; y < g.H; y++ {
		for x := 0; x < g.W; x++ {
			b.WriteRune(g.At(x, y).Ch)
		}
		b.WriteByte('\n')
	}
	screen = b.String()
	if strings.Contains(screen, "pick option") {
		t.Fatalf("binary entry shows choice footer:\n%s", screen)
	}
}
