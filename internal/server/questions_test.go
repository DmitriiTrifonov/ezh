package server

import (
	"context"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

func TestAgentAskQuestion(t *testing.T) {
	opt, _, _, cleanup := newTestSession(t, "one\n")
	defer cleanup()
	agent := dialSession(t, opt.Paths, opt.Name)
	defer agent.Close()
	initAgent(t, agent, "kimi")

	type answer struct {
		res proto.UIAskResult
		err error
	}
	got := make(chan answer, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var res proto.UIAskResult
		err := agent.Call(ctx, proto.MethodUIAsk, proto.UIAskParams{
			Question: "Which database?", Options: []string{"sqlite", "postgres"},
		}, &res)
		got <- answer{res, err}
	}()

	tui := dialSession(t, opt.Paths, opt.Name)
	defer tui.Close()
	initialize(t, tui)
	frames := attachTUI(t, tui, 100, 14, "")
	waitForFrame(t, frames, "Agent asks (1)")
	notify(t, tui, proto.MethodInputKey, proto.InputKey{Key: "2"})
	select {
	case a := <-got:
		if a.err != nil {
			t.Fatal(a.err)
		}
		if a.res.Answer != "postgres" || a.res.Index != 1 || a.res.Cancelled {
			t.Fatalf("answer = %+v", a.res)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ui.ask did not return")
	}
}

func TestAgentAskQuestionCustomAnswer(t *testing.T) {
	opt, _, _, cleanup := newTestSession(t, "one\n")
	defer cleanup()
	agent := dialSession(t, opt.Paths, opt.Name)
	defer agent.Close()
	initAgent(t, agent, "kimi")

	type answer struct {
		res proto.UIAskResult
		err error
	}
	got := make(chan answer, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var res proto.UIAskResult
		err := agent.Call(ctx, proto.MethodUIAsk, proto.UIAskParams{
			Question: "Which database?", Options: []string{"sqlite", "postgres"},
		}, &res)
		got <- answer{res, err}
	}()

	tui := dialSession(t, opt.Paths, opt.Name)
	defer tui.Close()
	initialize(t, tui)
	frames := attachTUI(t, tui, 100, 14, "")
	waitForFrame(t, frames, "Other (type custom answer)")
	notify(t, tui, proto.MethodInputKey, proto.InputKey{Key: "3"})
	notify(t, tui, proto.MethodInputPasteText, proto.InputPasteText{Text: "duckdb"})
	notify(t, tui, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
	select {
	case a := <-got:
		if a.err != nil {
			t.Fatal(a.err)
		}
		if a.res.Answer != "duckdb" || a.res.Index != -1 || a.res.Cancelled {
			t.Fatalf("custom answer = %+v", a.res)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ui.ask did not return")
	}
}

func TestAgentNotifyWhenDetached(t *testing.T) {
	var (
		title, body string
		notified    = make(chan struct{}, 1)
	)
	opt, _, _, cleanup := newTestSessionWith(t, "one\n", func(o *Options) {
		o.Notify = func(t, b string) {
			title, body = t, b
			select {
			case notified <- struct{}{}:
			default:
			}
		}
	})
	defer cleanup()
	agent := dialSession(t, opt.Paths, opt.Name)
	defer agent.Close()
	initAgent(t, agent, "kimi")
	callT[bool](t, agent, proto.MethodUINotify, proto.UINotifyParams{
		Title: "build", Body: "all green",
	})
	select {
	case <-notified:
	case <-time.After(3 * time.Second):
		t.Fatal("desktop notification was not called")
	}
	if title != "build" || body != "all green" {
		t.Fatalf("notification %q %q", title, body)
	}
	// While a client is attached the editor message is enough.
	tui := dialSession(t, opt.Paths, opt.Name)
	defer tui.Close()
	initialize(t, tui)
	attachTUI(t, tui, 80, 12, "")
	callT[bool](t, agent, proto.MethodUINotify, proto.UINotifyParams{Body: "attached"})
	select {
	case <-notified:
		t.Fatal("notification fired while a client was attached")
	case <-time.After(100 * time.Millisecond):
	}
}
