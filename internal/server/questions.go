package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/DmitriiTrifonov/ezh/internal/agent"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
)

// questionEntry is one blocked ui.ask or ACP question/elicitation request.
type questionEntry struct {
	id       string
	agent    string
	question string
	options  []string
	fields   []core.QuestionField
	result   chan core.QuestionResult
}

func (s *Session) askQuestion(ctx context.Context, cc *clientConn, in proto.UIAskParams) (proto.UIAskResult, *rpc.Error) {
	if in.Question == "" {
		return proto.UIAskResult{}, rpc.InvalidParams(errors.New("ui.ask: empty question"))
	}
	options := append([]string(nil), in.Options...)
	if len(options) == 0 {
		options = []string{"OK"}
	}
	if s.ctx == nil {
		return proto.UIAskResult{}, rpc.Internal(errors.New("session is stopping"))
	}
	res, err := s.askQuestionCore(ctx, cc.agentID, proto.MethodUIAsk, in.Question, options, nil)
	if err != nil {
		return proto.UIAskResult{}, rpc.Internal(err)
	}
	return proto.UIAskResult{Answer: res.Answer, Index: res.Index, Cancelled: res.Cancelled}, nil
}

// askQuestionCore queues one interactive question or form and blocks until a
// human answers, ctx is cancelled, or the session stops.
func (s *Session) askQuestionCore(ctx context.Context, agentID, method, question string, options []string, fields []core.QuestionField) (core.QuestionResult, error) {
	if s.ctx == nil {
		return core.QuestionResult{Index: -1, Cancelled: true}, errors.New("session is stopping")
	}
	if ctx == nil {
		ctx = s.ctx
	}
	if len(fields) == 0 && len(options) == 0 {
		options = []string{"OK"}
	}
	s.questionsMu.Lock()
	s.questionNext++
	e := &questionEntry{
		id:       fmt.Sprintf("q%d", s.questionNext),
		agent:    agentID,
		question: question,
		options:  append([]string(nil), options...),
		fields:   append([]core.QuestionField(nil), fields...),
		result:   make(chan core.QuestionResult, 1),
	}
	s.questions = append(s.questions, e)
	s.questionsMu.Unlock()
	s.syncQuestions()
	s.notifyUser("ezh: agent "+agentID+" asks", question)
	s.journal.Append(agent.Entry{Agent: agentID, Method: method, Detail: firstLine(question), Result: "asked"})

	select {
	case answer := <-e.result:
		return answer, nil
	case <-ctx.Done():
		s.dropQuestion(e.id)
		return core.QuestionResult{Index: -1, Cancelled: true}, errors.New("the client went away before the question was answered")
	case <-s.quit:
		return core.QuestionResult{Index: -1, Cancelled: true}, errors.New("session is stopping")
	}
}

func (s *Session) resolveQuestion(res core.QuestionResult) {
	s.questionsMu.Lock()
	for i, e := range s.questions {
		if e.id != res.ID {
			continue
		}
		s.questions = append(s.questions[:i], s.questions[i+1:]...)
		e.result <- res
		close(e.result)
		break
	}
	s.questionsMu.Unlock()
	s.syncQuestions()
}

func (s *Session) dropQuestion(id string) {
	s.questionsMu.Lock()
	for i, e := range s.questions {
		if e.id == id {
			s.questions = append(s.questions[:i], s.questions[i+1:]...)
			break
		}
	}
	s.questionsMu.Unlock()
	s.syncQuestions()
}

// cancelQuestions cancels every pending question owned by agentName. It is used
// when an ACP turn is cancelled or the agent exits.
func (s *Session) cancelQuestions(agentName string) {
	s.questionsMu.Lock()
	var dropped []*questionEntry
	kept := s.questions[:0]
	for _, e := range s.questions {
		if e.agent == agentName {
			dropped = append(dropped, e)
			continue
		}
		kept = append(kept, e)
	}
	s.questions = kept
	s.questionsMu.Unlock()
	for _, e := range dropped {
		e.result <- core.QuestionResult{ID: e.id, Index: -1, Cancelled: true}
		close(e.result)
	}
	if len(dropped) > 0 {
		s.syncQuestions()
	}
}

func (s *Session) pendingQuestions() []core.QuestionInfo {
	s.questionsMu.Lock()
	defer s.questionsMu.Unlock()
	out := make([]core.QuestionInfo, len(s.questions))
	for i, e := range s.questions {
		out[i] = core.QuestionInfo{
			ID:       e.id,
			Agent:    e.agent,
			Question: e.question,
			Options:  append([]string(nil), e.options...),
			Fields:   append([]core.QuestionField(nil), e.fields...),
		}
	}
	return out
}

func (s *Session) waitingCount() int {
	s.approvalsMu.Lock()
	n := len(s.approvals)
	s.approvalsMu.Unlock()
	s.questionsMu.Lock()
	n += len(s.questions)
	s.questionsMu.Unlock()
	return n
}

func (s *Session) syncQuestions() {
	list := s.pendingQuestions()
	running := s.agents.Count() + s.acpRunning()
	waiting := s.waitingCount()
	s.run(func(c *core.Core) {
		c.SetQuestions(list)
		c.SetAgentStatus(running, waiting)
	})
	s.invalidateClients()
}

// notify shows a desktop notification when nobody is looking at the editor.
func (s *Session) notifyUser(title, body string) {
	if s.notify == nil {
		return
	}
	if s.attachedCount() > 0 {
		return
	}
	go s.notify(title, body)
}

// registerUI installs ui.notify and ui.ask; ui.reveal lives with the buffer
// methods in api.go.
func (s *Session) registerUI(m *rpc.Mux, cc *clientConn) {
	m.Handle(proto.MethodUINotify, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.UINotifyParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		if in.Body == "" {
			return nil, rpc.InvalidParams(errors.New("ui.notify: empty body"))
		}
		text := in.Body
		title := in.Title
		if title != "" {
			text = title + ": " + in.Body
		} else {
			title = "ezh"
		}
		s.run(func(c *core.Core) { c.Info(text) })
		s.notifyUser(title, in.Body)
		return true, nil
	})

	m.Handle(proto.MethodUIAsk, func(ctx context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.UIAskParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		return s.askQuestion(ctx, cc, in)
	})
}
