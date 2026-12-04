package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

// TestRealGoLS runs only when EZH_LSP_REAL=1 and gopls is installed. It is
// the end-to-end check that the framing and document sync also work with a
// real language server, not just the fake one.
func TestRealGoLS(t *testing.T) {
	if os.Getenv("EZH_LSP_REAL") != "1" {
		t.Skip("set EZH_LSP_REAL=1 to run against gopls")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte("package main\n\nfunc main() {\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	opt := Options{Paths: paths, Name: "test", Path: path, Editor: config.Default().Editor, Languages: config.DefaultLanguages()}
	s, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = s.Serve(context.Background()); close(done) }()
	defer func() {
		s.Stop()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("session did not stop")
		}
	}()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	deadline := time.Now().Add(30 * time.Second)
	for {
		res := callT[proto.LSPDiagnosticsResult](t, cli, proto.MethodLSPDiagnostics, proto.LSPDiagnosticsParams{})
		ready := false
		for _, server := range res.Servers {
			if strings.Contains(server.Status, "ready") {
				ready = true
			}
		}
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("gopls did not become ready: %+v", res.Servers)
		}
		time.Sleep(200 * time.Millisecond)
	}
	hover := callT[proto.LSPHoverResult](t, cli, proto.MethodLSPHover, proto.LSPPositionParams{Line: 3, Col: 6})
	if !strings.Contains(hover.Text, "main") {
		t.Fatalf("hover %q", hover.Text)
	}
	defs := callT[proto.LSPLocationsResult](t, cli, proto.MethodLSPDefinition, proto.LSPPositionParams{Line: 3, Col: 6})
	if len(defs.Locations) == 0 || defs.Locations[0].Line != 3 {
		t.Fatalf("definitions %+v", defs.Locations)
	}
	refs := callT[proto.LSPLocationsResult](t, cli, proto.MethodLSPReferences, proto.LSPPositionParams{Line: 3, Col: 6})
	if len(refs.Locations) == 0 {
		t.Fatal("no references")
	}
	renamed := callT[proto.LSPRenameResult](t, cli, proto.MethodLSPRename, proto.LSPRenameParams{Line: 3, Col: 6, NewName: "run"})
	if renamed.Files == 0 || renamed.Edits == 0 {
		t.Fatalf("rename result %+v", renamed)
	}
	read := callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
	if !strings.Contains(read.Text, "func run()") {
		t.Fatalf("text after rename %q", read.Text)
	}
}
