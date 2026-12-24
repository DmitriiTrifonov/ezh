package pirpc

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestRealPi checks the local `pi --mode rpc` CLI when it is installed. It is
// opt-in and only runs non-LLM state queries by default:
//
//	EZH_PI_REAL=1 go test ./internal/pirpc -run TestRealPi
func TestRealPi(t *testing.T) {
	if os.Getenv("EZH_PI_REAL") != "1" {
		t.Skip("set EZH_PI_REAL=1 to test the real pi CLI")
	}
	if _, err := exec.LookPath("pi"); err != nil {
		t.Skip("pi is not installed")
	}
	s, err := Start(Options{
		Command: []string{"pi", "--mode", "rpc", "--no-session"},
		Dir:     t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	state, err := s.GetState(ctx)
	if err != nil {
		t.Fatalf("GetState: %v", err)
	}
	if state.SessionID == "" {
		t.Fatalf("empty session id in state: %+v", state)
	}
	if _, err := s.GetAvailableThinkingLevels(ctx); err != nil {
		t.Fatalf("GetAvailableThinkingLevels: %v", err)
	}
	if _, err := s.GetSessionStats(ctx); err != nil {
		t.Fatalf("GetSessionStats: %v", err)
	}
}
