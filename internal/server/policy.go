package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/agent"
	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
)

// approvalEntry is one blocked Core API request waiting for a human answer.
type approvalEntry struct {
	id      string
	agent   string
	method  string
	detail  string
	options []core.ApprovalOption // ACP permission choices, nil for binary requests
	result  chan approvalAnswer
}

// approvalAnswer is the human's decision for one queued request. option is
// the decision value of a chosen ACP permission option (allow_always, ...) and
// empty for plain allow/reject answers.
type approvalAnswer struct {
	allow  bool
	option string
}

// guard returns the per-connection middleware that applies the agent policy.
// TUI and CLI connections have no identity and pass through unchanged.
func (s *Session) guard(cc *clientConn) rpc.Middleware {
	return func(method string, next rpc.Handler) rpc.Handler {
		return func(ctx context.Context, params json.RawMessage) (any, *rpc.Error) {
			if cc.agentID == "" || policyExempt(method) {
				return next(ctx, params)
			}
			decision := agent.Decide(cc.policy, method)
			switch decision {
			case agent.Allow:
				s.journal.Append(agent.Entry{Agent: cc.agentID, Method: method, Detail: detailFor(params), Result: "ok"})
				return next(ctx, params)
			case agent.Deny:
				s.journal.Append(agent.Entry{Agent: cc.agentID, Method: method, Detail: detailFor(params), Result: "denied"})
				return nil, &rpc.Error{
					Code:    proto.CodeDenied,
					Message: "denied by agent policy",
					Data:    fmt.Sprintf("%s is not allowed for agent %s", method, cc.agentID),
				}
			default: // Ask
				allow, ok := s.askApproval(ctx, cc, method, detailFor(params))
				if !ok {
					return nil, &rpc.Error{
						Code:    proto.CodeApproval,
						Message: "approval required",
						Data:    fmt.Sprintf("the human did not answer the request to %s", method),
					}
				}
				if !allow {
					s.journal.Append(agent.Entry{Agent: cc.agentID, Method: method, Detail: detailFor(params), Result: "denied"})
					return nil, &rpc.Error{
						Code:    proto.CodeDenied,
						Message: "denied by the human",
						Data:    fmt.Sprintf("%s was rejected", method),
					}
				}
				s.journal.Append(agent.Entry{Agent: cc.agentID, Method: method, Detail: detailFor(params), Result: "ok"})
				return next(ctx, params)
			}
		}
	}
}

// policyExempt methods are needed to establish who the connection is before
// any policy can apply.
func policyExempt(method string) bool {
	switch method {
	case proto.MethodInitialize, proto.MethodSessionInfo, proto.MethodEventsSubscribe:
		return true
	}
	return false
}

// makePolicy resolves config.toml and .ezh.toml for one agent identity.
func (s *Session) makePolicy(name string) config.Policy {
	return s.opts.Agents.PolicyForProject(name, s.project.Agents)
}

func (s *Session) askApproval(ctx context.Context, cc *clientConn, method, detail string) (bool, bool) {
	return s.askApprovalFor(ctx, cc.agentID, method, detail)
}

// askApprovalFor blocks until a human answers, the request is cancelled, or
// the session stops. answered is false when nobody decided.
func (s *Session) askApprovalFor(ctx context.Context, agentName, method, detail string) (allow, answered bool) {
	ans, ok := s.askApprovalWithOptions(ctx, agentName, method, detail, nil)
	return ans.allow, ok
}

// askACPPermissionFor queues one ACP session/request_permission decision and
// blocks until the human answers. options lists the permission choices shown
// in the approvals window (nil keeps the compact binary prompt).
func (s *Session) askACPPermissionFor(ctx context.Context, agentName, method, detail string, options []core.ApprovalOption) (approvalAnswer, bool) {
	return s.askApprovalWithOptions(ctx, agentName, method, detail, options)
}

func (s *Session) askApprovalWithOptions(ctx context.Context, agentName, method, detail string, options []core.ApprovalOption) (approvalAnswer, bool) {
	if s.ctx == nil {
		return approvalAnswer{}, false
	}
	s.approvalsMu.Lock()
	s.approvalNext++
	e := &approvalEntry{
		id:      fmt.Sprintf("a%d", s.approvalNext),
		agent:   agentName,
		method:  method,
		detail:  detail,
		options: options,
		result:  make(chan approvalAnswer, 1),
	}
	s.approvals = append(s.approvals, e)
	s.approvalsMu.Unlock()
	s.syncApprovals()
	s.notifyUser("ezh: agent "+agentName+" needs approval", method+" "+detail)
	s.journal.Append(agent.Entry{Agent: agentName, Method: method, Detail: detail, Result: "asked"})

	select {
	case ans := <-e.result:
		return ans, true
	case <-ctx.Done():
		s.dropApproval(e.id)
		return approvalAnswer{}, false
	case <-s.quit:
		return approvalAnswer{}, false
	}
}

func (s *Session) resolveApproval(id string, allow bool, permissions, option string) {
	var target *approvalEntry
	s.approvalsMu.Lock()
	for i, e := range s.approvals {
		if e.id != id {
			continue
		}
		s.approvals = append(s.approvals[:i], s.approvals[i+1:]...)
		target = e
		break
	}
	s.approvalsMu.Unlock()
	if target == nil {
		return
	}
	if allow && permissions != "" && target.method == core.ApprovalMethodACPTool {
		_ = s.setAgentPermissions(target.agent, permissions)
	}
	target.result <- approvalAnswer{allow: allow, option: option}
	close(target.result)
	s.syncApprovals()
}

func (s *Session) dropApproval(id string) {
	s.approvalsMu.Lock()
	for i, e := range s.approvals {
		if e.id == id {
			s.approvals = append(s.approvals[:i], s.approvals[i+1:]...)
			break
		}
	}
	s.approvalsMu.Unlock()
	s.syncApprovals()
}

// cancelApprovals answers every pending request of one agent with "no". It is
// used when an ACP prompt turn is cancelled and its permission requests must
// end with the cancelled outcome.
func (s *Session) cancelApprovals(agentName string) {
	s.approvalsMu.Lock()
	var dropped []*approvalEntry
	kept := s.approvals[:0]
	for _, e := range s.approvals {
		if e.agent == agentName {
			dropped = append(dropped, e)
			continue
		}
		kept = append(kept, e)
	}
	s.approvals = kept
	s.approvalsMu.Unlock()
	for _, e := range dropped {
		e.result <- approvalAnswer{}
		close(e.result)
	}
	if len(dropped) > 0 {
		s.syncApprovals()
	}
}

func (s *Session) pendingApprovals() []core.ApprovalInfo {
	s.approvalsMu.Lock()
	defer s.approvalsMu.Unlock()
	out := make([]core.ApprovalInfo, len(s.approvals))
	for i, e := range s.approvals {
		out[i] = core.ApprovalInfo{ID: e.id, Agent: e.agent, Method: e.method, Detail: e.detail, Options: e.options}
	}
	return out
}

// syncAgentStatus refreshes the status-bar agent counters without touching
// the approval queue.
func (s *Session) syncAgentStatus() {
	running := s.agents.Count() + s.acpRunning()
	waiting := s.waitingCount()
	s.run(func(c *core.Core) { c.SetAgentStatus(running, waiting) })
}

// syncApprovals pushes the queue and the waiting count into the editor.
func (s *Session) syncApprovals() {
	list := s.pendingApprovals()
	running := s.agents.Count() + s.acpRunning()
	waiting := s.waitingCount()
	s.run(func(c *core.Core) {
		c.SetApprovals(list)
		c.SetAgentStatus(running, waiting)
	})
	s.invalidateClients()
}

// detailFor extracts a short, human-readable hint (usually the file path)
// from request parameters for the approvals window and the action log.
func detailFor(params json.RawMessage) string {
	if len(params) == 0 {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(params, &m) != nil {
		return ""
	}
	for _, key := range []string{"path", "id", "name", "message"} {
		if v, ok := m[key].(string); ok && v != "" {
			if len(v) > 80 {
				v = v[:77] + "..."
			}
			return strings.TrimSpace(v)
		}
	}
	return ""
}
