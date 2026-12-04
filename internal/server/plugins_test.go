package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
)

func writeTestPlugin(t *testing.T, p config.Paths, name, manifest, entry string, mode os.FileMode) string {
	t.Helper()
	dir := filepath.Join(p.Plugins, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.toml"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte(entry), mode); err != nil {
		t.Fatal(err)
	}
	return dir
}

func waitSession(t *testing.T, s *Session, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !fn() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestLuaPluginCommandEditsAndSaves(t *testing.T) {
	content := "package main\n"
	var path string
	_, s, _, cleanup := newTestSessionWith(t, content, func(o *Options) {
		path = o.Path
		writeTestPlugin(t, o.Paths, "hello", `name = "hello"
version = "1.0.0"
api = "1"
kind = "lua"
entry = "init.lua"
capabilities = ["command", "keymap", "buffer.read", "buffer.edit", "buffer.save"]
`, `ezh.command("plugin-edit", function()
  local b = ezh.buffer()
  ezh.edit(b.version, 0, 0, "-- plugin\n")
  ezh.save()
end)
ezh.map("n", "<F2>", "plugin-edit")
`, 0o600)
	})
	defer cleanup()

	waitSession(t, s, "plugin command", func() bool {
		n, ok := s.call(func(c *core.Core) any { return c.PluginCommandCount() })
		return ok && n.(int) == 1
	})
	if !s.run(func(c *core.Core) { c.Key("<F2>") }) {
		t.Fatal("session stopped")
	}
	waitSession(t, s, "plugin edit on disk", func() bool {
		data, err := os.ReadFile(path)
		return err == nil && strings.HasPrefix(string(data), "-- plugin\npackage main")
	})
	v, _ := s.call(func(c *core.Core) any {
		_, text, err := c.BufferTextPath("")
		if err != nil {
			return ""
		}
		return text
	})
	if !strings.HasPrefix(v.(string), "-- plugin\n") {
		t.Fatalf("buffer: %q", v)
	}
}

func TestProcessPluginStartsWithSessionEnvironment(t *testing.T) {
	var data string
	_, s, _, cleanup := newTestSessionWith(t, "x\n", func(o *Options) {
		data = o.Paths.PluginData("worker")
		dir := writeTestPlugin(t, o.Paths, "worker", `name = "worker"
api = "1"
kind = "process"
entry = "init.lua"
`, "#!/bin/sh\nprintf '%s|%s|%s' \"$EZH_PLUGIN\" \"$EZH_SESSION\" \"$EZH_CLIENT\" > \"$EZH_PLUGIN_DATA/env\"\nexec sleep 30\n", 0o700)
		if filepath.Base(dir) != "worker" {
			t.Fatalf("plugin dir %s", dir)
		}
	})
	defer cleanup()

	env := filepath.Join(data, "env")
	waitSession(t, s, "process plugin start", func() bool {
		_, err := os.Stat(env)
		return err == nil
	})
	body, err := os.ReadFile(env)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "worker|test|plugin" {
		t.Fatalf("environment: %q", body)
	}
}
