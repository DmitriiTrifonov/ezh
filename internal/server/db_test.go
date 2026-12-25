package server

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

func TestDBQueryTileAndHistory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake CLI script requires a POSIX shell")
	}
	script := filepath.Join(t.TempDir(), "fake-sqlite")
	body := "#!/bin/sh\ncat >/dev/null\nprintf 'id,name\\n1,alice\\n'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	dbFile := filepath.Join(t.TempDir(), "app.db")
	if err := os.WriteFile(dbFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	opt, _, _, cleanup := newTestSessionWith(t, "package main\n", func(o *Options) {
		o.Editor.ToolStrip = false
		o.Databases = map[string]config.Database{
			"local": {Driver: "sqlite", Path: dbFile, Command: []string{script}},
		}
	})
	defer cleanup()

	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 100, 28, "")

	// Open the tile and run a query through :db command.
	send := func(parts ...string) {
		for _, part := range parts {
			for _, r := range part {
				if r == ' ' {
					notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<Space>"})
					continue
				}
				notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: string(r)})
			}
		}
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
	}
	send(":db query SELECT 1")

	waitForFrame(t, frames, "alice")

	histPath := filepath.Join(opt.Paths.State, "databases", "history.jsonl")
	data, err := os.ReadFile(histPath)
	if err != nil {
		t.Fatalf("history file: %v", err)
	}
	if !strings.Contains(string(data), "SELECT 1") {
		t.Fatalf("history = %q", data)
	}
}

// TestDBTwoPostgresConnections runs queries against two postgres
// connections and checks each one reaches its own URL.
func TestDBTwoPostgresConnections(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake CLI script requires a POSIX shell")
	}
	script := filepath.Join(t.TempDir(), "fake-psql")
	body := "#!/bin/sh\ncat >/dev/null\nurl=\"\"; prev=\"\"\nfor a in \"$@\"; do if [ \"$prev\" = \"-d\" ]; then url=\"$a\"; fi; prev=\"$a\"; done\nprintf 'url\\n%s\\n' \"$url\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	opt, _, _, cleanup := newTestSessionWith(t, "package main\n", func(o *Options) {
		o.Editor.ToolStrip = false
		o.Databases = map[string]config.Database{
			"dev":  {Driver: "postgres", URL: "postgres://dev@devhost:5432/devdb", Command: []string{script}},
			"prod": {Driver: "postgres", URL: "postgres://prod@prodhost:5432/proddb", Command: []string{script}},
		}
	})
	defer cleanup()

	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 100, 28, "")

	send := func(parts ...string) {
		for _, part := range parts {
			for _, r := range part {
				if r == ' ' {
					notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<Space>"})
					continue
				}
				notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: string(r)})
			}
		}
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
	}
	esc := func() {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<Esc>"})
	}

	// The first connection (dev) is active by default.
	send(":db query SELECT 1")
	waitForFrame(t, frames, "postgres://dev@devhost:5432/devdb")

	// Switch to the second postgres connection and query it.
	esc()
	send(":db use prod")
	esc()
	send(":db query SELECT 1")
	waitForFrame(t, frames, "postgres://prod@prodhost:5432/proddb")
}
