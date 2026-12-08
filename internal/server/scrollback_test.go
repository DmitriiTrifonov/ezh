package server

import (
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

func TestAgentScrollbackMouseAndKeys(t *testing.T) {
	opt, sess, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 100, 12, "")

	started := callT[proto.AgentRunResult](t, cli, proto.MethodAgentRun, proto.AgentRunParams{Command: []string{
		"/bin/sh", "-c", `printf 'history-00\nhistory-01\nhistory-02\nhistory-03\nhistory-04\nhistory-05\nhistory-06\nhistory-07\nhistory-08\nhistory-09\nhistory-10\nhistory-11\nhistory-12\nhistory-13\nhistory-14\nhistory-15\nhistory-16\nhistory-17\nhistory-18\nhistory-19\n'; sleep 30`,
	}})
	id := started.Agent.ID
	waitForFrame(t, frames, "history-19")
	drainAgentFrames(frames)

	notify(t, cli, proto.MethodInputMouse, proto.InputMouse{X: 99, Y: 0, Action: "wheel_up"})
	waitForFrame(t, frames, "SCROLLBACK")
	if top := agentViewport(t, sess, id); top < 0 {
		t.Fatal("mouse wheel did not enter scrollback")
	}

	drainAgentFrames(frames)
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<S-PgUp>"})
	waitForFrame(t, frames, "history-00")
	if top := agentViewport(t, sess, id); top != 0 {
		t.Fatalf("viewport after Shift-PgUp = %d, want 0", top)
	}
}

func TestAgentWheelForwardedWhenAppTracksMouse(t *testing.T) {
	opt, sess, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 100, 12, "")

	started := callT[proto.AgentRunResult](t, cli, proto.MethodAgentRun, proto.AgentRunParams{Command: []string{
		"/bin/sh", "-c", `stty -icanon -echo; printf '\033[?1000h\033[?1006hready\n'; dd bs=1 count=1 2>/dev/null | od -An -tx1; sleep 30`,
	}})
	id := started.Agent.ID
	waitForFrame(t, frames, "ready")
	drainAgentFrames(frames)

	// The app asked for SGR mouse reports: the wheel becomes one, and ezh does
	// not enter its own (necessarily empty, alternate-screen) scrollback. The
	// trailing sleep keeps the panel alive long enough to see the forwarded
	// byte, since an agent's panel now closes as soon as its process exits.
	notify(t, cli, proto.MethodInputMouse, proto.InputMouse{X: 99, Y: 0, Action: "wheel_up"})
	waitForFrame(t, frames, "1b")
	if top := agentViewport(t, sess, id); top != -1 {
		t.Fatalf("wheel also scrolled ezh history: %d", top)
	}
}

func drainAgentFrames(frames <-chan proto.Frame) {
	for len(frames) > 0 {
		<-frames
	}
}

func agentViewport(t *testing.T, sess *Session, id string) int {
	t.Helper()
	v, ok := sess.call(func(c *core.Core) any {
		top, _ := c.TerminalViewport(id)
		return top
	})
	if !ok {
		t.Fatal("session stopped")
	}
	return v.(int)
}
