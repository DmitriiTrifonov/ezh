package config

import (
	"fmt"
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
		"[editor]\nkeyz = \"vim\"\n":              "keyz",
		"[agents]\nclaude_id = true\n":            "claude_id",
		"[agents]\ndefault = [\"\"]\n":            "agents.default",
		"[editor]\nkeys = \"emacs\"\n":            "emacs",
		"[editor]\ntab_width = 0\n":               "tab_width",
		"[editor\n":                               "config.toml",
		"[languages.go]\nextensions = [\"go\"]\n": "must start with a dot",
		"[languages.go]\ncommand = [\"\"]\n":      "empty argument",
	} {
		write(in)
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want it to mention %q", in, err, want)
		}
	}
}

func TestLoadLanguages(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[languages.go]\ncommand = [\"my-gopls\"]\nsettings = { gofmt = true }\n[languages.zig]\nextensions = [\".zig\"]\nroot_markers = [\"build.zig\"]\ncommand = [\"zls\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	goLang := c.Languages["go"]
	if strings.Join(goLang.Command, " ") != "my-gopls" {
		t.Fatalf("go command %v", goLang.Command)
	}
	if len(goLang.Extensions) != 1 || goLang.Extensions[0] != ".go" {
		t.Fatalf("go extensions were not inherited: %v", goLang.Extensions)
	}
	if goLang.LanguageID != "go" || goLang.RootMarkers == nil {
		t.Fatalf("go defaults were not inherited: %+v", goLang)
	}
	if fmt.Sprint(goLang.Settings["gofmt"]) != "true" {
		t.Fatalf("settings %v", goLang.Settings)
	}
	zig := c.Languages["zig"]
	if zig.LanguageID != "zig" || zig.Extensions[0] != ".zig" || zig.Command[0] != "zls" {
		t.Fatalf("new language %+v", zig)
	}
	if _, _, ok := c.LanguageForPath("main.go"); !ok {
		t.Fatal("main.go has no language")
	}
	if name, _, _ := c.LanguageForPath("view.tsx"); name != "tsx" {
		t.Fatalf(".tsx selected %q", name)
	}
	if name, _, _ := c.LanguageForPath("view.ts"); name != "typescript" {
		t.Fatalf(".ts selected %q", name)
	}
}
