package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
)

func TestLayoutPersistsAcrossSessions(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	first := filepath.Join(dir, "main.go")
	if err := os.WriteFile(first, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(dir, "second.go")
	if err := os.WriteFile(second, []byte("package second\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opt := Options{
		Paths: paths, Name: "layout-test", Path: first, Dir: dir,
		Editor:    config.Default().Editor,
		Languages: map[string]config.Language{"go": {Extensions: []string{".go"}}},
	}
	run := func() (*Session, func()) {
		s, err := New(opt)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { _ = s.Serve(context.Background()); close(done) }()
		return s, func() {
			s.Stop()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Error("session did not stop")
			}
		}
	}

	s, stop := run()
	if _, ok := s.call(func(c *core.Core) any {
		_ = c.Open(second)
		_ = c.SetTerminalDirection("bottom")
		_ = c.Open(first)
		return nil
	}); !ok {
		t.Fatal("session stopped")
	}
	if _, err := os.Stat(s.layoutPath()); err == nil {
		t.Fatal("layout file already exists before shutdown")
	}
	stop()

	s2, stop2 := run()
	defer stop2()
	if _, err := os.Stat(s2.layoutPath()); err != nil {
		t.Fatalf("layout file was not written: %v", err)
	}
	l := s2.core.Layout()
	if len(l.Tabs) != 2 || l.Active != first || l.Direction != "bottom" {
		t.Fatalf("restored layout = %+v", l)
	}
}
