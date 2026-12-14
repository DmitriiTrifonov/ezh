package server

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/DmitriiTrifonov/ezh/internal/agent"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

type reviewProposal struct {
	request      agent.DiffRequest
	version      uint64
	openedNewTab string // non-empty when OpenReview opened a non-existent file's tab
	result       chan string
}

func (s *Session) OpenReview(req agent.DiffRequest) (<-chan string, error) {
	if req.TabName == "" || req.OldFilePath == "" || req.NewFilePath == "" {
		return nil, errors.New("openDiff requires old_file_path, new_file_path and tab_name")
	}
	s.reviewsMu.Lock()
	defer s.reviewsMu.Unlock()
	s.closeAllReviews()

	target := req.NewFilePath
	if !filepath.IsAbs(target) && s.dir != "" {
		target = filepath.Join(s.dir, target)
	}
	target = filepath.Clean(target)
	_, statErr := os.Stat(target)
	notOnDisk := errors.Is(statErr, fs.ErrNotExist)

	var oldText string
	var version uint64
	var openedNewTab string
	var openErr error
	if !s.run(func(c *core.Core) {
		b := c.BufferInfo()
		if filepath.Clean(b.Path) != target && filepath.Clean(b.Path) != filepath.Clean(req.OldFilePath) {
			_, _, alreadyOpenErr := c.BufferTextPath(target)
			if err := c.Open(target); err != nil {
				openErr = err
				return
			}
			if alreadyOpenErr != nil && notOnDisk {
				openedNewTab = target
			}
		}
		oldText, version = c.BufferText()
	}) {
		return nil, errors.New("session is stopping")
	}
	if openErr != nil {
		return nil, openErr
	}
	proposal := &reviewProposal{
		request:      req,
		version:      version,
		openedNewTab: openedNewTab,
		result:       make(chan string, 1),
	}
	s.reviews[req.TabName] = proposal
	if !s.run(func(c *core.Core) {
		c.ShowReview(req.TabName, filepath.Base(target), oldText, req.NewFileContent)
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
		if p.openedNewTab != "" {
			c.CloseTabByPath(p.openedNewTab)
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
		if p.openedNewTab != "" {
			c.CloseTabByPath(p.openedNewTab)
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
