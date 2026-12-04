package server

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/buffer"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
	"github.com/DmitriiTrifonov/ezh/internal/term"
)

// register installs the Core API on a connection. Input methods need to know
// which client sent them, hence one mux per connection.
func (s *Session) register(cc *clientConn) {
	m := cc.mux

	m.Handle(proto.MethodInitialize, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.InitializeParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		if in.Protocol != proto.Version {
			return nil, &rpc.Error{
				Code:    rpc.CodeInvalidRequest,
				Message: "protocol version mismatch",
				Data:    map[string]int{"server": proto.Version, "client": in.Protocol},
			}
		}
		if in.Keys != "" {
			var kerr error
			if !s.run(func(c *core.Core) { kerr = c.SetKeys(in.Keys) }) {
				return nil, rpc.Internal(errors.New("session is stopping"))
			}
			if kerr != nil {
				return nil, rpc.InvalidParams(kerr)
			}
		}
		v, ok := s.call(func(c *core.Core) any {
			info := s.info(c)
			info.Clients = s.attachedCount()
			return info
		})
		if !ok {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		return proto.InitializeResult{Protocol: proto.Version, Session: v.(proto.SessionInfo)}, nil
	})

	m.Handle(proto.MethodSessionInfo, func(context.Context, json.RawMessage) (any, *rpc.Error) {
		v, ok := s.call(func(c *core.Core) any {
			info := s.info(c)
			info.Clients = s.attachedCount()
			return info
		})
		if !ok {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		return v, nil
	})

	m.Handle(proto.MethodSessionKeys, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.KeysParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		var kerr error
		if !s.run(func(c *core.Core) { kerr = c.SetKeys(in.Keys) }) {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		if kerr != nil {
			return nil, rpc.InvalidParams(kerr)
		}
		return true, nil
	})

	m.Handle(proto.MethodSessionKill, func(context.Context, json.RawMessage) (any, *rpc.Error) {
		time.AfterFunc(100*time.Millisecond, s.Stop)
		return true, nil
	})

	m.Handle(proto.MethodEventsSubscribe, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.SubscribeParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		cc.subscribe(in.Events)
		for _, event := range in.Events {
			if event == proto.MethodSelectionChanged {
				v, ok := s.call(func(c *core.Core) any { return wireSelection(c) })
				if !ok {
					return nil, rpc.Internal(errors.New("session is stopping"))
				}
				_ = cc.conn.Notify(proto.MethodSelectionChanged, v)
			}
		}
		return true, nil
	})

	m.Handle(proto.MethodBufferList, func(context.Context, json.RawMessage) (any, *rpc.Error) {
		v, ok := s.call(func(c *core.Core) any {
			buffers := c.Buffers()
			out := proto.BufferListResult{Buffers: make([]proto.BufferInfo, len(buffers))}
			for i, b := range buffers {
				out.Buffers[i] = wireBuffer(b)
			}
			return out
		})
		if !ok {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		return v, nil
	})

	m.Handle(proto.MethodBufferRead, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.BufferReadParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		var result proto.BufferReadResult
		var rerr error
		if !s.run(func(c *core.Core) {
			var b core.BufferInfo
			var text string
			b, text, rerr = c.BufferTextPath(in.Path)
			if rerr == nil {
				result = proto.BufferReadResult{Buffer: wireBuffer(b), Text: text}
			}
		}) {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		if rerr != nil {
			return nil, rpc.InvalidParams(rerr)
		}
		return result, nil
	})

	m.Handle(proto.MethodBufferEdit, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.BufferEditParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		var (
			version uint64
			editErr error
			after   proto.BufferInfo
			fresh   proto.BufferReadResult
		)
		if !s.run(func(c *core.Core) {
			var b core.BufferInfo
			b, editErr = c.EditAtPath(in.Path, in.Version, in.Start, in.End, in.Text, core.AuthorAgent)
			if editErr != nil {
				freshInfo, text, readErr := c.BufferTextPath(in.Path)
				if readErr == nil {
					fresh = proto.BufferReadResult{Buffer: wireBuffer(freshInfo), Text: text}
				}
				return
			}
			version = b.Version
			after = wireBuffer(b)
		}) {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		if editErr != nil {
			if errors.Is(editErr, buffer.ErrStale) {
				return nil, &rpc.Error{Code: proto.CodeStale, Message: "stale version", Data: fresh}
			}
			return nil, rpc.InvalidParams(editErr)
		}
		author := in.Author
		if author == "" {
			author = "agent"
		}
		s.broadcast(proto.MethodBufferChanged, proto.BufferChanged{Buffer: after, Author: author})
		return proto.BufferEditResult{Version: version}, nil
	})

	m.Handle(proto.MethodBufferSave, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.BufferSaveParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		var (
			n     int64
			serr  error
			after proto.BufferInfo
		)
		if !s.run(func(c *core.Core) {
			var b core.BufferInfo
			b, n, serr = c.SaveBufferPath(in.Path)
			after = wireBuffer(b)
		}) {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		if serr != nil {
			return nil, &rpc.Error{Code: rpc.CodeInternal, Message: "save failed", Data: serr.Error()}
		}
		s.broadcast(proto.MethodBufferSaved, proto.BufferSaved{Buffer: after, Bytes: n})
		return proto.BufferSaveResult{Version: after.Version, Bytes: n}, nil
	})

	m.Handle(proto.MethodUIReveal, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.RevealParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		var rerr error
		if !s.run(func(c *core.Core) {
			rerr = c.RevealPath(in.Path, in.Line, in.Col)
		}) {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		if rerr != nil {
			return nil, rpc.InvalidParams(rerr)
		}
		return true, nil
	})

	m.Handle(proto.MethodUIAttach, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.AttachParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		if in.Width <= 0 || in.Height <= 0 {
			return nil, &rpc.Error{Code: rpc.CodeInvalidParams, Message: "width and height must be positive"}
		}
		cc.attach(in.Width, in.Height)
		cc.watch(in.WatchAgent)
		if !s.run(func(*core.Core) {}) {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		s.resizeAgents()
		// The agent may have exited between `agent run` and this attach: tell
		// the client to leave after the response to ui.attach is sent.
		if in.WatchAgent != "" {
			if _, info, ok := s.agents.Get(in.WatchAgent); !ok || !info.Running {
				_ = cc.conn.Notify(proto.MethodSessionDetach, nil)
			}
		}
		return true, nil
	})

	m.Handle(proto.MethodUIResize, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.Resize
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		if in.Width > 0 && in.Height > 0 {
			cc.resize(in.Width, in.Height)
			if !s.run(func(*core.Core) {}) {
				return nil, rpc.Internal(errors.New("session is stopping"))
			}
			s.resizeAgents()
		}
		return true, nil
	})

	m.Handle(proto.MethodInputKey, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.InputKey
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		if in.Key != "" {
			var id string
			var data []byte
			var reviewID string
			var decision core.ReviewDecision
			var terminalHandled bool
			var terminalID string
			var layoutChanged bool
			s.input(cc, func(c *core.Core) {
				defer func() { layoutChanged = c.TakeTerminalLayoutChange() }()
				if activeReview, ok := c.ActiveReview(); ok {
					reviewID, decision = activeReview, c.ReviewKey(in.Key)
					return
				}
				agentID, active := c.ActiveTerminal()
				if !active {
					c.Key(in.Key)
					return
				}
				terminalID = agentID
				terminalHandled = c.TerminalKey(in.Key)
				if terminalHandled {
					cc.invalidate()
				}
				if !terminalHandled {
					id, data = agentID, term.KeyBytes(in.Key)
				}
			})
			if decision != core.ReviewNone {
				s.finishReview(reviewID, decision)
			}
			if len(data) > 0 {
				if p, _, ok := s.agents.Get(id); ok {
					_ = p.Write(data)
				}
			}
			if terminalHandled && terminalID != "" {
				s.refreshAgentView(terminalID)
			}
			if layoutChanged || in.Key == "<CR>" || terminalHandled && (in.Key == "a" || in.Key == "A" || in.Key == "ф" || in.Key == "Ф") {
				s.resizeAgents()
			}
		}
		return nil, nil
	})

	m.Handle(proto.MethodInputMouse, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.InputMouse
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		action, ok := actionFromName(in.Action)
		if !ok {
			return nil, nil
		}
		var terminalID string
		var forward *core.TerminalMouse
		s.input(cc, func(c *core.Core) {
			if _, review := c.ActiveReview(); !review {
				c.Mouse(core.Mouse{X: in.X, Y: in.Y, Action: action})
				if action == core.WheelUp || action == core.WheelDown {
					if ev, ok := c.TakeTerminalMouse(); ok {
						forward = &ev
					} else {
						terminalID, _ = c.ActiveTerminal()
					}
				}
			}
		})
		if forward != nil {
			if p, _, ok := s.agents.Get(forward.ID); ok {
				_ = p.Write(term.MouseBytes(forward.X, forward.Y, forward.Up, forward.SGR))
			}
		}
		if terminalID != "" {
			s.refreshAgentView(terminalID)
		}
		s.resizeAgents()
		return nil, nil
	})

	m.Handle(proto.MethodInputPaste, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.InputPaste
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		s.input(cc, func(c *core.Core) {
			_, terminal := c.ActiveTerminal()
			_, review := c.ActiveReview()
			if !terminal && !review {
				c.Paste(in.Start)
			}
		})
		return nil, nil
	})

	s.registerAgents(m)
	s.registerSelection(m)
	s.registerLSP(m)
	s.registerGit(m)
}

// input runs a key, mouse or paste event and handles the detach/quit flags it
// may set.
func (s *Session) input(cc *clientConn, fn func(*core.Core)) {
	var detach, quit bool
	if !s.run(func(c *core.Core) {
		fn(c)
		detach = c.Detach()
		if detach {
			c.ClearDetach()
		}
		quit = c.Quit()
	}) {
		return
	}
	if detach {
		_ = cc.conn.Notify(proto.MethodSessionDetach, nil)
		cc.close()
	}
	if quit {
		s.stop(nil)
	}
}

// broadcast sends an event to the connections that subscribed to it.
func (s *Session) broadcast(method string, params any) {
	s.mu.Lock()
	list := make([]*clientConn, 0, len(s.clients))
	for cc := range s.clients {
		if cc.wants(method) {
			list = append(list, cc)
		}
	}
	s.mu.Unlock()
	for _, cc := range list {
		_ = cc.conn.Notify(method, params)
	}
}

func wireBuffer(b core.BufferInfo) proto.BufferInfo {
	return proto.BufferInfo{Path: b.Path, Name: b.Name, Dirty: b.Dirty, Version: b.Version}
}
