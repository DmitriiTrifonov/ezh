package server

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/DmitriiTrifonov/ezh/internal/agent"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

type reviewProposal struct {
	request agent.DiffRequest
	version uint64
	result  chan string
}

func (s *Session) OpenReview(req agent.DiffRequest) (<-chan string, error) {
	if req.TabName == "" || req.OldFilePath == "" || req.NewFilePath == "" {
		return nil, errors.New("openDiff requires old_file_path, new_file_path and tab_name")
	}
	s.reviewsMu.Lock()
	defer s.reviewsMu.Unlock()
	s.closeAllReviews()
	var oldText string
	var version uint64
	var matched bool
	if !s.run(func(c *core.Core) {
		b := c.BufferInfo()
		matched = filepath.Clean(req.OldFilePath) == filepath.Clean(b.Path) || filepath.Clean(req.NewFilePath) == filepath.Clean(b.Path)
		if matched {
			oldText, version = c.BufferText()
		}
	}) {
		return nil, errors.New("session is stopping")
	}
	if !matched {
		return nil, fmt.Errorf("document is not open: %s", req.NewFilePath)
	}
	proposal := &reviewProposal{request: req, version: version, result: make(chan string, 1)}
	s.reviews[req.TabName] = proposal
	if !s.run(func(c *core.Core) {
		c.ShowReview(req.TabName, filepath.Base(req.NewFilePath), oldText, req.NewFileContent)
	}) {
		delete(s.reviews, req.TabName)
		return nil, errors.New("session is stopping")
	}
	return proposal.result, nil
}

func (s *Session) finishReview(id string, decision core.ReviewDecision) {
	s.reviewsMu.Lock()
	defer s.reviewsMu.Unlock()
	p := s.reviews[id]
	if p == nil {
		return
	}
	result := agent.DiffRejected
	if decision == core.ReviewAccept {
		var acceptErr error
		var after proto.BufferInfo
		var bytes int64
		if !s.run(func(c *core.Core) {
			bytes, acceptErr = c.AcceptReview(p.version, p.request.NewFileContent)
			if acceptErr != nil {
				c.SetReviewError(acceptErr)
			} else {
				after = wireBuffer(c.BufferInfo())
			}
		}) {
			return
		}
		if acceptErr != nil {
			return
		}
		result = agent.FileSaved
		s.broadcast(proto.MethodBufferChanged, proto.BufferChanged{Buffer: after, Author: "agent:claude"})
		s.broadcast(proto.MethodBufferSaved, proto.BufferSaved{Buffer: after, Bytes: bytes})
	} else if !s.run(func(c *core.Core) {
		if active, ok := c.ActiveReview(); ok && active == id {
			c.CloseReview()
		}
	}) {
		return
	}
	delete(s.reviews, id)
	p.result <- result
	close(p.result)
}

func (s *Session) CloseReview(tabName string) bool {
	s.reviewsMu.Lock()
	defer s.reviewsMu.Unlock()
	return s.rejectReview(tabName)
}

// rejectReview runs with reviewsMu held so only one caller can complete a proposal.
func (s *Session) rejectReview(tabName string) bool {
	p := s.reviews[tabName]
	if p == nil {
		return false
	}
	delete(s.reviews, tabName)
	s.run(func(c *core.Core) {
		if active, ok := c.ActiveReview(); ok && active == tabName {
			c.CloseReview()
		}
	})
	p.result <- agent.DiffRejected
	close(p.result)
	return true
}

func (s *Session) closeAllReviews() int {
	names := make([]string, 0, len(s.reviews))
	for name := range s.reviews {
		names = append(names, name)
	}
	for _, name := range names {
		s.rejectReview(name)
	}
	return len(names)
}

func (s *Session) CloseAllReviews() int {
	s.reviewsMu.Lock()
	defer s.reviewsMu.Unlock()
	return s.closeAllReviews()
}

func (s *Session) CloseReviewsForOwner(owner string) int {
	s.reviewsMu.Lock()
	defer s.reviewsMu.Unlock()
	names := make([]string, 0, len(s.reviews))
	for name, p := range s.reviews {
		if p.request.Owner == owner {
			names = append(names, name)
		}
	}
	for _, name := range names {
		s.rejectReview(name)
	}
	return len(names)
}
