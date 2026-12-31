package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func boolPtr(v bool) *bool { return &v }

func TestSpannerCGDefaultsAndCopies(t *testing.T) {
	var zero SpannerCG
	if zero.IsEnabled() {
		t.Fatal("zero SpannerCG is enabled")
	}
	cmd := zero.MCPCommand()
	if !reflect.DeepEqual(cmd, []string{"spannercg", "serve", "--mcp"}) {
		t.Fatalf("default command = %v", cmd)
	}
	cmd[0] = "changed"
	if again := zero.MCPCommand(); !reflect.DeepEqual(again, []string{"spannercg", "serve", "--mcp"}) {
		t.Fatalf("MCPCommand shared backing storage: %v", again)
	}
	if zero.MCPEnv() != nil {
		t.Fatalf("zero MCPEnv = %v, want nil", zero.MCPEnv())
	}
	if (&SpannerCG{Enabled: boolPtr(true)}).IsEnabled() != true {
		t.Fatal("Enabled=true not reported")
	}
	if (&SpannerCG{Enabled: boolPtr(false)}).IsEnabled() {
		t.Fatal("Enabled=false reported as enabled")
	}

	s := SpannerCG{
		Command: []string{"custom", "--mcp"},
		Env:     map[string]string{"FOO": "bar"},
		Tools:   "explore,node",
	}
	gotCmd := s.MCPCommand()
	gotCmd[0] = "mutated"
	if s.Command[0] != "custom" {
		t.Fatalf("MCPCommand mutated receiver: %v", s.Command)
	}
	env := s.MCPEnv()
	wantEnv := map[string]string{"FOO": "bar", "SPANNERCG_MCP_TOOLS": "explore,node"}
	if !reflect.DeepEqual(env, wantEnv) {
		t.Fatalf("MCPEnv = %v, want %v", env, wantEnv)
	}
	env["FOO"] = "mutated"
	if s.Env["FOO"] != "bar" {
		t.Fatal("MCPEnv shared map with receiver")
	}

	explicit := SpannerCG{
		Env:   map[string]string{"SPANNERCG_MCP_TOOLS": "explicit"},
		Tools: "ignored",
	}
	if got := explicit.MCPEnv(); got["SPANNERCG_MCP_TOOLS"] != "explicit" {
		t.Fatalf("explicit SPANNERCG_MCP_TOOLS lost: %v", got)
	}
	onlyTools := SpannerCG{Tools: "callers"}
	env = onlyTools.MCPEnv()
	env["SPANNERCG_MCP_TOOLS"] = "changed"
	if onlyTools.Tools != "callers" {
		t.Fatal("MCPEnv did not return a fresh map")
	}
}

func TestResolveSpannerCG(t *testing.T) {
	global := SpannerCG{
		Enabled: boolPtr(true),
		Command: []string{"global-cmd", "serve"},
		Env:     map[string]string{"A": "global", "B": "global"},
		Tools:   "explore",
	}
	project := SpannerCG{
		Enabled: boolPtr(false),
		Command: []string{"project-cmd"},
		Env:     map[string]string{"B": "project", "C": "project"},
		Tools:   "node,callers",
	}
	got := ResolveSpannerCG(global, project)
	if got.IsEnabled() {
		t.Fatal("project Enabled=false did not override global true")
	}
	if !reflect.DeepEqual(got.Command, project.Command) || !reflect.DeepEqual(got.Tools, project.Tools) {
		t.Fatalf("resolved command/tools = %v %q", got.Command, got.Tools)
	}
	wantEnv := map[string]string{"A": "global", "B": "project", "C": "project"}
	if !reflect.DeepEqual(got.Env, wantEnv) {
		t.Fatalf("resolved env = %v, want %v", got.Env, wantEnv)
	}
	got.Command[0] = "mutated"
	got.Env["A"] = "mutated"
	if global.Command[0] != "global-cmd" || global.Env["A"] != "global" {
		t.Fatal("ResolveSpannerCG shared mutable state with global")
	}

	partial := ResolveSpannerCG(global, SpannerCG{})
	if !partial.IsEnabled() || !reflect.DeepEqual(partial.Command, global.Command) || partial.Tools != "explore" || !reflect.DeepEqual(partial.Env, global.Env) {
		t.Fatalf("empty project did not inherit global: %+v", partial)
	}
	if r := ResolveSpannerCG(SpannerCG{}, SpannerCG{}); r.Env != nil || r.Command != nil || r.Enabled != nil {
		t.Fatalf("empty resolve = %+v", r)
	}
}

func TestSpannerCGTOML(t *testing.T) {
	dir := t.TempDir()
	globalPath := filepath.Join(dir, "config.toml")
	globalTOML := `
[spannercg]
enabled = true
command = ["sp-global", "serve", "--mcp"]
tools = "explore,node"
env = { FOO = "bar", PATH = "/opt/node22/bin" }
`
	if err := os.WriteFile(globalPath, []byte(globalTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(globalPath)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.SpannerCG.IsEnabled() || !reflect.DeepEqual(cfg.SpannerCG.Command, []string{"sp-global", "serve", "--mcp"}) ||
		cfg.SpannerCG.Env["PATH"] != "/opt/node22/bin" || cfg.SpannerCG.Tools != "explore,node" {
		t.Fatalf("global spannercg = %+v", cfg.SpannerCG)
	}

	projDir := filepath.Join(dir, "proj")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	projectTOML := `
[spannercg]
enabled = false
command = ["sp-project"]
tools = "callers"
[spannercg.env]
BAZ = "qux"
`
	if err := os.WriteFile(filepath.Join(projDir, ".ezh.toml"), []byte(projectTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	proj, err := LoadProject(projDir)
	if err != nil {
		t.Fatal(err)
	}
	if proj.SpannerCG.IsEnabled() || proj.SpannerCG.Enabled == nil ||
		!reflect.DeepEqual(proj.SpannerCG.Command, []string{"sp-project"}) ||
		proj.SpannerCG.Env["BAZ"] != "qux" || proj.SpannerCG.Tools != "callers" {
		t.Fatalf("project spannercg = %+v", proj.SpannerCG)
	}
}

func TestSpannerCGValidation(t *testing.T) {
	globalCases := []struct {
		name, body, want string
	}{
		{"empty command", "[spannercg]\ncommand = [\"  \", \"serve\"]\n", "spannercg.command must not start with an empty argument"},
		{"empty env key", "[spannercg]\nenv = { \" \" = \"x\" }\n", "spannercg.env: variable name must not be empty"},
		{"unknown key", "[spannercg]\nunknown = true\n", "unknown"},
	}
	for _, tc := range globalCases {
		t.Run("global "+tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want substring %q", err, tc.want)
			}
		})
	}

	projectCases := []struct {
		name, body, want string
	}{
		{"empty command", "[spannercg]\ncommand = [\"\"]\n", "spannercg.command must not start with an empty argument"},
		{"empty env key", "[spannercg]\nenv = { \"\" = \"x\" }\n", "spannercg.env: variable name must not be empty"},
		{"unknown key", "[spannercg]\nbogus = 1\n", "bogus"},
	}
	for _, tc := range projectCases {
		t.Run("project "+tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, ".ezh.toml"), []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadProject(dir); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("LoadProject error = %v, want substring %q", err, tc.want)
			}
		})
	}
}
