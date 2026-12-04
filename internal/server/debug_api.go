package server

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
)

// registerDebug installs the debug.* Core API. The debugger worker owns the
// adapter, so these handlers only touch core state or wait on a reply channel.
func (s *Session) registerDebug(m *rpc.Mux) {
	m.Handle(proto.MethodDebugStatus, func(context.Context, json.RawMessage) (any, *rpc.Error) {
		return s.debugStatusResult()
	})

	m.Handle(proto.MethodDebugBreakpoints, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.DebugBreakpointsParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		var setErr error
		if !s.run(func(c *core.Core) {
			if in.Path != "" {
				setErr = c.SetDebugBreakpoints(in.Path, in.Lines)
			}
		}) {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		if setErr != nil {
			return nil, rpc.InvalidParams(setErr)
		}
		v, ok := s.call(func(c *core.Core) any {
			info := c.DebugInfo()
			out := proto.DebugBreakpointsResult{Breakpoints: make([]proto.DebugBreakpoint, 0, len(info.Breakpoints))}
			for _, point := range info.Breakpoints {
				out.Breakpoints = append(out.Breakpoints, proto.DebugBreakpoint{Path: point.Path, Line: point.Line})
			}
			return out
		})
		if !ok {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		return v, nil
	})

	m.Handle(proto.MethodDebugStart, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.DebugStartParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		var startErr error
		if !s.run(func(c *core.Core) { startErr = c.StartDebug(in.Program) }) {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		if startErr != nil {
			return nil, rpc.InvalidParams(startErr)
		}
		return s.debugStatusResult()
	})

	m.Handle(proto.MethodDebugStop, func(context.Context, json.RawMessage) (any, *rpc.Error) {
		var stopErr error
		if !s.run(func(c *core.Core) { stopErr = c.StopDebug() }) {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		if stopErr != nil {
			return nil, rpc.InvalidParams(stopErr)
		}
		return s.debugStatusResult()
	})

	m.Handle(proto.MethodDebugContinue, func(context.Context, json.RawMessage) (any, *rpc.Error) {
		var err error
		if !s.run(func(c *core.Core) { err = c.ContinueDebug() }) {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		if err != nil {
			return nil, rpc.InvalidParams(err)
		}
		return s.debugStatusResult()
	})

	m.Handle(proto.MethodDebugStep, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.DebugStepParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		var stepErr error
		if !s.run(func(c *core.Core) {
			if in.Kind == "pause" {
				stepErr = c.PauseDebug()
			} else {
				stepErr = c.StepDebug(in.Kind)
			}
		}) {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		if stepErr != nil {
			return nil, rpc.InvalidParams(stepErr)
		}
		return s.debugStatusResult()
	})

	m.Handle(proto.MethodDebugStack, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.DebugStackParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		v, ok := s.call(func(c *core.Core) any {
			info := c.DebugInfo()
			if in.FrameID != 0 && in.FrameID != info.FrameID {
				_ = c.SelectDebugFrame(in.FrameID)
			}
			out := proto.DebugStackResult{Frames: make([]proto.DebugFrame, 0, len(info.Frames))}
			for _, frame := range info.Frames {
				out.Frames = append(out.Frames, proto.DebugFrame{
					ID: frame.ID, Name: frame.Name, Path: frame.Path, Line: frame.Line, Column: frame.Column,
				})
			}
			for _, scope := range info.Scopes {
				out.Scopes = append(out.Scopes, proto.DebugScope{
					Name: scope.Name, Reference: scope.Reference, Expensive: scope.Expensive,
				})
			}
			return out
		})
		if !ok {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		return v, nil
	})

	m.Handle(proto.MethodDebugVariables, func(ctx context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.DebugVariablesParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		var reply <-chan []core.DebugVariable
		var queueErr error
		if !s.run(func(c *core.Core) { reply, queueErr = c.QueueDebugVariables(in.Reference) }) {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		if queueErr != nil {
			return nil, rpc.InvalidParams(queueErr)
		}
		select {
		case vars := <-reply:
			out := proto.DebugVariablesResult{Variables: make([]proto.DebugVariable, 0, len(vars))}
			for _, variable := range vars {
				out.Variables = append(out.Variables, proto.DebugVariable{
					Name: variable.Name, Value: variable.Value, Type: variable.Type, Reference: variable.Reference,
				})
			}
			return out, nil
		case <-ctx.Done():
			return nil, rpc.Internal(ctx.Err())
		case <-s.quit:
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
	})

	m.Handle(proto.MethodDebugEvaluate, func(ctx context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.DebugEvaluateParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		var reply <-chan core.DebugReply
		var queueErr error
		if !s.run(func(c *core.Core) { reply, queueErr = c.QueueDebugEvaluate(in.Expression) }) {
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
		if queueErr != nil {
			return nil, rpc.InvalidParams(queueErr)
		}
		select {
		case result := <-reply:
			if result.Err != "" {
				return nil, rpc.InvalidParams(errors.New(result.Err))
			}
			return proto.DebugEvaluateResult{Value: result.Value}, nil
		case <-ctx.Done():
			return nil, rpc.Internal(ctx.Err())
		case <-s.quit:
			return nil, rpc.Internal(errors.New("session is stopping"))
		}
	})
}

func (s *Session) debugStatusResult() (any, *rpc.Error) {
	v, ok := s.call(func(c *core.Core) any { return wireDebug(c.DebugInfo()) })
	if !ok {
		return nil, rpc.Internal(errors.New("session is stopping"))
	}
	return v, nil
}
