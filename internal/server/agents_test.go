package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
)

func attachTUI(t *testing.T, cli *rpc.Client, width, height int, watch string) <-chan proto.Frame {
	t.Helper()
	frames := make(chan proto.Frame, 4096)
	cli.Handle(proto.MethodUIFrame, func(p json.RawMessage) {
		var f proto.Frame
		if json.Unmarshal(p, &f) == nil {
			select {
			case frames <- f:
			default:
			}
		}
	})
	callT[bool](t, cli, proto.MethodUIAttach, proto.AttachParams{
		Width: width, Height: height, WatchAgent: watch,
	})
	return frames
}

func agentStopped(t *testing.T, cli *rpc.Client, id string) proto.AgentInfo {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		list := callT[proto.AgentListResult](t, cli, proto.MethodAgentList, struct{}{})
		for _, a := range list.Agents {
			if a.ID == id && !a.Running {
				return a
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("agent %s did not stop: %+v", id, list.Agents)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAgentRunInWorktree(t *testing.T) {
	opt, _, cleanup := newGitTestSession(t)
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	started := callT[proto.AgentRunResult](t, cli, proto.MethodAgentRun, proto.AgentRunParams{
		Command:  []string{"/bin/sh", "-c", `printf 'worktree-ready\n'; sleep 0.2`},
		Worktree: "feature-x",
	})
	a := started.Agent
	if a.Worktree != "feature-x" {
		t.Fatalf("agent worktree = %q", a.Worktree)
	}
	if !strings.HasPrefix(a.Dir, opt.Paths.State+string('/')) {
		t.Fatalf("worktree %q is outside %q", a.Dir, opt.Paths.State)
	}
	if _, err := os.Stat(filepath.Join(a.Dir, "main.go")); err != nil {
		t.Fatalf("worktree does not contain the branch contents: %v", err)
	}
	runGit(t, opt.Dir, "rev-parse", "--verify", "feature-x")
	agentStopped(t, cli, a.ID)

	list := callT[proto.AgentListResult](t, cli, proto.MethodAgentList, struct{}{})
	if len(list.Agents) != 1 || list.Agents[0].Worktree != "feature-x" {
		t.Fatalf("agent list after a worktree run: %+v", list.Agents)
	}

	// The main worktree still has the original branch checked out.
	out := runGit(t, opt.Dir, "branch", "--show-current")
	if strings.TrimSpace(out) != "main" {
		t.Fatalf("main worktree switched to %q", out)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := cli.Call(ctx, proto.MethodAgentRun, proto.AgentRunParams{
		Command: []string{"/bin/sh"}, Worktree: "../escape",
	}, nil)
	if err == nil {
		t.Fatal("a worktree name escaping EZH_HOME was accepted")
	}
}

func TestAgentsInDifferentWorktrees(t *testing.T) {
	opt, _, cleanup := newGitTestSession(t)
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	var ids []string
	dirs := make(map[string]string)
	for _, branch := range []string{"feature/one", "feature/two"} {
		started := callT[proto.AgentRunResult](t, cli, proto.MethodAgentRun, proto.AgentRunParams{
			Command:  []string{"/bin/sh", "-c", "sleep 0.5"},
			Worktree: branch,
		})
		ids = append(ids, started.Agent.ID)
		dirs[started.Agent.Dir] = branch
	}
	if len(dirs) != 2 {
		t.Fatalf("worktrees are not distinct: %v", dirs)
	}
	for dir := range dirs {
		if _, err := os.Stat(filepath.Join(dir, "main.go")); err != nil {
			t.Fatalf("worktree %s: %v", dir, err)
		}
	}
	runGit(t, opt.Dir, "rev-parse", "--verify", "feature/one")
	runGit(t, opt.Dir, "rev-parse", "--verify", "feature/two")
	for _, id := range ids {
		callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: id})
	}
}

func TestAgentExitReturnsToEditor(t *testing.T) {
	opt, _, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 100, 12, "")

	started := callT[proto.AgentRunResult](t, cli, proto.MethodAgentRun, proto.AgentRunParams{Command: []string{
		"/bin/sh", "-c", `printf 'agent-ready\n'; sleep 0.2; exit 2`,
	}})
	waitForFrame(t, frames, "agent-ready")
	agentStopped(t, cli, started.Agent.ID)

	// The agent's exit must bring the file back: an editor key then edits the
	// buffer instead of going to the dead PTY.
	waitForFrame(t, frames, started.Agent.ID+" exited with code 2")
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "A"})
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "!"})
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<Esc>"})
	read := callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
	if !strings.HasPrefix(read.Text, "package main!") {
		t.Fatalf("keys did not reach the editor after the agent exited: %q", read.Text)
	}

	// The final screen is still available on demand.
	callT[bool](t, cli, proto.MethodAgentShow, proto.AgentParams{ID: started.Agent.ID})
	waitForFrame(t, frames, "agent-ready")
}

func TestAgentCommandFromEditor(t *testing.T) {
	opt, sess, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 100, 20, "")

	typeCommand(t, cli, ":agent run -- /bin/sh")
	waitForFrame(t, frames, "AGENT /bin/sh")
	list := callT[proto.AgentListResult](t, cli, proto.MethodAgentList, struct{}{})
	if len(list.Agents) != 1 || !list.Agents[0].Running {
		t.Fatalf("agents after :agent run: %+v", list.Agents)
	}
	id := list.Agents[0].ID

	// Keys go to the started shell while its panel is visible.
	typeCommand(t, cli, "echo agent-ok")
	waitForFrame(t, frames, "agent-ok")

	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<F10>"})
	waitForFrame(t, frames, "NORMAL")
	if id := activeTerminalID(t, sess); id != "" {
		t.Fatalf("terminal %q is still active after F10", id)
	}

	typeCommand(t, cli, ":agent list")
	waitForFrame(t, frames, "agents: "+id+" running")

	typeCommand(t, cli, ":agent show "+id)
	waitForFrame(t, frames, "AGENT /bin/sh")
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<F10>"})
	waitForFrame(t, frames, "NORMAL")

	typeCommand(t, cli, ":agent close "+id)
	waitForFrame(t, frames, "agent "+id+" closed")
	agentStopped(t, cli, id)
	if n := terminalPanelCount(t, sess); n != 0 {
		t.Fatalf("%d agent panels remain after close", n)
	}
}

func TestAgentFullScreenResizesPTY(t *testing.T) {
	opt, sess, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 100, 20, "")

	started := callT[proto.AgentRunResult](t, cli, proto.MethodAgentRun, proto.AgentRunParams{Command: []string{
		"/bin/sh", "-c", `printf 'agent-ready\n'; while :; do sleep 1; done`,
	}})
	waitForFrame(t, frames, "agent-ready")
	id := started.Agent.ID

	// Tiled at the right edge: a third of the area beside the 4-cell tool strip.
	waitForAgentSize(t, sess, id, 32, 19)

	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<F10>"})
	waitForFrame(t, frames, "NORMAL")
	typeCommand(t, cli, ":agent full")
	waitForAgentSize(t, sess, id, 100, 19)

	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<C-q>"})
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "f"})
	waitForAgentSize(t, sess, id, 32, 19)

	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<F10>"})
	waitForFrame(t, frames, "NORMAL")
	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: id})
	if n := terminalPanelCount(t, sess); n != 0 {
		t.Fatalf("%d agent panels remain after close", n)
	}
}

func waitForAgentSize(t *testing.T, sess *Session, id string, width, height int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	var gotW, gotH int
	for {
		if p, _, ok := sess.agents.Get(id); ok {
			gotW, gotH = p.Size()
			if gotW == width && gotH == height {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("agent %s size = %dx%d, want %dx%d", id, gotW, gotH, width, height)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAgentListFromEditor(t *testing.T) {
	opt, _, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 80, 12, "")

	typeCommand(t, cli, ":agent list")
	waitForFrame(t, frames, "no agents")
}

func TestAgentCommandUsesDefault(t *testing.T) {
	opt, _, _, cleanup := newTestSessionWith(t, "package main\n", func(o *Options) {
		o.Agents.Default = []string{"/bin/sh"}
	})
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 80, 12, "")

	typeCommand(t, cli, ":agent")
	waitForFrame(t, frames, "AGENT /bin/sh")
	list := callT[proto.AgentListResult](t, cli, proto.MethodAgentList, struct{}{})
	if len(list.Agents) != 1 || !list.Agents[0].Running {
		t.Fatalf("agents after :agent run: %+v", list.Agents)
	}
	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: list.Agents[0].ID})
}

func activeTerminalID(t *testing.T, sess *Session) string {
	t.Helper()
	v, ok := sess.call(func(c *core.Core) any {
		id, _ := c.ActiveTerminal()
		return id
	})
	if !ok {
		t.Fatal("session stopped")
	}
	return v.(string)
}

func terminalPanelCount(t *testing.T, sess *Session) int {
	t.Helper()
	v, ok := sess.call(func(c *core.Core) any { return len(c.TerminalSizes()) })
	if !ok {
		t.Fatal("session stopped")
	}
	return v.(int)
}

func typeCommand(t *testing.T, cli *rpc.Client, line string) {
	t.Helper()
	for _, r := range line {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: string(r)})
	}
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
}

func TestAgentRunClientDetachesOnExit(t *testing.T) {
	opt, _, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	editor := dialSession(t, opt.Paths, opt.Name)
	defer editor.Close()
	initialize(t, editor)
	frames := attachTUI(t, editor, 80, 12, "")

	started := callT[proto.AgentRunResult](t, editor, proto.MethodAgentRun, proto.AgentRunParams{Command: []string{
		"/bin/sh", "-c", `printf 'agent-ready\n'; while :; do sleep 1; done`,
	}})
	waitForFrame(t, frames, "agent-ready")

	watcher := dialSession(t, opt.Paths, opt.Name)
	defer watcher.Close()
	initialize(t, watcher)
	detached := make(chan struct{}, 1)
	watcher.Handle(proto.MethodSessionDetach, func(json.RawMessage) {
		select {
		case detached <- struct{}{}:
		default:
		}
	})
	attachTUI(t, watcher, 80, 12, started.Agent.ID)

	callT[bool](t, editor, proto.MethodAgentClose, proto.AgentParams{ID: started.Agent.ID})
	select {
	case <-detached:
	case <-time.After(3 * time.Second):
		t.Fatal("the agent-run client did not detach when the agent exited")
	}
}

func TestAttachToExitedAgentDetaches(t *testing.T) {
	opt, _, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	started := callT[proto.AgentRunResult](t, cli, proto.MethodAgentRun, proto.AgentRunParams{Command: []string{
		"/bin/sh", "-c", "exit 0",
	}})
	agentStopped(t, cli, started.Agent.ID)

	watcher := dialSession(t, opt.Paths, opt.Name)
	defer watcher.Close()
	initialize(t, watcher)
	detached := make(chan struct{}, 1)
	watcher.Handle(proto.MethodSessionDetach, func(json.RawMessage) {
		select {
		case detached <- struct{}{}:
		default:
		}
	})
	attachTUI(t, watcher, 80, 12, started.Agent.ID)
	select {
	case <-detached:
	case <-time.After(3 * time.Second):
		t.Fatal("attaching to an exited agent did not detach the client")
	}
}
