package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")

	c, err := Load(path)
	if err != nil || !reflect.DeepEqual(c, Default()) {
		t.Fatalf("missing file: %+v, %v", c, err)
	}
	if c.Agents.ClaudeIDE {
		t.Fatal("Claude IDE bridge must be opt-in")
	}
	if len(c.Agents.Default) != 0 {
		t.Fatalf("unexpected built-in agent: %v", c.Agents.Default)
	}

	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("[editor]\nkeys = \"select\"\ntab_width = 8\n[agents]\ndefault = [\"kimi\", \"--continue\"]\nclaude_ide = false\n")
	c, err = Load(path)
	if err != nil || c.Editor.Keys != "select" || c.Editor.TabWidth != 8 || !c.Editor.Mouse || c.Agents.ClaudeIDE {
		t.Fatalf("got %+v, %v", c, err)
	}
	if got := strings.Join(c.Agents.Default, " "); got != "kimi --continue" {
		t.Fatalf("default agent %q", got)
	}

	for in, want := range map[string]string{
		"[editor]\nkeyz = \"vim\"\n":   "keyz",
		"[agents]\nclaude_id = true\n": "claude_id",
		"[agents]\ndefault = [\"\"]\n": "agents.default",
		"[editor]\nkeys = \"emacs\"\n": "emacs",
		"[editor]\ntab_width = 0\n":    "tab_width",
		"[editor\n":                    "config.toml",
	} {
		write(in)
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want it to mention %q", in, err, want)
		}
	}
}
