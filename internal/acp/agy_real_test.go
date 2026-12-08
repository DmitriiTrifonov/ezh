package acp

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestRealAntigravity checks the Antigravity CLI when it is installed and
// signed in. It is opt-in because it starts a real agent and spends quota:
//
//	EZH_AGY_REAL=1 go test ./internal/acp -run TestRealAntigravity
func TestRealAntigravity(t *testing.T) {
	if os.Getenv("EZH_AGY_REAL") != "1" {
		t.Skip("set EZH_AGY_REAL=1 to test the real Antigravity CLI")
	}
	if _, err := exec.LookPath("agy"); err != nil {
		t.Skip("agy is not installed")
	}

	var mu sync.Mutex
	var text strings.Builder
	s, err := Start(Options{
		Command: []string{"agy", "acp"},
		OnUpdate: func(u SessionUpdate) {
			if u.SessionUpdate == "agent_message_chunk" && u.Content != nil && u.Content.Type == "text" {
				mu.Lock()
				text.WriteString(u.Content.Text)
				mu.Unlock()
			}
		},
		OnPermission: func(p PermissionRequest) PermissionOutcome {
			return PermissionOutcome{Outcome: "cancelled"}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	info, err := s.Initialize(ctx, Implementation{Name: "ezh", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ToLower(info.AgentInfo.Name), "antigravity") {
		t.Fatalf("agent info = %+v", info.AgentInfo)
	}
	if _, err := s.NewSession(ctx, t.TempDir()); err != nil {
		if IsAuthRequired(err) {
			t.Skipf("Antigravity is not signed in: %v", err)
		}
		t.Fatal(err)
	}
	stop, err := s.Prompt(ctx, "Reply with exactly the word hello and do not call any tools.")
	if err != nil {
		t.Fatal(err)
	}
	if stop != "end_turn" {
		t.Fatalf("stop reason = %q", stop)
	}
	mu.Lock()
	reply := text.String()
	mu.Unlock()
	if !strings.Contains(strings.ToLower(reply), "hello") {
		t.Fatalf("reply = %q", reply)
	}
}
