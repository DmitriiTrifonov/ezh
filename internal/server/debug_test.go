package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
)

func TestDebugFlow(t *testing.T) {
	if slices.Contains(os.Args, "fake") {
		fakeDAP()
		return
	}
	path := t.TempDir() + "/main.go"
	if err := os.WriteFile(path, []byte("package main\n\nfunc main() {\n\tx := 42\n\t_ = x\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EZH_DAP_FAKE_PATH", path)
	opt, _, _, cleanup := newTestSessionWith(t, "package main\n\nfunc main() {\n\tx := 42\n\t_ = x\n}\n", func(opt *Options) {
		opt.Debuggers = map[string]config.Debugger{
			"test": {
				Extensions: []string{".go"},
				Command:    []string{os.Args[0], "-test.run=TestDebugFlow", "--", "fake"},
				Transport:  "stdio",
				Request:    "launch",
				Launch:     map[string]any{"program": "."},
			},
		}
	})
	defer cleanup()

	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	events := make(chan proto.DebugChanged, 32)
	cli.Handle(proto.MethodDebugChanged, func(raw json.RawMessage) {
		var ev proto.DebugChanged
		if json.Unmarshal(raw, &ev) == nil {
			select {
			case events <- ev:
			default:
			}
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := cli.Call(ctx, proto.MethodEventsSubscribe, proto.SubscribeParams{Events: []string{proto.MethodDebugChanged}}, nil); err != nil {
		t.Fatal(err)
	}

	points := callT[proto.DebugBreakpointsResult](t, cli, proto.MethodDebugBreakpoints, proto.DebugBreakpointsParams{Path: path, Lines: []int{4}})
	if len(points.Breakpoints) != 1 || points.Breakpoints[0].Line != 4 {
		t.Fatalf("breakpoints %+v", points.Breakpoints)
	}

	callT[proto.DebugStatusResult](t, cli, proto.MethodDebugStart, proto.DebugStartParams{})
	status := waitDebug(t, cli, "paused")
	if len(status.Frames) < 1 || status.Frames[0].Line != 4 || status.Frames[0].Name != "main.main" {
		t.Fatalf("frames %+v", status.Frames)
	}
	if status.Reason != "breakpoint" || status.ThreadID != 1 {
		t.Fatalf("status %+v", status)
	}
	if len(status.Scopes) != 1 || status.Scopes[0].Name != "Locals" {
		t.Fatalf("scopes %+v", status.Scopes)
	}
	vars := callT[proto.DebugVariablesResult](t, cli, proto.MethodDebugVariables, proto.DebugVariablesParams{Reference: status.Scopes[0].Reference})
	if len(vars.Variables) != 2 || vars.Variables[0].Name != "x" || vars.Variables[0].Value != "42" {
		t.Fatalf("variables %+v", vars.Variables)
	}
	eval := callT[proto.DebugEvaluateResult](t, cli, proto.MethodDebugEvaluate, proto.DebugEvaluateParams{Expression: "x + 1"})
	if eval.Value != "42" {
		t.Fatalf("evaluate %+v", eval)
	}
	stack := callT[proto.DebugStackResult](t, cli, proto.MethodDebugStack, proto.DebugStackParams{})
	if len(stack.Frames) != 2 || stack.Frames[1].Name != "runtime.main" {
		t.Fatalf("stack %+v", stack.Frames)
	}

	callT[proto.DebugStatusResult](t, cli, proto.MethodDebugStep, proto.DebugStepParams{Kind: "over"})
	next := waitDebugLine(t, cli, 5)
	if next.State != "paused" || next.Frames[0].Line != 5 {
		t.Fatalf("after step %+v", next)
	}

	callT[proto.DebugStatusResult](t, cli, proto.MethodDebugStop, struct{}{})
	final := waitDebug(t, cli, "terminated")
	if final.State != "terminated" {
		t.Fatalf("final status %+v", final)
	}

	sawPaused := false
	deadline := time.After(time.Second)
	for !sawPaused {
		select {
		case ev := <-events:
			sawPaused = ev.Status.State == "paused"
		case <-deadline:
			t.Fatal("no debug.changed paused event")
		}
	}
}

func waitDebug(t *testing.T, cli *rpcClient, state string) proto.DebugStatusResult {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		status := callT[proto.DebugStatusResult](t, cli, proto.MethodDebugStatus, struct{}{})
		if status.State == state {
			return status
		}
		if status.State == "terminated" && state != "terminated" {
			t.Fatalf("debugger terminated early: %+v", status)
		}
		if time.Now().After(deadline) {
			t.Fatalf("debugger did not reach %q: %+v", state, status)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitDebugLine(t *testing.T, cli *rpcClient, line int) proto.DebugStatusResult {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		status := callT[proto.DebugStatusResult](t, cli, proto.MethodDebugStatus, struct{}{})
		if status.State == "paused" && len(status.Frames) > 0 && status.Frames[0].Line == line {
			return status
		}
		if time.Now().After(deadline) {
			t.Fatalf("debugger did not stop at line %d: %+v", line, status)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// rpcClient aliases the concrete client type so the helpers read cleanly.
type rpcClient = rpc.Client

// fakeDAP is a minimal stdio adapter used by TestDebugFlow.
func fakeDAP() {
	in := bufio.NewReader(os.Stdin)
	out := bufio.NewWriter(os.Stdout)
	path := os.Getenv("EZH_DAP_FAKE_PATH")
	seq := 0
	line := 4
	nextSeq := func() int { seq++; return seq }
	read := func() map[string]any {
		body, err := readDAPFrame(in)
		if err != nil {
			os.Exit(0)
		}
		var msg map[string]any
		if json.Unmarshal(body, &msg) != nil {
			os.Exit(1)
		}
		return msg
	}
	write := func(v any) {
		data, _ := json.Marshal(v)
		_, _ = io.WriteString(out, "Content-Length: "+strconv.Itoa(len(data))+"\r\n\r\n")
		_, _ = out.Write(data)
		_ = out.Flush()
	}
	respond := func(req map[string]any, body any) {
		write(map[string]any{"seq": nextSeq(), "type": "response", "request_seq": req["seq"], "success": true, "command": req["command"], "body": body})
	}
	event := func(name string, body any) {
		write(map[string]any{"seq": nextSeq(), "type": "event", "event": name, "body": body})
	}
	for {
		req := read()
		switch req["command"] {
		case "initialize":
			respond(req, map[string]any{"supportsConfigurationDoneRequest": true})
		case "launch":
			respond(req, nil)
			event("initialized", map[string]any{})
		case "setBreakpoints":
			respond(req, map[string]any{"breakpoints": []map[string]any{{"verified": true, "line": line}}})
		case "configurationDone":
			respond(req, nil)
			event("output", map[string]any{"category": "stdout", "output": "hello\n"})
			event("stopped", map[string]any{"reason": "breakpoint", "threadId": 1})
		case "threads":
			respond(req, map[string]any{"threads": []map[string]any{{"id": 1, "name": "main"}}})
		case "stackTrace":
			respond(req, map[string]any{"stackFrames": []map[string]any{
				{"id": 1, "name": "main.main", "source": map[string]any{"path": path}, "line": line, "column": 2},
				{"id": 2, "name": "runtime.main", "source": map[string]any{"path": path}, "line": 1, "column": 1},
			}})
		case "scopes":
			respond(req, map[string]any{"scopes": []map[string]any{{"name": "Locals", "variablesReference": 100}}})
		case "variables":
			respond(req, map[string]any{"variables": []map[string]any{
				{"name": "x", "value": "42", "type": "int"},
				{"name": "s", "value": `"hi"`, "type": "string"},
			}})
		case "evaluate":
			respond(req, map[string]any{"result": "42", "type": "int", "variablesReference": 0})
		case "next":
			respond(req, nil)
			line++
			event("continued", map[string]any{"threadId": 1})
			event("stopped", map[string]any{"reason": "step", "threadId": 1})
		case "disconnect":
			respond(req, nil)
			return
		default:
			respond(req, nil)
		}
	}
}

func readDAPFrame(r *bufio.Reader) ([]byte, error) {
	length := -1
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = line[:len(line)-1]
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			length, _ = strconv.Atoi(strings.TrimSpace(value))
		}
	}
	if length < 0 {
		return nil, io.ErrUnexpectedEOF
	}
	body := make([]byte, length)
	_, err := io.ReadFull(r, body)
	return body, err
}
