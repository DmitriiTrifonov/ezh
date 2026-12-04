package server

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
)

func initAgent(t *testing.T, cli *rpc.Client, name string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := cli.Call(ctx, proto.MethodInitialize, proto.InitializeParams{
		Protocol: proto.Version, Client: "mcp", Agent: name,
	}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestAgentPolicyDeniesMethod(t *testing.T) {
	opt, _, _, cleanup := newTestSessionWith(t, "one\n", func(o *Options) {
		o.Agents.Mode = "direct"
		o.Agents.Allow = []string{"buffer.*"}
		o.Agents.Deny = []string{"buffer.edit"}
	})
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initAgent(t, cli, "kimi")

	read := callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := cli.Call(ctx, proto.MethodBufferEdit, proto.BufferEditParams{
		Version: read.Buffer.Version, Start: 0, End: 0, Text: "x",
	}, nil)
	var rerr *rpc.Error
	if !errors.As(err, &rerr) || rerr.Code != proto.CodeDenied {
		t.Fatalf("edit error = %v", err)
	}
	if !strings.Contains(read.Text, "one") {
		t.Fatalf("initial text %q", read.Text)
	}
	read = callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
	if read.Text != "one\n" {
		t.Fatalf("denied edit changed the buffer: %q", read.Text)
	}
}

func TestAgentPolicyAsksHuman(t *testing.T) {
	opt, sess, _, cleanup := newTestSessionWith(t, "one\n", func(o *Options) {
		o.Agents.Allow = []string{"buffer.*"}
		o.Agents.Ask = []string{"buffer.edit"}
	})
	defer cleanup()
	agent := dialSession(t, opt.Paths, opt.Name)
	defer agent.Close()
	initAgent(t, agent, "kimi")

	tui := dialSession(t, opt.Paths, opt.Name)
	defer tui.Close()
	initialize(t, tui)
	frames := attachTUI(t, tui, 100, 14, "")
	read := callT[proto.BufferReadResult](t, agent, proto.MethodBufferRead, proto.BufferReadParams{})

	result := make(chan rpc.Error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := agent.Call(ctx, proto.MethodBufferEdit, proto.BufferEditParams{
			Version: read.Buffer.Version, Start: 0, End: 0, Text: "// yes\n",
		}, nil)
		var rerr *rpc.Error
		if err != nil && errors.As(err, &rerr) {
			result <- *rerr
			return
		}
		result <- rpc.Error{}
	}()
	waitForFrame(t, frames, "Agents waiting (1)")
	notify(t, tui, proto.MethodInputKey, proto.InputKey{Key: "y"})
	select {
	case err := <-result:
		if err.Message != "" {
			t.Fatalf("approved edit failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("approved edit did not return")
	}
	waitForFrame(t, frames, "// yes")
	text, _ := readText(t, sess)
	if text != "// yes\none\n" {
		t.Fatalf("approved text %q", text)
	}
}

func TestChangesetReviewFromEditor(t *testing.T) {
	opt, _, _, cleanup := newTestSessionWith(t, "a\nb\n", nil)
	defer cleanup()
	agent := dialSession(t, opt.Paths, opt.Name)
	defer agent.Close()
	initAgent(t, agent, "kimi")
	read := callT[proto.BufferReadResult](t, agent, proto.MethodBufferRead, proto.BufferReadParams{})
	callT[proto.BufferEditResult](t, agent, proto.MethodBufferEdit, proto.BufferEditParams{
		Version: read.Buffer.Version, Start: 0, End: len(read.Text), Text: "a\nB\n",
	})

	tui := dialSession(t, opt.Paths, opt.Name)
	defer tui.Close()
	initialize(t, tui)
	frames := attachTUI(t, tui, 100, 14, "")
	typeCommand(t, tui, ":review")
	waitForFrame(t, frames, "hunk 1/1")
	notify(t, tui, proto.MethodInputKey, proto.InputKey{Key: "n"})
	waitForFrame(t, frames, "NORMAL")
	read = callT[proto.BufferReadResult](t, agent, proto.MethodBufferRead, proto.BufferReadParams{})
	if read.Text != "a\nb\n" {
		t.Fatalf("reject did not restore the baseline: %q", read.Text)
	}
}

func readText(t *testing.T, s *Session) (string, uint64) {
	t.Helper()
	var text string
	var version uint64
	if !s.run(func(c *core.Core) { text, version = c.BufferText() }) {
		t.Fatal("session stopped")
	}
	return text, version
}
