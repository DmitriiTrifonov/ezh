package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/dap"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

// debugSession is one live adapter connection. All fields except client are
// owned by the single debugger worker goroutine.
type debugSession struct {
	name        string
	client      *dap.Client
	breakpoints map[string][]int
	threadID    int
}

// serveDebug owns the adapter. Requests come from the core loop; events come
// from the adapter's read loop. No adapter call ever runs on the core
// goroutine (docs/ARCHITECTURE.md, section 8.1).
func (s *Session) serveDebug() {
	var ds *debugSession
	defer func() {
		if ds != nil {
			ds.client.Close()
		}
	}()
	for {
		var events <-chan dap.Event
		if ds != nil {
			events = ds.client.Events()
		}
		select {
		case <-s.ctx.Done():
			return
		case <-s.quit:
			return
		case req := <-s.debugReqs:
			ds = s.handleDebugRequest(ds, req)
		case ev, ok := <-events:
			if !ok {
				s.debugEnded("debug adapter disconnected")
				ds = nil
				continue
			}
			ds = s.handleDebugEvent(ds, ev)
		}
	}
}

func (s *Session) handleDebugRequest(ds *debugSession, req core.DebugRequest) *debugSession {
	switch req.Kind {
	case core.DebugStart:
		if ds != nil {
			s.debugDisconnect(ds)
		}
		return s.debugStart(req)
	case core.DebugStop:
		if ds != nil {
			s.debugDisconnect(ds)
		}
		s.debugEnded("stopped")
		return nil
	case core.DebugSetBreakpoints:
		if ds == nil {
			return nil
		}
		s.debugSetBreakpoints(ds, req)
	case core.DebugContinue:
		if ds == nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
		err := ds.client.Continue(ctx, ds.threadID)
		cancel()
		if err != nil {
			s.debugWarn(ds, "continue: "+err.Error())
		}
	case core.DebugPause:
		if ds == nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
		err := ds.client.Pause(ctx, ds.threadID)
		cancel()
		if err != nil {
			s.debugWarn(ds, "pause: "+err.Error())
		}
	case core.DebugStepOver, core.DebugStepInto, core.DebugStepOut:
		if ds == nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
		var err error
		switch req.Kind {
		case core.DebugStepOver:
			err = ds.client.Next(ctx, ds.threadID)
		case core.DebugStepInto:
			err = ds.client.StepIn(ctx, ds.threadID)
		case core.DebugStepOut:
			err = ds.client.StepOut(ctx, ds.threadID)
		}
		cancel()
		if err != nil {
			s.debugWarn(ds, "step: "+err.Error())
		}
	case core.DebugSelectFrame:
		if ds == nil {
			return nil
		}
		s.loadFrame(ds, req.FrameID)
	case core.DebugExpand:
		if ds == nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
		vars, err := ds.client.Variables(ctx, req.Reference)
		cancel()
		if err != nil {
			if req.VarsReply != nil {
				req.VarsReply <- nil
			}
			s.debugWarn(ds, "variables: "+err.Error())
			return ds
		}
		converted := convertVariables(vars)
		if req.VarsReply != nil {
			req.VarsReply <- append([]core.DebugVariable(nil), converted...)
		}
		if s.run(func(c *core.Core) { c.SetDebugChildren(req.Reference, converted) }) {
			s.broadcastDebug()
		}
	case core.DebugEvaluate:
		if ds == nil {
			if req.Reply != nil {
				req.Reply <- core.DebugReply{Err: "no debug session"}
			}
			return nil
		}
		ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
		value, err := ds.client.Evaluate(ctx, req.Expr, req.FrameID)
		cancel()
		if err != nil {
			if req.Reply != nil {
				req.Reply <- core.DebugReply{Err: err.Error()}
			}
			s.debugWarn(ds, "evaluate: "+err.Error())
			return ds
		}
		if req.Reply != nil {
			req.Reply <- core.DebugReply{Value: value.Value}
		}
		s.run(func(c *core.Core) { c.ShowDebugValue(req.Expr, value.Value) })
	}
	return ds
}

func (s *Session) debugStart(req core.DebugRequest) *debugSession {
	name, dbg, ok := s.debuggerForPath(req.Path)
	if !ok {
		s.debugFailed(fmt.Sprintf("no debugger configured for %s", filepath.Ext(req.Path)))
		return nil
	}
	if len(dbg.Command) == 0 {
		s.debugFailed("debugger " + name + " has no command")
		return nil
	}
	s.run(func(c *core.Core) { c.DebugStarting(name) })
	ctx, cancel := context.WithTimeout(s.ctx, 2*time.Minute)
	defer cancel()

	dir := canonicalPath(s.dir)
	file := canonicalPath(req.Path)
	client, err := dap.Start(ctx, dap.Options{
		Name: name, Command: dbg.Command, Dir: dir, Transport: dbg.Transport,
		OnLog: func(message string) {
			if strings.Contains(message, "listening at") {
				return
			}
			fmt.Fprintf(os.Stderr, "ezh: dap %s: %s\n", name, message)
		},
	})
	if err != nil {
		s.debugFailed(err.Error())
		return nil
	}
	command := dbg.Request
	args := cloneArgs(dbg.Launch)
	if command == "attach" {
		args = cloneArgs(dbg.Attach)
	}
	if req.Program != "" {
		args["program"] = req.Program
	}
	for key, value := range args {
		if text, ok := value.(string); ok {
			args[key] = expandDebugPath(text, file, dir)
		}
	}
	if _, ok := args["cwd"]; !ok && dir != "" {
		args["cwd"] = dir
	}
	launch, err := client.Launch(command, args)
	if err != nil {
		client.Close()
		s.debugFailed(err.Error())
		return nil
	}
	ds := &debugSession{name: name, client: client, breakpoints: make(map[string][]int, len(req.Breakpoints))}
	for path, lines := range req.Breakpoints {
		ds.breakpoints[canonicalPath(path)] = lines
	}
	if err := s.debugConfigure(ctx, ds); err != nil {
		client.Close()
		s.debugFailed(err.Error())
		return nil
	}
	select {
	case resp := <-launch:
		if !resp.Success {
			client.Close()
			s.debugFailed("launch: " + resp.Message)
			return nil
		}
	case <-time.After(2 * time.Second):
		// Some adapters answer launch only when the program stops; keep going.
	case <-s.ctx.Done():
		client.Close()
		return nil
	}
	s.run(func(c *core.Core) { c.DebugRunning() })
	s.broadcastDebug()
	return ds
}

// debugConfigure waits for the initialized event, installs breakpoints and
// sends configurationDone.
func (s *Session) debugConfigure(ctx context.Context, ds *debugSession) error {
	timer := time.NewTimer(90 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return errors.New("adapter did not send the initialized event")
		case ev, ok := <-ds.client.Events():
			if !ok {
				return errors.New("debug adapter disconnected")
			}
			switch ev.Event {
			case "initialized":
				for _, path := range sortedPaths(ds.breakpoints) {
					s.debugSetBreakpointsFor(ctx, ds, path, ds.breakpoints[path])
				}
				if ds.client.Capabilities().SupportsConfigurationDoneRequest {
					if err := ds.client.ConfigurationDone(ctx); err != nil {
						return fmt.Errorf("configurationDone: %w", err)
					}
				}
				return nil
			case "output":
				var out dap.Output
				if json.Unmarshal(ev.Body, &out) == nil && out.Output != "" {
					s.run(func(c *core.Core) { c.AppendDebugOutput(out.Output) })
				}
			case "terminated":
				return errors.New("the program exited before it started")
			}
		}
	}
}

func (s *Session) debugSetBreakpoints(ds *debugSession, req core.DebugRequest) {
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	if req.Clear {
		for _, path := range sortedPaths(ds.breakpoints) {
			s.debugSetBreakpointsFor(ctx, ds, path, nil)
		}
		ds.breakpoints = make(map[string][]int)
		return
	}
	if req.Path == "" {
		return
	}
	path := canonicalPath(req.Path)
	lines := append([]int(nil), req.Lines...)
	if len(lines) == 0 {
		delete(ds.breakpoints, path)
	} else {
		ds.breakpoints[path] = lines
	}
	s.debugSetBreakpointsFor(ctx, ds, path, lines)
}

func (s *Session) debugSetBreakpointsFor(ctx context.Context, ds *debugSession, path string, lines []int) {
	if _, err := ds.client.SetBreakpoints(ctx, path, lines); err != nil {
		s.debugWarn(ds, "setBreakpoints: "+err.Error())
	}
}

func (s *Session) handleDebugEvent(ds *debugSession, ev dap.Event) *debugSession {
	if ds == nil {
		return nil
	}
	switch ev.Event {
	case "stopped":
		var stopped dap.Stopped
		if err := json.Unmarshal(ev.Body, &stopped); err != nil {
			s.debugWarn(ds, "stopped event: "+err.Error())
			return ds
		}
		if stopped.ThreadID != 0 {
			ds.threadID = stopped.ThreadID
		}
		snapshot, err := s.debugSnapshot(ds, stopped)
		if err != nil {
			s.debugWarn(ds, err.Error())
			return ds
		}
		if s.run(func(c *core.Core) { c.SetDebugPaused(snapshot) }) {
			s.broadcastDebug()
		}
	case "continued":
		ds.threadID = 0
		if s.run(func(c *core.Core) { c.DebugContinued() }) {
			s.broadcastDebug()
		}
	case "terminated", "exited":
		s.run(func(c *core.Core) { c.DebugTerminated("program exited") })
		s.broadcastDebug()
		ds.client.Close()
		return nil
	case "output":
		var out dap.Output
		if json.Unmarshal(ev.Body, &out) == nil && out.Output != "" {
			s.run(func(c *core.Core) { c.AppendDebugOutput(out.Output) })
		}
	}
	return ds
}

func (s *Session) debugSnapshot(ds *debugSession, stopped dap.Stopped) (core.DebugSnapshot, error) {
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	threadID := stopped.ThreadID
	if threadID == 0 {
		threads, err := ds.client.Threads(ctx)
		if err != nil {
			return core.DebugSnapshot{}, fmt.Errorf("threads: %w", err)
		}
		if len(threads) > 0 {
			threadID = threads[0].ID
		}
	}
	ds.threadID = threadID
	snapshot := core.DebugSnapshot{Reason: stopped.Reason, ThreadID: threadID}
	if threadID == 0 {
		return snapshot, errors.New("the adapter reported no threads")
	}
	frames, err := ds.client.StackTrace(ctx, threadID)
	if err != nil {
		return snapshot, fmt.Errorf("stackTrace: %w", err)
	}
	for _, frame := range frames {
		out := core.DebugFrame{ID: frame.ID, Name: frame.Name, Line: frame.Line, Column: frame.Column}
		if frame.Source != nil {
			out.Path = frame.Source.Path
		}
		snapshot.Frames = append(snapshot.Frames, out)
	}
	if len(snapshot.Frames) == 0 {
		return snapshot, nil
	}
	snapshot.FrameID = snapshot.Frames[0].ID
	scopes, variables, err := s.debugVars(ctx, ds, snapshot.FrameID)
	if err != nil {
		s.debugWarn(ds, err.Error())
		return snapshot, nil
	}
	snapshot.Scopes = scopes
	snapshot.Variables = variables
	return snapshot, nil
}

func (s *Session) debugVars(ctx context.Context, ds *debugSession, frameID int) ([]core.DebugScope, map[int][]core.DebugVariable, error) {
	scopes, err := ds.client.Scopes(ctx, frameID)
	if err != nil {
		return nil, nil, fmt.Errorf("scopes: %w", err)
	}
	out := make([]core.DebugScope, 0, len(scopes))
	variables := make(map[int][]core.DebugVariable, len(scopes))
	for _, scope := range scopes {
		out = append(out, core.DebugScope{Name: scope.Name, Reference: scope.VariablesReference, Expensive: scope.Expensive})
		vars, err := ds.client.Variables(ctx, scope.VariablesReference)
		if err != nil {
			return out, variables, fmt.Errorf("variables: %w", err)
		}
		variables[scope.VariablesReference] = convertVariables(vars)
	}
	return out, variables, nil
}

func (s *Session) loadFrame(ds *debugSession, frameID int) {
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	scopes, variables, err := s.debugVars(ctx, ds, frameID)
	if err != nil {
		s.debugWarn(ds, err.Error())
		return
	}
	if s.run(func(c *core.Core) { c.SetDebugFrameData(frameID, scopes, variables) }) {
		s.broadcastDebug()
	}
}

func (s *Session) debugDisconnect(ds *debugSession) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = ds.client.Disconnect(ctx, true)
	ds.client.Close()
}

func (s *Session) debugEnded(reason string) {
	s.run(func(c *core.Core) { c.DebugTerminated(reason) })
	s.broadcastDebug()
}

func (s *Session) debugFailed(message string) {
	s.run(func(c *core.Core) { c.DebugFailed(message) })
	s.broadcastDebug()
}

func (s *Session) debugWarn(ds *debugSession, message string) {
	name := "debug"
	if ds != nil && ds.name != "" {
		name = ds.name
	}
	s.run(func(c *core.Core) { c.Warn(name + ": " + message) })
}

func (s *Session) debuggerForPath(path string) (string, config.Debugger, bool) {
	ext := filepath.Ext(path)
	if ext == "" {
		return "", config.Debugger{}, false
	}
	bestName, bestLen := "", 0
	for name, dbg := range s.opts.Debuggers {
		for _, candidate := range dbg.Extensions {
			if candidate == ext && len(candidate) > bestLen {
				bestName, bestLen = name, len(candidate)
			}
		}
	}
	if bestName == "" {
		return "", config.Debugger{}, false
	}
	return bestName, s.opts.Debuggers[bestName], true
}

func cloneArgs(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

// expandDebugPath resolves the launch placeholders ${file}, ${fileDir} and
// ${workspace}. Adapters such as dlv treat a Go file and its directory
// differently, so the default program is the active file, not the project.
func canonicalPath(path string) string {
	if path == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

func expandDebugPath(value, file, workspace string) string {
	value = strings.ReplaceAll(value, "${file}", file)
	value = strings.ReplaceAll(value, "${fileDir}", filepath.Dir(file))
	value = strings.ReplaceAll(value, "${workspace}", workspace)
	return value
}

func sortedPaths(m map[string][]int) []string {
	paths := make([]string, 0, len(m))
	for path := range m {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

func convertVariables(vars []dap.Variable) []core.DebugVariable {
	out := make([]core.DebugVariable, 0, len(vars))
	for _, variable := range vars {
		out = append(out, core.DebugVariable{
			Name: variable.Name, Value: variable.Value, Type: variable.Type,
			Reference: variable.VariablesReference,
		})
	}
	return out
}

func wireDebug(info core.DebugInfo) proto.DebugStatusResult {
	out := proto.DebugStatusResult{
		State: string(info.State), Reason: info.Reason, ThreadID: info.ThreadID,
		FrameID: info.FrameID, Output: append([]string(nil), info.Output...),
	}
	if out.State == "" {
		out.State = string(core.DebugIdle)
	}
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
	for _, point := range info.Breakpoints {
		out.Breakpoints = append(out.Breakpoints, proto.DebugBreakpoint{Path: point.Path, Line: point.Line})
	}
	return out
}

func (s *Session) broadcastDebug() {
	var status proto.DebugStatusResult
	_, ok := s.call(func(c *core.Core) any {
		status = wireDebug(c.DebugInfo())
		return nil
	})
	if !ok {
		return
	}
	s.broadcast(proto.MethodDebugChanged, proto.DebugChanged{Status: status})
	s.invalidateClients()
}
