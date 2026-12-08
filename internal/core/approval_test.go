package core

import "testing"

func TestApprovalAutoKeys(t *testing.T) {
	c, _ := newCore(t, "hello\n")

	c.SetApprovals([]ApprovalInfo{{
		ID: "a1", Agent: "kimi-acp-1", Method: ApprovalMethodACPTool, Detail: "edit main.go",
	}})
	c.Key("a")
	id, allow, permissions, ok := c.TakeApprovalDecision()
	if !ok || id != "a1" || !allow || permissions != "auto" {
		t.Fatalf("a decision: id=%q allow=%v permissions=%q ok=%v", id, allow, permissions, ok)
	}
	if len(c.Approvals()) != 0 {
		t.Fatalf("approval stayed queued: %+v", c.Approvals())
	}

	c.SetApprovals([]ApprovalInfo{{
		ID: "a2", Agent: "kimi-acp-1", Method: ApprovalMethodACPTool, Detail: "run tests",
	}})
	c.Key("s")
	id, allow, permissions, ok = c.TakeApprovalDecision()
	if !ok || id != "a2" || !allow || permissions != "semi" {
		t.Fatalf("s decision: id=%q allow=%v permissions=%q ok=%v", id, allow, permissions, ok)
	}

	// a/s must not decide an MCP policy request.
	c.SetApprovals([]ApprovalInfo{{
		ID: "a3", Agent: "mcp", Method: "buffer.edit", Detail: "main.go",
	}})
	c.Key("a")
	if _, _, _, ok := c.TakeApprovalDecision(); ok {
		t.Fatal("a decided a non-ACP request")
	}
	if len(c.Approvals()) != 1 {
		t.Fatalf("non-ACP request disappeared: %+v", c.Approvals())
	}
	c.Key("y")
	if id, allow, permissions, ok := c.TakeApprovalDecision(); !ok || id != "a3" || !allow || permissions != "" {
		t.Fatalf("y decision: id=%q allow=%v permissions=%q ok=%v", id, allow, permissions, ok)
	}
}
