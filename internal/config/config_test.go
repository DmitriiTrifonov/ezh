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
	write("[editor]\nkeys = \"select\"\ntab_width = 8\nwrap = false\n[agents]\ndefault = [\"kimi\", \"--continue\"]\nclaude_ide = false\n[plugins]\ninstall = [\"github.com/user/repo@v1\"]\n[remote]\nssh = \"ssh\"\nargs = [\"-p\", \"2222\"]\n")
	c, err = Load(path)
	if err != nil || c.Editor.Keys != "select" || c.Editor.TabWidth != 8 || !c.Editor.WrapConfigured() || c.Editor.SoftWrap() || !c.Editor.Mouse || c.Agents.ClaudeIDE {
		t.Fatalf("got %+v, %v", c, err)
	}
	if len(c.Plugins.Install) != 1 || c.Plugins.Install[0] != "github.com/user/repo@v1" {
		t.Fatalf("plugins: %+v", c.Plugins)
	}
	if got := strings.Join(c.Agents.Default, " "); got != "kimi --continue" {
		t.Fatalf("default agent %q", got)
	}
	if c.Remote.SSH != "ssh" || strings.Join(c.Remote.Args, " ") != "-p 2222" || c.Remote.Ezh != "ezh" {
		t.Fatalf("remote: %+v", c.Remote)
	}
	write("[remote]\nargs = [\"-p\", \"2222\"]\n")
	if c, err = Load(path); err != nil || c.Remote.SSH != "ssh" || c.Remote.Ezh != "ezh" {
		t.Fatalf("remote defaults: %+v, %v", c.Remote, err)
	}

	for in, want := range map[string]string{
		"[editor]\nkeyz = \"vim\"\n":                                   "keyz",
		"[agents]\nclaude_id = true\n":                                 "claude_id",
		"[agents]\ndefault = [\"\"]\n":                                 "agents.default",
		"[editor]\nkeys = \"emacs\"\n":                                 "emacs",
		"[editor]\ntab_width = 0\n":                                    "tab_width",
		"[editor\n":                                                    "config.toml",
		"[languages.go]\nextensions = [\"go\"]\n":                      "must start with a dot",
		"[languages.go]\ncommand = [\"\"]\n":                           "empty argument",
		"[plugins]\ninstall = [\"\"]\n":                                "empty source",
		"[debuggers.go]\ntransport = \"carrier\"\n":                    "transport",
		"[debuggers.go]\nrequest = \"spawn\"\n":                        "request",
		"[debuggers.python]\nextensions = [\"py\"]\n":                  "must start with a dot",
		"[agents.acp]\npermissions = \"yolo\"\n":                       "permissions",
		"[agents.acp]\nauto_approve = [\"\"]\n":                        "auto_approve",
		"[agents.rpc]\npermissions = \"semi\"\n":                       "permissions",
		"[remote]\nssh = \"\"\n":                                       "remote.ssh",
		"[remote]\nezh = \"\"\n":                                       "remote.ezh",
		"[remote]\nargs = [\"\"]\n":                                    "remote.args",
		"[databases.dev]\ndriver = \"oracle\"\n":                       "driver",
		"[databases.lite]\ndriver = \"sqlite\"\n":                      "path",
		"[databases.dev]\ndriver = \"postgres\"\ntimeout = \"soon\"\n": "timeout",
		"[databases.dev]\ndriver = \"postgres\"\ncommand = [\"\"]\n":   "command",
	} {
		write(in)
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want it to mention %q", in, err, want)
		}
	}
}

func TestBreadcrumbsAndStructureTile(t *testing.T) {
	d := Default()
	if d.Editor.Breadcrumbs {
		t.Fatal("breadcrumbs must default to off")
	}
	if d.Editor.Tiles.Structure != "left" {
		t.Fatalf("default structure tile side = %q, want left", d.Editor.Tiles.Structure)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("[editor]\nbreadcrumbs = true\n[editor.tiles]\nstructure = \"bottom\"\n")
	c, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !c.Editor.Breadcrumbs {
		t.Fatal("breadcrumbs = true did not parse")
	}
	if c.Editor.Tiles.Structure != "bottom" {
		t.Fatalf("tiles.structure = %q, want bottom", c.Editor.Tiles.Structure)
	}
	// Other tile sides keep their defaults when only structure is set.
	if c.Editor.Tiles.Project != "left" || c.Editor.Tiles.Problems != "bottom" {
		t.Fatalf("unexpected tile defaults: %+v", c.Editor.Tiles)
	}

	write("[editor.tiles]\nstructure = \"sideways\"\n")
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "structure") {
		t.Fatalf("invalid tiles.structure: error %v, want it to mention structure", err)
	}
}

func TestLoadDatabases(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	text := `[databases.dev]
driver = "postgres"
url_env = "DEV_DATABASE_URL"
read_only = true
timeout = "5s"
command = ["psql"]

[databases.local]
driver = "sqlite"
path = "app.db"
`
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	dev := c.Databases["dev"]
	if dev.Driver != "postgres" || dev.URLEnv != "DEV_DATABASE_URL" || !dev.ReadOnly || dev.Timeout != "5s" || len(dev.Command) != 1 {
		t.Fatalf("dev database = %+v", dev)
	}
	if local := c.Databases["local"]; local.Driver != "sqlite" || local.Path != "app.db" {
		t.Fatalf("local database = %+v", local)
	}
	if c.Editor.Tiles.DB != "bottom" {
		t.Fatalf("default db tile side = %q", c.Editor.Tiles.DB)
	}
}

// TestLoadMultipleDatabasesPerDriver checks that any number of named
// connections may share a driver and keep their own settings.
func TestLoadMultipleDatabasesPerDriver(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	text := `[databases.dev]
driver = "postgres"
url_env = "DEV_DATABASE_URL"
read_only = true

[databases.prod]
driver = "postgres"
host = "prod.example.com"
port = 6432
user = "prod"
database = "prod"

[databases.app]
driver = "mysql"
host = "localhost"
port = 3306
user = "app"
database = "app"

[databases.report]
driver = "mysql"
host = "report.example.com"
port = 3307
user = "report"
database = "report"
read_only = true
`
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Databases) != 4 {
		t.Fatalf("databases = %+v", c.Databases)
	}
	if dev := c.Databases["dev"]; dev.Driver != "postgres" || dev.URLEnv != "DEV_DATABASE_URL" || !dev.ReadOnly {
		t.Fatalf("dev = %+v", dev)
	}
	if prod := c.Databases["prod"]; prod.Driver != "postgres" || prod.Host != "prod.example.com" || prod.Port != 6432 || prod.User != "prod" || prod.Database != "prod" || prod.ReadOnly {
		t.Fatalf("prod = %+v", prod)
	}
	if app := c.Databases["app"]; app.Driver != "mysql" || app.Port != 3306 || app.Database != "app" {
		t.Fatalf("app = %+v", app)
	}
	if rep := c.Databases["report"]; rep.Driver != "mysql" || rep.Port != 3307 || !rep.ReadOnly {
		t.Fatalf("report = %+v", rep)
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

func TestLoadDebuggers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[debuggers.go]\nlaunch = { mode = \"test\", program = \"./cmd/app\" }\n[debuggers.python]\nextensions = [\".py\"]\ntransport = \"stdio\"\ncommand = [\"python3\", \"-m\", \"debugpy.adapter\"]\nlaunch = { program = \"${file}\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	goDbg := c.Debuggers["go"]
	if goDbg.Transport != "tcp" || strings.Join(goDbg.Command, " ") != "dlv dap" {
		t.Fatalf("go debugger defaults were not inherited: %+v", goDbg)
	}
	if goDbg.Launch["mode"] != "test" || goDbg.Launch["program"] != "./cmd/app" {
		t.Fatalf("go launch: %+v", goDbg.Launch)
	}
	if name, dbg, ok := c.DebuggerForPath("main.py"); !ok || name != "python" || dbg.Request != "launch" {
		t.Fatalf("python debugger: %q %+v %v", name, dbg, ok)
	}
	if name, _, ok := c.DebuggerForPath("main.go"); !ok || name != "go" {
		t.Fatalf("go debugger lookup: %q %v", name, ok)
	}
}

func TestAgentPolicies(t *testing.T) {
	a := Agents{
		Mode:  "propose",
		Allow: []string{"buffer.*"},
		Ask:   []string{"task.*"},
		Policies: map[string]Policy{
			"kimi": {Mode: "direct", Deny: []string{"git.push"}},
		},
	}
	base := a.PolicyFor("mcp")
	if base.Mode != "propose" || len(base.Allow) != 1 || len(base.Ask) != 1 || base.Deny != nil {
		t.Fatalf("default policy: %+v", base)
	}
	kimi := a.PolicyFor("kimi")
	if kimi.Mode != "direct" || len(kimi.Allow) != 1 || kimi.Deny[0] != "git.push" {
		t.Fatalf("named policy did not inherit: %+v", kimi)
	}

	project := ProjectAgents{
		Deny: []string{"git.commit"},
		Policies: map[string]Policy{
			"kimi": {Allow: []string{"*"}},
		},
	}
	effective := a.PolicyForProject("kimi", project)
	if effective.Mode != "direct" {
		t.Fatalf("project changed the mode: %+v", effective)
	}
	if len(effective.Allow) != 1 || effective.Allow[0] != "*" || len(effective.Ask) != 1 || effective.Deny[0] != "git.commit" {
		t.Fatalf("project overlay: %+v", effective)
	}
}

func TestACPPermissions(t *testing.T) {
	if got := (ACPAgents{}).PermissionMode(); got != ACPAsk {
		t.Fatalf("zero mode = %q, want ask", got)
	}
	if !(ACPAgents{}).AutoApproves("read") || (ACPAgents{}).AutoApproves("edit") {
		t.Fatal("default auto_approve must be read-only")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	body := "[agents.acp]\npermissions = \"semi\"\nauto_approve = [\"read\", \"edit\"]\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Agents.ACP.PermissionMode() != ACPSemi || !c.Agents.ACP.AutoApproves("EDIT") || c.Agents.ACP.AutoApproves("execute") {
		t.Fatalf("acp config: %+v", c.Agents.ACP)
	}
	if mode, err := ParseACPPermissions(""); err != nil || mode != ACPAsk {
		t.Fatalf("empty mode = %q, %v", mode, err)
	}
	if _, err := ParseACPPermissions("chaos"); err == nil {
		t.Fatal("invalid mode was accepted")
	}
}

func TestLoadProject(t *testing.T) {
	dir := t.TempDir()
	if p, err := LoadProject(dir); err != nil || len(p.Tasks) != 0 {
		t.Fatalf("missing .ezh.toml: %+v, %v", p, err)
	}
	body := `
[agents]
mode = "direct"
deny = ["git.push"]

[tasks.test]
command = ["go", "test", "./..."]
dir = "internal"

[tasks.lint]
command = ["go", "vet", "./..."]
`
	if err := os.WriteFile(filepath.Join(dir, ".ezh.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := LoadProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	if p.Agents.Mode != "direct" || p.Agents.Deny[0] != "git.push" {
		t.Fatalf("project agents: %+v", p.Agents)
	}
	if got := p.Tasks["test"]; len(got.Command) != 3 || got.Dir != "internal" {
		t.Fatalf("test task: %+v", got)
	}
	if err := os.WriteFile(filepath.Join(dir, ".ezh.toml"), []byte("[agents]\nmode = \"chaos\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadProject(dir); err == nil || !strings.Contains(err.Error(), "mode") {
		t.Fatalf("invalid mode: %v", err)
	}
}

func TestSaveEditorWrap(t *testing.T) {
	t.Run("creates new file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config", "config.toml")
		if err := SaveEditorWrap(path, true); err != nil {
			t.Fatal(err)
		}
		c, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if !c.Editor.WrapConfigured() || !c.Editor.SoftWrap() {
			t.Fatalf("loaded wrap = %v (configured=%v), want true", c.Editor.SoftWrap(), c.Editor.WrapConfigured())
		}
	})

	t.Run("inserts into existing editor section and preserves comments", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		orig := "# user comment\n[editor]\nkeys = \"select\"\n\n[agents]\nclaude_ide = false\n"
		if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := SaveEditorWrap(path, true); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "# user comment") || !strings.Contains(string(raw), "[agents]") {
			t.Fatalf("comments or sections lost:\n%s", raw)
		}
		c, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if c.Editor.Keys != "select" || !c.Editor.WrapConfigured() || !c.Editor.SoftWrap() {
			t.Fatalf("loaded = %+v", c.Editor)
		}

		// Updating an existing wrap key replaces it in place.
		if err := SaveEditorWrap(path, false); err != nil {
			t.Fatal(err)
		}
		c, err = Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if !c.Editor.WrapConfigured() || c.Editor.SoftWrap() {
			t.Fatalf("updated wrap = %v (configured=%v), want false", c.Editor.SoftWrap(), c.Editor.WrapConfigured())
		}
	})

	t.Run("appends editor section when absent", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte("[agents]\nclaude_ide = false\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := SaveEditorWrap(path, false); err != nil {
			t.Fatal(err)
		}
		c, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if !c.Editor.WrapConfigured() || c.Editor.SoftWrap() {
			t.Fatalf("appended wrap = %v (configured=%v), want false", c.Editor.SoftWrap(), c.Editor.WrapConfigured())
		}
	})
}

func TestSaveEditorMouseScroll(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	src := "# keep\n[editor]\nwrap = true\n\n[remote]\nssh = \"ssh-custom\"\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveEditorMouseScroll(path, "free"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, want := range []string{"# keep", "wrap = true", "mouse_scroll = \"free\"", "ssh = \"ssh-custom\""} {
		if !strings.Contains(got, want) {
			t.Errorf("saved config does not contain %q:\n%s", want, got)
		}
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Editor.MouseScroll != "free" {
		t.Fatalf("mouse_scroll = %q", cfg.Editor.MouseScroll)
	}
	if err := SaveEditorMouseScroll(path, "cursor"); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if strings.Contains(string(data), "mouse_scroll = \"free\"") || !strings.Contains(string(data), "mouse_scroll = \"cursor\"") {
		t.Fatalf("mouse scroll mode was not replaced:\n%s", data)
	}
}

func TestWrapModeAndBreakIndentConfig(t *testing.T) {
	def := Default().Editor
	if !def.WordWrap() || !def.SoftBreakIndent() {
		t.Fatalf("default wrap mode/break_indent = (%v, %v), want (true, true)", def.WordWrap(), def.SoftBreakIndent())
	}

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[editor]\nwrap = true\nwrap_mode = \"char\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Editor.WordWrap() || cfg.Editor.SoftBreakIndent() {
		t.Fatalf("char wrap_mode: wordWrap=%v breakIndent=%v, want (false, false)", cfg.Editor.WordWrap(), cfg.Editor.SoftBreakIndent())
	}

	if err := os.WriteFile(path, []byte("[editor]\nwrap_mode = \"word\"\nbreak_indent = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Editor.WordWrap() || cfg.Editor.SoftBreakIndent() {
		t.Fatalf("explicit break_indent=false: wordWrap=%v breakIndent=%v, want (true, false)", cfg.Editor.WordWrap(), cfg.Editor.SoftBreakIndent())
	}

	if err := os.WriteFile(path, []byte("[editor]\nwrap_mode = \"bogus\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected error for invalid editor.wrap_mode")
	}
}
