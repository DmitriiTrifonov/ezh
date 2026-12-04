package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

// TestRealDelveSession checks the editor worker against a real dlv dap over
// TCP. It is opt-in because it needs Delve and builds a fixture:
//
//	EZH_DAP_REAL=1 go test ./internal/server -run TestRealDelveSession -v
func TestRealDelveSession(t *testing.T) {
	if os.Getenv("EZH_DAP_REAL") != "1" {
		t.Skip("set EZH_DAP_REAL=1 to run a real Delve session")
	}
	project := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(project); err == nil {
		project = resolved
	}
	if err := os.WriteFile(filepath.Join(project, "go.mod"), []byte("module fixture\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(project, "main.go")
	body := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tx := 42\n\tfmt.Println(x)\n}\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	opt, _, _, cleanup := newTestSessionWith(t, body, func(opt *Options) {
		opt.Path = path
		opt.Dir = project
	})
	defer cleanup()

	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	callT[proto.DebugBreakpointsResult](t, cli, proto.MethodDebugBreakpoints, proto.DebugBreakpointsParams{Path: path, Lines: []int{7}})
	callT[proto.DebugStatusResult](t, cli, proto.MethodDebugStart, proto.DebugStartParams{})
	status := waitDebugLine(t, cli, 7)
	if len(status.Frames) == 0 || filepath.Base(status.Frames[0].Path) != "main.go" {
		t.Fatalf("frames %+v", status.Frames)
	}
	if len(status.Scopes) == 0 {
		t.Fatalf("no scopes in %+v", status)
	}
	vars := callT[proto.DebugVariablesResult](t, cli, proto.MethodDebugVariables, proto.DebugVariablesParams{Reference: status.Scopes[0].Reference})
	found := false
	for _, variable := range vars.Variables {
		if variable.Name == "x" && variable.Value == "42" {
			found = true
		}
	}
	if !found {
		t.Fatalf("x = 42 not found in %+v", vars.Variables)
	}
	callT[proto.DebugStatusResult](t, cli, proto.MethodDebugStop, struct{}{})
	waitDebug(t, cli, "terminated")
}
