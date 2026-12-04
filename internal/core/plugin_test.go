package core

import (
	"strings"
	"testing"
)

func TestPluginCommandAndRequest(t *testing.T) {
	c, _ := newCore(t, "one\ntwo\n")
	if err := c.RegisterPluginCommand("demo", "hello", "say hello"); err != nil {
		t.Fatal(err)
	}
	c.exec("hello world")
	req, ok := c.TakePluginRequest()
	if !ok || req.Plugin != "demo" || req.Command != "hello" || req.Arg != "world" {
		t.Fatalf("request: %+v %v", req, ok)
	}
	if _, ok := c.TakePluginRequest(); ok {
		t.Fatal("request was not cleared")
	}
	if !strings.Contains(c.pluginSummary(), "demo") || !strings.Contains(c.pluginSummary(), ":hello") {
		t.Fatalf("summary: %q", c.pluginSummary())
	}
	actions := c.pluginActions()
	if len(actions) != 1 || actions[0].command != "hello" {
		t.Fatalf("actions: %+v", actions)
	}
}

func TestPluginCommandConflicts(t *testing.T) {
	c, _ := newCore(t, "x\n")
	if err := c.RegisterPluginCommand("demo", "write", "shadow save"); err == nil {
		t.Fatal("built-in command was shadowed")
	}
	if err := c.RegisterPluginCommand("demo", "hello", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.RegisterPluginCommand("other", "hello", ""); err == nil {
		t.Fatal("duplicate command was accepted")
	}
}

func TestPluginKeymap(t *testing.T) {
	c, _ := newCore(t, "x\n")
	if err := c.RegisterPluginCommand("demo", "hello", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.RegisterPluginKey("demo", "n", "<F2>", "hello"); err != nil {
		t.Fatal(err)
	}
	c.Key("<F2>")
	req, ok := c.TakePluginRequest()
	if !ok || req.Command != "hello" {
		t.Fatalf("request: %+v %v", req, ok)
	}
	if err := c.RegisterPluginKey("other", "n", "<F2>", "hello"); err == nil {
		t.Fatal("duplicate key was accepted")
	}
	if err := c.RegisterPluginKey("other", "x", "<F3>", "hello"); err == nil {
		t.Fatal("unknown mode was accepted")
	}
	if err := c.RegisterPluginKey("other", "n", "dd", "hello"); err == nil {
		t.Fatal("multi-key binding was accepted")
	}
}

func TestPluginUnregister(t *testing.T) {
	c, _ := newCore(t, "x\n")
	if err := c.RegisterPluginCommand("demo", "hello", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.RegisterPluginKey("demo", "n", "<F2>", "hello"); err != nil {
		t.Fatal(err)
	}
	c.UnregisterPlugin("demo")
	if c.PluginCommandCount() != 0 {
		t.Fatal("command survived unregister")
	}
	c.Key("<F2>")
	if _, ok := c.TakePluginRequest(); ok {
		t.Fatal("key survived unregister")
	}
}

func TestPluginKeymapCanRunBuiltin(t *testing.T) {
	c, path := newCore(t, "x\n")
	if err := c.RegisterPluginKey("demo", "n", "<F3>", "w"); err != nil {
		t.Fatal(err)
	}
	c.Key("<F3>")
	if got := readFile(t, path); got != "x\n" {
		t.Fatalf("saved text %q", got)
	}
}
