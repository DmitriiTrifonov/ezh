package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"

	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
)

func (s *Session) registerSelection(m *rpc.Mux) {
	m.Handle(proto.MethodEditorSelection, func(context.Context, json.RawMessage) (any, *rpc.Error) {
		v, ok := s.call(func(c *core.Core) any { return wireSelection(c) })
		if !ok {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		return v, nil
	})
}

func wireSelection(c *core.Core) proto.SelectionResult {
	s := c.Selection()
	return proto.SelectionResult{
		Text:     s.Text,
		FilePath: s.FilePath,
		FileURL:  (&url.URL{Scheme: "file", Path: s.FilePath}).String(),
		Selection: proto.TextSelection{
			Start:   proto.TextPosition{Line: s.Start.Line, Character: s.Start.Character},
			End:     proto.TextPosition{Line: s.End.Line, Character: s.End.Character},
			IsEmpty: s.IsEmpty,
		},
	}
}

func (s *Session) broadcastSelection(c *core.Core) {
	next := wireSelection(c)
	if s.haveSelection && next == s.lastSelection {
		return
	}
	s.lastSelection, s.haveSelection = next, true
	s.broadcast(proto.MethodSelectionChanged, next)
}
