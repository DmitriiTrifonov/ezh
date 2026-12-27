package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

func TestAgentSendWaitStatusRPC(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_PIRPC", "1")
	t.Setenv("EZH_TEST_BINARY", os.Args[0])
	bin := t.TempDir()
	script := filepath.Join(bin, "pi")
	body := "#!/bin/sh\nexec \"$EZH_TEST_BINARY\" -test.run=TestPiRPCServerHelperProcess\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	opt, _, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	started := callT[proto.AgentRunResult](t, cli, proto.MethodAgentRPC, proto.AgentRunParams{
		Command: []string{"pi", "--no-session"},
	})
	id := started.Agent.ID

	st := callT[proto.AgentStatusResult](t, cli, proto.MethodAgentStatus, proto.AgentParams{ID: id})
	if st.Kind != "rpc" || !st.Running || st.Busy || st.State != "idle" {
		t.Fatalf("initial status = %+v", st)
	}

	// Empty prompt must be rejected.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := cli.Call(ctx, proto.MethodAgentSend, proto.AgentSendParams{ID: id, Text: "   "}, nil); err == nil {
		t.Fatal("expected error for empty prompt")
	}

	sent := callT[proto.AgentSendResult](t, cli, proto.MethodAgentSend, proto.AgentSendParams{
		ID: id, Text: "world",
	})
	if sent.ID != id || sent.Kind != "rpc" || sent.Status != "dispatched" {
		t.Fatalf("sent = %+v", sent)
	}

	waited := callT[proto.AgentStatusResult](t, cli, proto.MethodAgentWait, proto.AgentWaitParams{
		ID: id, TimeoutMS: 5000,
	})
	if waited.Busy || waited.State != "idle" || waited.Turns != 1 {
		t.Fatalf("waited status = %+v", waited)
	}
	if waited.LastStop != "end_turn" {
		t.Fatalf("last_stop = %q, want end_turn", waited.LastStop)
	}

	tr := callT[proto.AgentTranscriptResult](t, cli, proto.MethodAgentTranscript, proto.AgentTranscriptParams{
		ID: id,
	})
	if tr.ID != id || tr.Kind != "rpc" || len(tr.Lines) == 0 {
		t.Fatalf("transcript = %+v", tr)
	}
	trTail := callT[proto.AgentTranscriptResult](t, cli, proto.MethodAgentTranscript, proto.AgentTranscriptParams{
		ID: id, Tail: 1,
	})
	if len(trTail.Lines) != 1 {
		t.Fatalf("tail transcript len = %d, want 1", len(trTail.Lines))
	}

	// Unknown agent must fail.
	if err := cli.Call(ctx, proto.MethodAgentStatus, proto.AgentParams{ID: "missing-1"}, nil); err == nil {
		t.Fatal("expected error for unknown agent")
	}
}
