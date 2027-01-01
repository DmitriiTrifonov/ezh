package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMCPTOML(t *testing.T) {
	dir := t.TempDir()
	globalPath := filepath.Join(dir, "config.toml")
	globalTOML := `
[mcp]
default_profile = "coding"

[mcp.profile.coding]
tags = ["db", "code-search"]

[mcp.profile.all]
tags = ["*"]

[mcp.servers.github]
enabled = true
command = ["npx", "-y", "@mcp/server-github"]
env = { GITHUB_TOKEN = "$GITHUB_TOKEN" }
tags = ["code-search"]
allow_offline = true

[mcp.servers.localdb]
command = ["sqlite3", "app.db"]
`
	if err := os.WriteFile(globalPath, []byte(globalTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(globalPath)
	if err != nil {
		t.Fatal(err)
	}
	m := cfg.MCP
	if m.DefaultProfile != "coding" {
		t.Fatalf("default_profile = %q", m.DefaultProfile)
	}
	if !reflect.DeepEqual(m.Profiles["coding"].Tags, []string{"db", "code-search"}) {
		t.Fatalf("profile coding = %+v", m.Profiles["coding"])
	}
	if !reflect.DeepEqual(m.Profiles["all"].Tags, []string{"*"}) {
		t.Fatalf("profile all = %+v", m.Profiles["all"])
	}
	gh := m.Servers["github"]
	if gh.Enabled == nil || !*gh.Enabled {
		t.Fatal("github not enabled")
	}
	if !reflect.DeepEqual(gh.Command, []string{"npx", "-y", "@mcp/server-github"}) {
		t.Fatalf("github command = %v", gh.Command)
	}
	if gh.Env["GITHUB_TOKEN"] != "$GITHUB_TOKEN" {
		t.Fatalf("github env = %v", gh.Env)
	}
	if !reflect.DeepEqual(gh.Tags, []string{"code-search"}) {
		t.Fatalf("github tags = %v", gh.Tags)
	}
	if gh.AllowOffline == nil || !*gh.AllowOffline {
		t.Fatal("github allow_offline not parsed")
	}
	if m.Servers["localdb"].Enabled != nil {
		t.Fatal("localdb enabled must default to unset (false)")
	}

	projDir := filepath.Join(dir, "proj")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	projectTOML := `
[mcp]
default_profile = "local"

[mcp.profile.local]
tags = ["local"]

[mcp.servers.localdb]
enabled = true
command = ["sqlite3", "app.db"]
env = { DB_TOKEN = "$DB_TOKEN" }
tags = ["local"]
allow_offline = false
`
	if err := os.WriteFile(filepath.Join(projDir, ".ezh.toml"), []byte(projectTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	proj, err := LoadProject(projDir)
	if err != nil {
		t.Fatal(err)
	}
	if proj.MCP.DefaultProfile != "local" || proj.MCP.Servers["localdb"].Env["DB_TOKEN"] != "$DB_TOKEN" {
		t.Fatalf("project mcp = %+v", proj.MCP)
	}
	if lo := proj.MCP.Servers["localdb"]; lo.Enabled == nil || !*lo.Enabled ||
		lo.AllowOffline == nil || *lo.AllowOffline {
		t.Fatalf("project localdb = %+v", lo)
	}
}

func TestMCPTOMLRejectsTypos(t *testing.T) {
	globalCases := []struct{ name, body, want string }{
		{"default_profile typo", "[mcp]\ndefualt_profile = \"x\"\n", "defualt_profile"},
		{"offline key rejected", "[mcp]\noffline = true\n", "offline"},
		{"unknown key", "[mcp]\nunknown = true\n", "unknown"},
		{"servers typo", "[mcp]\nservres = 1\n", "servres"},
		{"enabled typo", "[mcp.servers.a]\nenbaled = true\n", "enbaled"},
		{"allow_offline typo", "[mcp.servers.a]\nallow_offlinee = true\n", "allow_offlinee"},
		{"command typo", "[mcp.servers.a]\ncmd = [\"x\"]\n", "cmd"},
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
	projectCases := []struct{ name, body, want string }{
		{"default_profile typo", "[mcp]\ndefualt_profile = \"x\"\n", "defualt_profile"},
		{"offline key rejected", "[mcp]\noffline = true\n", "offline"},
		{"enabled typo", "[mcp.servers.a]\nenbaled = true\n", "enbaled"},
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

func TestMCPValidation(t *testing.T) {
	// Empty want means the config must load without error.
	globalCases := []struct{ name, body, want string }{
		{"blank command arg", "[mcp.servers.a]\nenabled = true\ncommand = [\"  \", \"serve\"]\n", "command must not start with an empty argument"},
		{"blank env name", "[mcp.servers.a]\nenabled = true\nenv = { \" \" = \"x\" }\n", "variable name must not be empty"},
		{"empty server name", "[mcp.servers.\" \"]\nenabled = true\n", "empty server name"},
		{"empty profile name", "[mcp.profile.\" \"]\ntags = [\"x\"]\n", "empty profile name"},
		{"empty server tag", "[mcp.servers.a]\nenabled = true\ntags = [\" \"]\n", "empty tag"},
		{"empty profile tag", "[mcp.profile.p]\ntags = [\" \"]\n", "empty tag"},
		{"secret literal allowed globally", "[mcp.servers.a]\nenabled = true\nenv = { GITHUB_TOKEN = \"abc\" }\n", ""},
	}
	for _, tc := range globalCases {
		t.Run("global "+tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("Load error = %v, want none", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want substring %q", err, tc.want)
			}
		})
	}
	projectCases := []struct{ name, body, want string }{
		{"secret token literal", "[mcp.servers.a]\nenabled = true\ncommand = [\"x\"]\nenv = { GITHUB_TOKEN = \"ghp_abc\" }\n", "secret-looking"},
		{"secret api key literal", "[mcp.servers.a]\nenabled = true\ncommand = [\"x\"]\nenv = { MY_API_KEY = \"k\" }\n", "secret-looking"},
		{"secret password literal", "[mcp.servers.a]\nenabled = true\ncommand = [\"x\"]\nenv = { USER_PASSWORD = \"p\" }\n", "secret-looking"},
		{"secret passwd literal", "[mcp.servers.a]\nenabled = true\ncommand = [\"x\"]\nenv = { BACKUP_PASSWD = \"p\" }\n", "secret-looking"},
		{"secret literal literal", "[mcp.servers.a]\nenabled = true\ncommand = [\"x\"]\nenv = { VAULT_SECRET = \"s\" }\n", "secret-looking"},
		{"token $ reference allowed", "[mcp.servers.a]\nenabled = true\ncommand = [\"x\"]\nenv = { GITHUB_TOKEN = \"$GITHUB_TOKEN\" }\n", ""},
		{"token ${} reference allowed", "[mcp.servers.a]\nenabled = true\ncommand = [\"x\"]\nenv = { GITHUB_TOKEN = \"${GITHUB_TOKEN}\" }\n", ""},
		{"non-secret literal allowed", "[mcp.servers.a]\nenabled = true\ncommand = [\"x\"]\nenv = { LOG_LEVEL = \"debug\" }\n", ""},
		{"blank command arg", "[mcp.servers.a]\nenabled = true\ncommand = [\"\"]\n", "command must not start with an empty argument"},
		{"blank env name", "[mcp.servers.a]\nenabled = true\ncommand = [\"x\"]\nenv = { \"\" = \"x\" }\n", "variable name must not be empty"},
	}
	for _, tc := range projectCases {
		t.Run("project "+tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, ".ezh.toml"), []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := LoadProject(dir)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("LoadProject error = %v, want none", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("LoadProject error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestResolveMCPDefaultsDisabled(t *testing.T) {
	got, err := ResolveMCP(MCP{}, MCP{}, SpannerCG{}, ResolveSel{})
	if err != nil || len(got) != 0 {
		t.Fatalf("zero resolve = %+v, %v", got, err)
	}
	glob := MCP{Servers: map[string]MCPServer{
		"a": {Command: []string{"a"}}, // enabled unset -> disabled
	}}
	proj := MCP{Servers: map[string]MCPServer{
		"b": {Enabled: boolPtr(false), Command: []string{"b"}},
	}}
	got, err = ResolveMCP(glob, proj, SpannerCG{}, ResolveSel{})
	if err != nil || len(got) != 0 {
		t.Fatalf("disabled servers resolved: %+v, %v", got, err)
	}
	got, err = ResolveMCP(MCP{}, MCP{}, SpannerCG{Enabled: boolPtr(false)}, ResolveSel{})
	if err != nil || len(got) != 0 {
		t.Fatalf("disabled legacy resolved: %+v, %v", got, err)
	}
	// Legacy without enabled stays disabled even with command and tools.
	got, err = ResolveMCP(MCP{}, MCP{}, SpannerCG{Command: []string{"sp"}, Tools: "t"}, ResolveSel{})
	if err != nil || len(got) != 0 {
		t.Fatalf("legacy without enabled resolved: %+v, %v", got, err)
	}
}

func TestResolveMCPLegacySynthesis(t *testing.T) {
	legacy := SpannerCG{Enabled: boolPtr(true), Tools: "explore,node", Env: map[string]string{"FOO": "bar"}}
	got, err := ResolveMCP(MCP{}, MCP{}, legacy, ResolveSel{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d servers, want 1: %+v", len(got), got)
	}
	srv := got[0]
	if srv.Name != "spannercg" {
		t.Fatalf("name = %q", srv.Name)
	}
	if !reflect.DeepEqual(srv.Command, []string{"spannercg", "serve", "--mcp"}) {
		t.Fatalf("default command = %v", srv.Command)
	}
	wantEnv := map[string]string{"FOO": "bar", "SPANNERCG_MCP_TOOLS": "explore,node"}
	if !reflect.DeepEqual(srv.Env, wantEnv) {
		t.Fatalf("env = %v, want %v", srv.Env, wantEnv)
	}
	if len(legacy.Env) != 1 {
		t.Fatalf("ResolveMCP mutated legacy env: %v", legacy.Env)
	}

	// An explicit SPANNERCG_MCP_TOOLS beats the tools synthesis.
	legacy2 := SpannerCG{Enabled: boolPtr(true), Tools: "ignored", Env: map[string]string{"SPANNERCG_MCP_TOOLS": "explicit"}}
	got, err = ResolveMCP(MCP{}, MCP{}, legacy2, ResolveSel{})
	if err != nil || got[0].Env["SPANNERCG_MCP_TOOLS"] != "explicit" {
		t.Fatalf("explicit tools lost: %+v, %v", got, err)
	}

	// A legacy command is used instead of the default.
	legacy3 := SpannerCG{Enabled: boolPtr(true), Command: []string{"my-sp", "serve"}}
	got, err = ResolveMCP(MCP{}, MCP{}, legacy3, ResolveSel{})
	if err != nil || !reflect.DeepEqual(got[0].Command, []string{"my-sp", "serve"}) {
		t.Fatalf("legacy command = %+v, %v", got, err)
	}
}

func TestResolveMCPLayerMerge(t *testing.T) {
	glob := MCP{Servers: map[string]MCPServer{
		"x": {
			Enabled: boolPtr(true),
			Command: []string{"global-cmd", "--flag"},
			Env:     map[string]string{"A": "ga", "B": "gb"},
			Tags:    []string{"t1"},
		},
	}}
	proj := MCP{Servers: map[string]MCPServer{
		"x": {
			Command: []string{"project-cmd"},
			Env:     map[string]string{"B": "pb", "C": "pc"},
		},
	}}
	got, err := ResolveMCP(glob, proj, SpannerCG{}, ResolveSel{})
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	srv := got[0]
	if !reflect.DeepEqual(srv.Command, []string{"project-cmd"}) {
		t.Fatalf("command = %v, want project command", srv.Command)
	}
	wantEnv := map[string]string{"A": "ga", "B": "pb", "C": "pc"}
	if !reflect.DeepEqual(srv.Env, wantEnv) {
		t.Fatalf("env = %v, want %v", srv.Env, wantEnv)
	}
	if !reflect.DeepEqual(srv.Tags, []string{"t1"}) {
		t.Fatalf("tags = %v, want global tags kept (project tags empty)", srv.Tags)
	}

	// Non-empty project tags replace, never merge.
	proj2 := MCP{Servers: map[string]MCPServer{"x": {Tags: []string{"t2", "t3"}}}}
	got, err = ResolveMCP(glob, proj2, SpannerCG{}, ResolveSel{})
	if err != nil || !reflect.DeepEqual(got[0].Tags, []string{"t2", "t3"}) {
		t.Fatalf("tags = %+v, %v", got, err)
	}

	// Project enabled=false overrides global true.
	proj3 := MCP{Servers: map[string]MCPServer{"x": {Enabled: boolPtr(false)}}}
	got, err = ResolveMCP(glob, proj3, SpannerCG{}, ResolveSel{})
	if err != nil || len(got) != 0 {
		t.Fatalf("project disable ignored: %+v, %v", got, err)
	}

	// Project enabled=true works when no layer set it.
	glob2 := MCP{Servers: map[string]MCPServer{"x": {Command: []string{"x"}}}}
	proj4 := MCP{Servers: map[string]MCPServer{"x": {Enabled: boolPtr(true)}}}
	got, err = ResolveMCP(glob2, proj4, SpannerCG{}, ResolveSel{})
	if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0].Command, []string{"x"}) {
		t.Fatalf("project enable ignored: %+v, %v", got, err)
	}
}

func TestResolveMCPLegacyCoexistence(t *testing.T) {
	legacy := SpannerCG{Enabled: boolPtr(true), Command: []string{"legacy-cmd"}, Tools: "explore", Env: map[string]string{"A": "legacy"}}
	glob := MCP{Servers: map[string]MCPServer{
		"spannercg": {
			Command: []string{"new-cmd", "--mcp"},
			Env:     map[string]string{"B": "global", "SPANNERCG_MCP_TOOLS": "explicit"},
		},
	}}
	proj := MCP{Servers: map[string]MCPServer{
		"spannercg": {Env: map[string]string{"A": "project"}},
	}}
	got, err := ResolveMCP(glob, proj, legacy, ResolveSel{})
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	srv := got[0]
	if !reflect.DeepEqual(srv.Command, []string{"new-cmd", "--mcp"}) {
		t.Fatalf("new section command did not win: %v", srv.Command)
	}
	wantEnv := map[string]string{"A": "project", "B": "global", "SPANNERCG_MCP_TOOLS": "explicit"}
	if !reflect.DeepEqual(srv.Env, wantEnv) {
		t.Fatalf("env = %v, want %v", srv.Env, wantEnv)
	}
	// enabled stays true from the legacy layer (no mcp layer set it).

	// The new section alone (no legacy) works like any other server.
	got, err = ResolveMCP(MCP{Servers: map[string]MCPServer{
		"spannercg": {Enabled: boolPtr(true), Command: []string{"sp2"}},
	}}, MCP{}, SpannerCG{}, ResolveSel{})
	if err != nil || len(got) != 1 || got[0].Name != "spannercg" {
		t.Fatalf("new-section-only spannercg: %+v, %v", got, err)
	}
	// ... and keeps the historical default command when no layer sets one.
	got, err = ResolveMCP(MCP{Servers: map[string]MCPServer{
		"spannercg": {Enabled: boolPtr(true)},
	}}, MCP{}, SpannerCG{}, ResolveSel{})
	if err != nil || !reflect.DeepEqual(got[0].Command, []string{"spannercg", "serve", "--mcp"}) {
		t.Fatalf("spannercg default command = %+v, %v", got, err)
	}
}

func TestResolveMCPProfiles(t *testing.T) {
	glob := MCP{
		DefaultProfile: "coding",
		Profiles: map[string]MCPProfile{
			"coding": {Tags: []string{"db"}},
			"all":    {Tags: []string{"*"}},
		},
		Servers: map[string]MCPServer{
			"db1":    {Enabled: boolPtr(true), Command: []string{"db"}, Tags: []string{"db"}},
			"web1":   {Enabled: boolPtr(true), Command: []string{"web"}, Tags: []string{"web"}},
			"plain1": {Enabled: boolPtr(true), Command: []string{"plain"}},
		},
	}
	names := func(srvs []ResolvedServer) []string {
		out := make([]string, 0, len(srvs))
		for _, s := range srvs {
			out = append(out, s.Name)
		}
		return out
	}

	// Global default_profile applies when no profile is selected.
	got, err := ResolveMCP(glob, MCP{}, SpannerCG{}, ResolveSel{})
	if err != nil || !reflect.DeepEqual(names(got), []string{"db1"}) {
		t.Fatalf("global default profile: %+v, %v", names(got), err)
	}
	// An explicit profile wins over the defaults.
	got, err = ResolveMCP(glob, MCP{}, SpannerCG{}, ResolveSel{Profile: "all"})
	if err != nil || !reflect.DeepEqual(names(got), []string{"db1", "plain1", "web1"}) {
		t.Fatalf("wildcard profile: %+v, %v", names(got), err)
	}
	// Unknown profiles fail fast.
	if _, err := ResolveMCP(glob, MCP{}, SpannerCG{}, ResolveSel{Profile: "nope"}); err == nil ||
		!strings.Contains(err.Error(), "unknown profile") {
		t.Fatalf("unknown profile error = %v", err)
	}
	// Project default_profile wins over the global one.
	proj := MCP{DefaultProfile: "all"}
	got, err = ResolveMCP(glob, proj, SpannerCG{}, ResolveSel{})
	if err != nil || !reflect.DeepEqual(names(got), []string{"db1", "plain1", "web1"}) {
		t.Fatalf("project default profile: %+v, %v", names(got), err)
	}
	// A project profile of the same name replaces the global one.
	proj2 := MCP{Profiles: map[string]MCPProfile{"coding": {Tags: []string{"web"}}}}
	got, err = ResolveMCP(glob, proj2, SpannerCG{}, ResolveSel{})
	if err != nil || !reflect.DeepEqual(names(got), []string{"web1"}) {
		t.Fatalf("project profile override: %+v, %v", names(got), err)
	}
	// Untagged servers are excluded while a profile is active, tagged
	// servers need a non-empty intersection.
	got, err = ResolveMCP(glob, MCP{}, SpannerCG{}, ResolveSel{Profile: "coding"})
	if err != nil || !reflect.DeepEqual(names(got), []string{"db1"}) {
		t.Fatalf("tag intersection: %+v, %v", names(got), err)
	}
	// No profile anywhere: everything enabled passes.
	glob2 := MCP{Servers: glob.Servers}
	got, err = ResolveMCP(glob2, MCP{}, SpannerCG{}, ResolveSel{})
	if err != nil || !reflect.DeepEqual(names(got), []string{"db1", "plain1", "web1"}) {
		t.Fatalf("no profile: %+v, %v", names(got), err)
	}
}

func TestResolveMCPOffline(t *testing.T) {
	glob := MCP{Servers: map[string]MCPServer{
		"ok":   {Enabled: boolPtr(true), Command: []string{"ok"}, AllowOffline: boolPtr(true)},
		"nope": {Enabled: boolPtr(true), Command: []string{"nope"}},
	}}
	names := func(srvs []ResolvedServer) []string {
		out := make([]string, 0, len(srvs))
		for _, s := range srvs {
			out = append(out, s.Name)
		}
		return out
	}

	got, err := ResolveMCP(glob, MCP{}, SpannerCG{}, ResolveSel{Offline: true})
	if err != nil || !reflect.DeepEqual(names(got), []string{"ok"}) {
		t.Fatalf("offline filter: %+v, %v", names(got), err)
	}
	got, err = ResolveMCP(glob, MCP{}, SpannerCG{}, ResolveSel{})
	if err != nil || !reflect.DeepEqual(names(got), []string{"nope", "ok"}) {
		t.Fatalf("online keeps all: %+v, %v", names(got), err)
	}

	// A project may not relax a server the global config defines without
	// allow_offline — even when offline mode is not currently enforced.
	proj := MCP{Servers: map[string]MCPServer{"nope": {AllowOffline: boolPtr(true)}}}
	if _, err := ResolveMCP(glob, proj, SpannerCG{}, ResolveSel{}); err == nil ||
		!strings.Contains(err.Error(), "allow_offline") {
		t.Fatalf("project relaxation of global server: error = %v", err)
	}
	// While offline mode is enforced a project-only server may not grant
	// itself allow_offline either (global is authoritative).
	proj2 := MCP{Servers: map[string]MCPServer{
		"fresh": {Enabled: boolPtr(true), Command: []string{"f"}, AllowOffline: boolPtr(true)},
	}}
	if _, err := ResolveMCP(MCP{}, proj2, SpannerCG{}, ResolveSel{Offline: true}); err == nil ||
		!strings.Contains(err.Error(), "allow_offline") {
		t.Fatalf("project relaxation under offline: error = %v", err)
	}
	// ... but outside offline enforcement it is allowed.
	got, err = ResolveMCP(MCP{}, proj2, SpannerCG{}, ResolveSel{})
	if err != nil || !reflect.DeepEqual(names(got), []string{"fresh"}) {
		t.Fatalf("project-only allow_offline online: %+v, %v", names(got), err)
	}
	// A project may tighten (false) an approved server; offline then excludes it.
	proj3 := MCP{Servers: map[string]MCPServer{"ok": {AllowOffline: boolPtr(false)}}}
	got, err = ResolveMCP(glob, proj3, SpannerCG{}, ResolveSel{Offline: true})
	if err != nil || len(got) != 0 {
		t.Fatalf("project tightening ignored: %+v, %v", names(got), err)
	}
	// Project agreeing with a global approval is not a relaxation.
	globApproved := MCP{Servers: map[string]MCPServer{
		"ok": {Enabled: boolPtr(true), Command: []string{"ok"}, AllowOffline: boolPtr(true)},
	}}
	got, err = ResolveMCP(globApproved, MCP{Servers: map[string]MCPServer{"ok": {AllowOffline: boolPtr(true)}}}, SpannerCG{}, ResolveSel{Offline: true})
	if err != nil || !reflect.DeepEqual(names(got), []string{"ok"}) {
		t.Fatalf("global-approved + project true: %+v, %v", names(got), err)
	}
	// Legacy has no allow_offline: excluded while offline is enforced.
	got, err = ResolveMCP(MCP{}, MCP{}, SpannerCG{Enabled: boolPtr(true)}, ResolveSel{Offline: true})
	if err != nil || len(got) != 0 {
		t.Fatalf("legacy under offline: %+v, %v", names(got), err)
	}
}

func TestResolveMCPExpand(t *testing.T) {
	envvals := map[string]string{"MSG": "hello", "TOK": "s3cret"}
	getenv := func(k string) string { return envvals[k] }
	glob := MCP{Servers: map[string]MCPServer{
		"a": {
			Enabled: boolPtr(true),
			Command: []string{"run", "--root", "{workspace}", "--msg", "$MSG", "${TOK}"},
			Env:     map[string]string{"AUTH": "$TOK", "PLAIN": "literal"},
		},
	}}

	// Expand=true expands $VAR/${VAR} and {workspace} in memory.
	got, err := ResolveMCP(glob, MCP{}, SpannerCG{}, ResolveSel{Expand: true, Workspace: "/wt/one", Getenv: getenv})
	if err != nil || len(got) != 1 {
		t.Fatalf("expand resolve: %+v, %v", got, err)
	}
	wantCmd := []string{"run", "--root", "/wt/one", "--msg", "hello", "s3cret"}
	if !reflect.DeepEqual(got[0].Command, wantCmd) {
		t.Fatalf("expanded command = %v, want %v", got[0].Command, wantCmd)
	}
	wantEnv := map[string]string{"AUTH": "s3cret", "PLAIN": "literal"}
	if !reflect.DeepEqual(got[0].Env, wantEnv) {
		t.Fatalf("expanded env = %v, want %v", got[0].Env, wantEnv)
	}

	// Expand=false preserves the raw reference text (CLI snippets).
	got, err = ResolveMCP(glob, MCP{}, SpannerCG{}, ResolveSel{Expand: false, Workspace: "/wt/one"})
	if err != nil || len(got) != 1 {
		t.Fatalf("raw resolve: %+v, %v", got, err)
	}
	wantRaw := []string{"run", "--root", "{workspace}", "--msg", "$MSG", "${TOK}"}
	if !reflect.DeepEqual(got[0].Command, wantRaw) {
		t.Fatalf("raw command = %v, want %v", got[0].Command, wantRaw)
	}
	if got[0].Env["AUTH"] != "$TOK" || got[0].Env["PLAIN"] != "literal" {
		t.Fatalf("raw env = %v", got[0].Env)
	}

	// A missing variable fails only while expanding.
	glob2 := MCP{Servers: map[string]MCPServer{
		"a": {Enabled: boolPtr(true), Command: []string{"x", "$EZH_MCP_NOPE"}},
	}}
	if _, err := ResolveMCP(glob2, MCP{}, SpannerCG{}, ResolveSel{Expand: true, Getenv: getenv}); err == nil ||
		!strings.Contains(err.Error(), "EZH_MCP_NOPE") {
		t.Fatalf("missing var error = %v", err)
	}
	got, err = ResolveMCP(glob2, MCP{}, SpannerCG{}, ResolveSel{Expand: false})
	if err != nil || got[0].Command[1] != "$EZH_MCP_NOPE" {
		t.Fatalf("raw mode must not require vars: %+v, %v", got, err)
	}
	// Without Getenv the process environment is used.
	t.Setenv("EZH_MCP_TEST_VAR", "from-env")
	glob3 := MCP{Servers: map[string]MCPServer{
		"a": {Enabled: boolPtr(true), Command: []string{"x", "$EZH_MCP_TEST_VAR"}},
	}}
	got, err = ResolveMCP(glob3, MCP{}, SpannerCG{}, ResolveSel{Expand: true})
	if err != nil || got[0].Command[1] != "from-env" {
		t.Fatalf("os.Getenv default: %+v, %v", got, err)
	}

	// Unknown {tokens} fail fast in both modes.
	glob4 := MCP{Servers: map[string]MCPServer{
		"a": {Enabled: boolPtr(true), Command: []string{"x", "{bogus}"}},
	}}
	for _, expand := range []bool{true, false} {
		if _, err := ResolveMCP(glob4, MCP{}, SpannerCG{}, ResolveSel{Expand: expand}); err == nil ||
			!strings.Contains(err.Error(), "unknown token") {
			t.Fatalf("unknown token (expand=%v): error = %v", expand, err)
		}
	}
	// ${} is malformed and rejected too.
	glob5 := MCP{Servers: map[string]MCPServer{
		"a": {Enabled: boolPtr(true), Command: []string{"x", "${}"}},
	}}
	if _, err := ResolveMCP(glob5, MCP{}, SpannerCG{}, ResolveSel{Expand: true, Getenv: getenv}); err == nil ||
		!strings.Contains(err.Error(), "unknown token") {
		t.Fatalf("malformed ${}: error = %v", err)
	}
	// Stray $ without a valid name stays literal.
	glob6 := MCP{Servers: map[string]MCPServer{
		"a": {Enabled: boolPtr(true), Command: []string{"x", "100$", "$5", "cost$"}},
	}}
	got, err = ResolveMCP(glob6, MCP{}, SpannerCG{}, ResolveSel{Expand: true, Getenv: getenv})
	if err != nil || !reflect.DeepEqual(got[0].Command, []string{"x", "100$", "$5", "cost$"}) {
		t.Fatalf("literal $ handling: %+v, %v", got, err)
	}
	// Env values expand too, unknown tokens in env values fail.
	glob7 := MCP{Servers: map[string]MCPServer{
		"a": {Enabled: boolPtr(true), Command: []string{"x"}, Env: map[string]string{"E": "{nope}"}},
	}}
	if _, err := ResolveMCP(glob7, MCP{}, SpannerCG{}, ResolveSel{Expand: true, Getenv: getenv}); err == nil ||
		!strings.Contains(err.Error(), "unknown token") {
		t.Fatalf("env token error = %v", err)
	}
}

func TestResolveMCPCommandRequired(t *testing.T) {
	glob := MCP{Servers: map[string]MCPServer{
		"a": {Enabled: boolPtr(true)}, // no command anywhere
		"b": {Enabled: boolPtr(true), Command: []string{"b"}},
		"c": {Command: []string{"c"}}, // disabled
	}}
	if _, err := ResolveMCP(glob, MCP{}, SpannerCG{}, ResolveSel{}); err == nil ||
		!strings.Contains(err.Error(), "command") {
		t.Fatalf("missing command error = %v", err)
	}
	// A disabled server without a command never errors.
	glob2 := MCP{Servers: map[string]MCPServer{
		"b": {Enabled: boolPtr(true), Command: []string{"b"}},
		"c": {Command: []string{"c"}},
	}}
	got, err := ResolveMCP(glob2, MCP{}, SpannerCG{}, ResolveSel{})
	if err != nil || len(got) != 1 || got[0].Name != "b" {
		t.Fatalf("disabled without command: %+v, %v", got, err)
	}
}

func TestResolveMCPSortedAndIsolated(t *testing.T) {
	mk := func() MCP {
		return MCP{Servers: map[string]MCPServer{
			"zeta":  {Enabled: boolPtr(true), Command: []string{"z"}, Env: map[string]string{"Z": "1"}, Tags: []string{"t"}},
			"alpha": {Enabled: boolPtr(true), Command: []string{"a"}, Env: map[string]string{"A": "1"}, Tags: []string{"t"}},
			"mid":   {Enabled: boolPtr(true), Command: []string{"m"}, Env: map[string]string{"M": "1"}, Tags: []string{"t"}},
		}}
	}
	glob := mk()
	first, err := ResolveMCP(glob, MCP{}, SpannerCG{}, ResolveSel{})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		got, err := ResolveMCP(glob, MCP{}, SpannerCG{}, ResolveSel{})
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, s := range got {
			names = append(names, s.Name)
		}
		if !reflect.DeepEqual(names, []string{"alpha", "mid", "zeta"}) {
			t.Fatalf("run %d: names = %v, want sorted", i, names)
		}
	}

	// Copy isolation: mutating results never touches the inputs, and
	// successive resolutions are independent.
	got := first
	got[0].Command[0] = "mutated"
	got[0].Env["A"] = "mutated"
	got[0].Tags[0] = "mutated"
	if glob.Servers["alpha"].Command[0] != "a" || glob.Servers["alpha"].Env["A"] != "1" ||
		glob.Servers["alpha"].Tags[0] != "t" {
		t.Fatal("resolved server aliases global config")
	}
	again, err := ResolveMCP(glob, MCP{}, SpannerCG{}, ResolveSel{})
	if err != nil || again[0].Command[0] != "a" || again[0].Env["A"] != "1" {
		t.Fatalf("resolution not isolated: %+v, %v", again, err)
	}

	// Project layers are isolated the same way.
	proj := MCP{Servers: map[string]MCPServer{
		"p": {Enabled: boolPtr(true), Command: []string{"pcmd"}, Env: map[string]string{"P": "1"}},
	}}
	got, err = ResolveMCP(MCP{}, proj, SpannerCG{}, ResolveSel{})
	if err != nil {
		t.Fatal(err)
	}
	got[0].Command[0] = "mutated"
	got[0].Env["P"] = "mutated"
	if proj.Servers["p"].Command[0] != "pcmd" || proj.Servers["p"].Env["P"] != "1" {
		t.Fatal("resolved server aliases project config")
	}
}
