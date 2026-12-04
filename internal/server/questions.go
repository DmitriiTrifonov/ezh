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

// questionEntry is one blocked ui.ask request.
type questionEntry struct {
	id       string
	agent    string
	question string
	options  []string
	result   chan questionResult
}

type questionResult struct {
	answer    string
	index     int
	cancelled bool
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
	s.questionsMu.Lock()
	s.questionNext++
	e := &questionEntry{
		id:       fmt.Sprintf("q%d", s.questionNext),
		agent:    cc.agentID,
		question: in.Question,
		options:  options,
		result:   make(chan questionResult, 1),
	}
	s.questions = append(s.questions, e)
	s.questionsMu.Unlock()
	s.syncQuestions()
	s.notifyUser("ezh: agent "+cc.agentID+" asks", in.Question)
	s.journal.Append(agent.Entry{Agent: cc.agentID, Method: proto.MethodUIAsk, Detail: in.Question, Result: "asked"})

	select {
	case answer := <-e.result:
		return proto.UIAskResult{Answer: answer.answer, Index: answer.index, Cancelled: answer.cancelled}, nil
	case <-ctx.Done():
		s.dropQuestion(e.id)
		return proto.UIAskResult{}, rpc.Internal(errors.New("the client went away before the question was answered"))
	case <-s.quit:
		return proto.UIAskResult{}, rpc.Internal(errors.New("session is stopping"))
	}
}

func (s *Session) resolveQuestion(id, answer string, index int, cancelled bool) {
	s.questionsMu.Lock()
	for i, e := range s.questions {
		if e.id != id {
			continue
		}
		s.questions = append(s.questions[:i], s.questions[i+1:]...)
		e.result <- questionResult{answer: answer, index: index, cancelled: cancelled}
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

func (s *Session) pendingQuestions() []core.QuestionInfo {
	s.questionsMu.Lock()
	defer s.questionsMu.Unlock()
	out := make([]core.QuestionInfo, len(s.questions))
	for i, e := range s.questions {
		out[i] = core.QuestionInfo{ID: e.id, Agent: e.agent, Question: e.question, Options: e.options}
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

func (s *Session) questionIndex(id, answer string) int {
	s.questionsMu.Lock()
	defer s.questionsMu.Unlock()
	for _, e := range s.questions {
		if e.id != id {
			continue
		}
		for i, option := range e.options {
			if option == answer {
				return i
			}
		}
	}
	return -1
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
