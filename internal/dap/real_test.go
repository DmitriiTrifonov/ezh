package dap

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestRealDelve checks a real dlv dap over TCP. It is opt-in because it builds
// a fixture program and needs Delve on PATH:
//
//	EZH_DAP_REAL=1 go test ./internal/dap -run TestRealDelve -v
func TestRealDelve(t *testing.T) {
	if os.Getenv("EZH_DAP_REAL") != "1" {
		t.Skip("set EZH_DAP_REAL=1 to run a real Delve session")
	}
	if _, err := exec.LookPath("dlv"); err != nil {
		t.Skip("dlv is not installed")
	}
	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	files := map[string]string{
		"go.mod":  "module fixture\n\ngo 1.27\n",
		"main.go": "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tx := 42\n\tfmt.Println(x)\n}\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	client, err := Start(ctx, Options{Name: "go", Command: []string{"dlv", "dap"}, Dir: dir, Transport: "tcp"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	launch, err := client.Launch("launch", map[string]any{
		"mode": "debug", "program": dir, "cwd": dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	initialized := false
	for !initialized {
		select {
		case ev, ok := <-client.Events():
			if !ok {
				t.Fatal("adapter disconnected before initialized")
			}
			initialized = ev.Event == "initialized"
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if _, err := client.SetBreakpoints(ctx, filepath.Join(dir, "main.go"), []int{7}); err != nil {
		t.Fatal(err)
	}
	if err := client.ConfigurationDone(ctx); err != nil {
		t.Fatal(err)
	}
	if err := client.WaitResponse(ctx, "launch", launch); err != nil {
		t.Fatal(err)
	}
	var stopped Stopped
	for stopped.Reason == "" {
		select {
		case ev, ok := <-client.Events():
			if !ok {
				t.Fatal("adapter disconnected before stopped")
			}
			if ev.Event == "stopped" {
				if err := unmarshalEvent(ev, &stopped); err != nil {
					t.Fatal(err)
				}
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	threads, err := client.Threads(ctx)
	if err != nil || len(threads) == 0 {
		t.Fatalf("threads %+v, %v", threads, err)
	}
	frames, err := client.StackTrace(ctx, threads[0].ID)
	if err != nil || len(frames) == 0 {
		t.Fatalf("frames %+v, %v", frames, err)
	}
	var mainFrame StackFrame
	for _, frame := range frames {
		if frame.Source != nil && filepath.Base(frame.Source.Path) == "main.go" {
			mainFrame = frame
			break
		}
	}
	if mainFrame.ID == 0 {
		t.Fatalf("no main.go frame in %+v", frames)
	}
	scopes, err := client.Scopes(ctx, mainFrame.ID)
	if err != nil || len(scopes) == 0 {
		t.Fatalf("scopes %+v, %v", scopes, err)
	}
	found := false
	for _, scope := range scopes {
		vars, err := client.Variables(ctx, scope.VariablesReference)
		if err != nil {
			t.Fatal(err)
		}
		for _, variable := range vars {
			if variable.Name == "x" && variable.Value == "42" {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("x = 42 not found in scopes %+v", scopes)
	}
	if err := client.Continue(ctx, threads[0].ID); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case ev, ok := <-client.Events():
			if !ok {
				return // the adapter exits after the program finishes
			}
			if ev.Event == "terminated" || ev.Event == "exited" {
				return
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func unmarshalEvent(ev Event, out any) error {
	return json.Unmarshal(ev.Body, out)
}
