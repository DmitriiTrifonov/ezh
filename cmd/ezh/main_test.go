package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/syntax"
)

func TestAgentCallTimeoutAllowsSlowStarts(t *testing.T) {
	for _, method := range []string{proto.MethodAgentRun, proto.MethodAgentACP, proto.MethodAgentRPC} {
		if got := agentCallTimeout(method); got != 60*time.Second {
			t.Fatalf("agentCallTimeout(%s) = %v, want 60s", method, got)
		}
	}
	if got := agentCallTimeout(proto.MethodAgentList); got != 5*time.Second {
		t.Fatalf("agentCallTimeout(agent.list) = %v, want 5s", got)
	}
}

func TestMCPConfig(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"mcp", "config", "--session", "project"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	var config struct {
		Servers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &config); err != nil {
		t.Fatalf("invalid JSON %q: %v", stdout.String(), err)
	}
	server := config.Servers["ezh"]
	if server.Command != "ezh" || len(server.Args) != 3 || server.Args[0] != "mcp" || server.Args[2] != "project" {
		t.Fatalf("server config: %+v", server)
	}
	wantExact := "{\n  \"mcpServers\": {\n    \"ezh\": {\n      \"command\": \"ezh\",\n      \"args\": [\n        \"mcp\",\n        \"--session\",\n        \"project\"\n      ]\n    }\n  }\n}\n"
	if stdout.String() != wantExact {
		t.Fatalf("default snippet changed:\n%s\nwant:\n%s", stdout.String(), wantExact)
	}
}

func TestMCPSessionFromEnvironment(t *testing.T) {
	t.Setenv("EZH_SESSION", "agent-session")
	name, err := namedSession("")
	if err != nil {
		t.Fatal(err)
	}
	if name != "agent-session" {
		t.Fatalf("session %q", name)
	}
}

type testMCPSnippetServer struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
}

func decodeTestMCPSnippet(t *testing.T, out string) map[string]testMCPSnippetServer {
	t.Helper()
	var snippet struct {
		Servers map[string]testMCPSnippetServer `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(out), &snippet); err != nil {
		t.Fatalf("invalid JSON %q: %v", out, err)
	}
	return snippet.Servers
}

func TestMCPConfigSpannerCGAndAll(t *testing.T) {
	home := t.TempDir()
	t.Setenv("EZH_HOME", home)
	t.Setenv("EZH_SESSION", "")
	configDir := filepath.Join(home, "config")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	globalTOML := `
[spannercg]
enabled = true
command = ["custom-sp", "serve", "--mcp"]
tools = "explore,node"
env = { PATH = "/opt/node22/bin", TOKEN_FILE = "/tmp/tok" }
`
	if err := os.WriteFile(filepath.Join(configDir, "config.toml"), []byte(globalTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	workDir := t.TempDir()
	t.Chdir(workDir)

	t.Run("spannercg only works without session", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"mcp", "config", "--server", "spannercg"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		servers := decodeTestMCPSnippet(t, stdout.String())
		sp, ok := servers["spannercg"]
		if !ok || len(servers) != 1 {
			t.Fatalf("servers = %+v, want only spannercg", servers)
		}
		if sp.Command != "custom-sp" || strings.Join(sp.Args, " ") != "serve --mcp" ||
			sp.Env["PATH"] != "/opt/node22/bin" || sp.Env["TOKEN_FILE"] != "/tmp/tok" || sp.Env["SPANNERCG_MCP_TOOLS"] != "explore,node" {
			t.Fatalf("spannercg entry = %+v", sp)
		}
	})

	t.Run("all includes ezh and enabled spannercg", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"mcp", "config", "--server", "all", "--session", "project", "--agent", "agy"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		servers := decodeTestMCPSnippet(t, stdout.String())
		if len(servers) != 2 {
			t.Fatalf("servers = %+v", servers)
		}
		ezh := servers["ezh"]
		if ezh.Command != "ezh" || strings.Join(ezh.Args, " ") != "mcp --session project --agent agy" || ezh.Env != nil {
			t.Fatalf("ezh entry = %+v", ezh)
		}
		if _, ok := servers["spannercg"]; !ok {
			t.Fatalf("missing spannercg in %+v", servers)
		}
	})

	t.Run("antigravity client with spannercg still prints JSON", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"mcp", "config", "--server", "spannercg", "--client", "antigravity"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		if strings.HasPrefix(stdout.String(), "agy ") {
			t.Fatalf("printed agy command instead of JSON: %q", stdout.String())
		}
		servers := decodeTestMCPSnippet(t, stdout.String())
		if len(servers) != 1 || servers["spannercg"].Command != "custom-sp" {
			t.Fatalf("servers = %+v", servers)
		}
	})

	t.Run("project ezh toml merge and disabled filtering", func(t *testing.T) {
		projectTOML := "[spannercg]\nenabled = false\ncommand = [\"proj-sp\"]\nenv = { EXTRA = \"1\" }\n"
		if err := os.WriteFile(filepath.Join(workDir, ".ezh.toml"), []byte(projectTOML), 0o600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		if code := run([]string{"mcp", "config", "--server", "all", "--session", "project"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		if servers := decodeTestMCPSnippet(t, stdout.String()); len(servers) != 1 {
			t.Fatalf("all included disabled spannercg: %+v", servers)
		}

		stdout.Reset()
		stderr.Reset()
		if code := run([]string{"mcp", "config", "--server", "spannercg"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		servers := decodeTestMCPSnippet(t, stdout.String())
		sp := servers["spannercg"]
		if len(servers) != 1 || sp.Command != "proj-sp" || sp.Env["PATH"] != "/opt/node22/bin" || sp.Env["EXTRA"] != "1" {
			t.Fatalf("explicit spannercg with disabled config = %+v", servers)
		}
		if err := os.Remove(filepath.Join(workDir, ".ezh.toml")); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("default command when enabled without command", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(configDir, "config.toml"), []byte("[spannercg]\nenabled = true\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		if code := run([]string{"mcp", "config", "--server", "spannercg"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		sp := decodeTestMCPSnippet(t, stdout.String())["spannercg"]
		if sp.Command != "spannercg" || strings.Join(sp.Args, " ") != "serve --mcp" || sp.Env != nil {
			t.Fatalf("default spannercg snippet = %+v", sp)
		}
		if err := os.WriteFile(filepath.Join(configDir, "config.toml"), []byte(globalTOML), 0o600); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("invalid server and invalid config", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"mcp", "config", "--server", "bogus"}, &stdout, &stderr); code != 2 {
			t.Fatalf("unknown server exit = %d", code)
		}
		if !strings.Contains(stderr.String(), "unknown server") || !strings.Contains(stderr.String(), "ezh|spannercg|all") {
			t.Fatalf("unknown server stderr = %q", stderr.String())
		}
		if err := os.WriteFile(filepath.Join(configDir, "config.toml"), []byte("[spannercg]\ncommand = [\"\"]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		stdout.Reset()
		stderr.Reset()
		if code := run([]string{"mcp", "config", "--server", "spannercg"}, &stdout, &stderr); code != 1 {
			t.Fatalf("invalid config exit = %d, stderr %q", code, stderr.String())
		}
	})
}

func TestMCPConfigAntigravity(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"mcp", "config", "--session", "project", "--client", "antigravity"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	want := "agy mcp add ezh -- ezh mcp --session project --agent antigravity\n"
	if stdout.String() != want {
		t.Fatalf("antigravity config = %q, want %q", stdout.String(), want)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"mcp", "config", "--session", "project", "--client", "agy"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if stdout.String() != want {
		t.Fatalf("agy config = %q, want %q", stdout.String(), want)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"mcp", "config", "--session", "project", "--client", "antigravity", "--agent", "agy"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	want = "agy mcp add ezh -- ezh mcp --session project --agent agy\n"
	if stdout.String() != want {
		t.Fatalf("antigravity config with --agent = %q, want %q", stdout.String(), want)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"mcp", "config", "--session", "project", "--client", "unknown"}, &stdout, &stderr); code != 2 {
		t.Fatalf("unknown client exit = %d, stderr %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), `unknown client "unknown"`) {
		t.Fatalf("unknown client message = %q", stderr.String())
	}
}

// setupMCPTestConfig writes a global config.toml under a fresh EZH_HOME and
// chdirs into an empty project dir; it returns the config dir for project
// .ezh.toml writes.
func setupMCPTestConfig(t *testing.T, globalTOML string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("EZH_HOME", home)
	t.Setenv("EZH_SESSION", "")
	configDir := filepath.Join(home, "config")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.toml"), []byte(globalTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	workDir := t.TempDir()
	t.Chdir(workDir)
	return workDir
}

// TestMCPConfigMultiServerAll checks that --server all includes ezh plus
// every effectively-enabled shared server in deterministic sorted order,
// skips disabled servers and never leaks expanded secrets.
func TestMCPConfigMultiServerAll(t *testing.T) {
	globalTOML := `
[mcp.servers.zzz]
enabled = true
command = ["zzz-mcp"]

[mcp.servers.github]
enabled = true
command = ["npx", "-y", "@mcp/server-github"]
env = { GITHUB_TOKEN = "$GITHUB_TOKEN" }

[mcp.servers.db]
enabled = true
command = ["db-mcp", "--db", "dev"]

[mcp.servers.disabled]
enabled = false
command = ["disabled-mcp"]
`
	t.Setenv("GITHUB_TOKEN", "ghp_do_not_leak")
	setupMCPTestConfig(t, globalTOML)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"mcp", "config", "--server", "all", "--session", "proj"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	out := stdout.String()
	if strings.Contains(out, "ghp_do_not_leak") {
		t.Fatalf("expanded secret leaked into snippet:\n%s", out)
	}
	servers := decodeTestMCPSnippet(t, out)
	if len(servers) != 4 {
		t.Fatalf("servers = %+v, want ezh + db + github + zzz", servers)
	}
	if _, ok := servers["disabled"]; ok {
		t.Fatalf("disabled server included: %+v", servers)
	}
	if got := servers["github"].Env["GITHUB_TOKEN"]; got != "$GITHUB_TOKEN" {
		t.Fatalf("github env = %q, want the raw reference", got)
	}
	// JSON object keys marshal sorted: check the deterministic order.
	prev := -1
	for _, name := range []string{"db", "ezh", "github", "zzz"} {
		i := strings.Index(out, "\""+name+"\":")
		if i <= prev {
			t.Fatalf("server %q out of order in:\n%s", name, out)
		}
		prev = i
	}
}

// TestMCPConfigNamedServer checks --server <name> for declared servers
// (printed even when disabled), the always-valid spannercg legacy defaults
// when undeclared, and usage + exit 2 for unknown names.
func TestMCPConfigNamedServer(t *testing.T) {
	globalTOML := `
[mcp.servers.github]
enabled = false
command = ["npx", "-y", "@mcp/server-github"]
tags = ["code-search"]
`
	setupMCPTestConfig(t, globalTOML)

	t.Run("disabled declared server still prints", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"mcp", "config", "--server", "github"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		servers := decodeTestMCPSnippet(t, stdout.String())
		if len(servers) != 1 {
			t.Fatalf("servers = %+v, want only github", servers)
		}
		gh := servers["github"]
		if gh.Command != "npx" || strings.Join(gh.Args, " ") != "-y @mcp/server-github" || gh.Env != nil {
			t.Fatalf("github entry = %+v", gh)
		}
	})

	t.Run("spannercg undeclared prints legacy defaults", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"mcp", "config", "--server", "spannercg"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		servers := decodeTestMCPSnippet(t, stdout.String())
		if len(servers) != 1 {
			t.Fatalf("servers = %+v, want only spannercg", servers)
		}
		sp := servers["spannercg"]
		if sp.Command != "spannercg" || strings.Join(sp.Args, " ") != "serve --mcp" || sp.Env != nil {
			t.Fatalf("spannercg default entry = %+v", sp)
		}
	})

	t.Run("unknown server name exits 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"mcp", "config", "--server", "nosuch"}, &stdout, &stderr); code != 2 {
			t.Fatalf("exit = %d, want 2", code)
		}
		if !strings.Contains(stderr.String(), "unknown server") || !strings.Contains(stderr.String(), "usage: ezh mcp config") {
			t.Fatalf("stderr = %q", stderr.String())
		}
		if stdout.Len() != 0 {
			t.Fatalf("unexpected stdout: %q", stdout.String())
		}
	})
}

// TestMCPConfigProfileFilter checks --profile narrowing of the shared set
// for --server all (tag intersection, "*" wildcard, untagged excluded) and
// usage + exit 2 for an unknown profile.
func TestMCPConfigProfileFilter(t *testing.T) {
	globalTOML := `
[mcp.profile.coding]
tags = ["code"]

[mcp.profile.everything]
tags = ["*"]

[mcp.servers.code1]
enabled = true
command = ["code1"]
tags = ["code"]

[mcp.servers.code2]
enabled = true
command = ["code2"]
tags = ["code", "extra"]

[mcp.servers.db1]
enabled = true
command = ["db1"]
tags = ["db"]

[mcp.servers.notag]
enabled = true
command = ["notag"]
`
	setupMCPTestConfig(t, globalTOML)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"mcp", "config", "--server", "all", "--session", "proj", "--profile", "coding"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	servers := decodeTestMCPSnippet(t, stdout.String())
	if len(servers) != 3 {
		t.Fatalf("servers = %+v, want ezh + code1 + code2", servers)
	}
	for _, name := range []string{"ezh", "code1", "code2"} {
		if _, ok := servers[name]; !ok {
			t.Fatalf("missing %q in %+v", name, servers)
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"mcp", "config", "--server", "all", "--session", "proj", "--profile", "everything"}, &stdout, &stderr); code != 0 {
		t.Fatalf("wildcard profile exit %d: %s", code, stderr.String())
	}
	if servers := decodeTestMCPSnippet(t, stdout.String()); len(servers) != 5 {
		t.Fatalf("wildcard servers = %+v, want ezh + all four shared", servers)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"mcp", "config", "--server", "all", "--session", "proj", "--profile", "nosuch"}, &stdout, &stderr); code != 2 {
		t.Fatalf("unknown profile exit = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "unknown profile") || !strings.Contains(stderr.String(), "usage: ezh mcp config") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

// TestMCPConfigRawReferences checks that snippets keep raw $VAR/${VAR}
// references and the literal {workspace} token even when the variables are
// set in the environment (Expand: false; no secret may reach the output).
func TestMCPConfigRawReferences(t *testing.T) {
	globalTOML := `
[mcp.servers.refs]
enabled = true
command = ["refs-mcp", "--root", "{workspace}", "--tok", "$PLAIN_TOKEN", "${BRACED_TOKEN}"]
env = { API_TOKEN = "$SECRET_TOKEN", MODE = "${MODE_VAR}", PLAIN = "plain-value" }
`
	t.Setenv("SECRET_TOKEN", "leaked-secret-1")
	t.Setenv("BRACED_TOKEN", "leaked-secret-2")
	t.Setenv("PLAIN_TOKEN", "leaked-secret-3")
	t.Setenv("MODE_VAR", "prod-mode")
	setupMCPTestConfig(t, globalTOML)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"mcp", "config", "--server", "refs"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	out := stdout.String()
	for _, secret := range []string{"leaked-secret-1", "leaked-secret-2", "leaked-secret-3", "prod-mode"} {
		if strings.Contains(out, secret) {
			t.Fatalf("expanded value %q leaked into snippet:\n%s", secret, out)
		}
	}
	servers := decodeTestMCPSnippet(t, out)
	srv := servers["refs"]
	if srv.Command != "refs-mcp" {
		t.Fatalf("refs command = %q", srv.Command)
	}
	wantArgs := []string{"--root", "{workspace}", "--tok", "$PLAIN_TOKEN", "${BRACED_TOKEN}"}
	if strings.Join(srv.Args, "\x00") != strings.Join(wantArgs, "\x00") {
		t.Fatalf("refs args = %q, want raw references %q", srv.Args, wantArgs)
	}
	if srv.Env["API_TOKEN"] != "$SECRET_TOKEN" || srv.Env["MODE"] != "${MODE_VAR}" || srv.Env["PLAIN"] != "plain-value" {
		t.Fatalf("refs env = %+v", srv.Env)
	}
}

// TestDoctorMCPChecks covers the doctor [mcp] resolve check and the legacy
// [spannercg] + [mcp.servers.spannercg] coexistence deprecation notice.
func TestDoctorMCPChecks(t *testing.T) {
	workDir := setupMCPTestConfig(t, "")

	t.Run("clean config is ok", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"doctor"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		out := stdout.String()
		if !strings.Contains(out, "ok") || strings.Contains(out, "note:") || strings.Contains(out, "problem:") {
			t.Fatalf("doctor output = %q", out)
		}
	})

	t.Run("legacy and new spannercg sections warn", func(t *testing.T) {
		configPath := filepath.Join(os.Getenv("EZH_HOME"), "config", "config.toml")
		if err := os.WriteFile(configPath, []byte("[spannercg]\nenabled = true\ntools = \"explore\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		projectTOML := "[mcp.servers.spannercg]\nenabled = true\ncommand = [\"spannercg\", \"serve\", \"--mcp\"]\n"
		if err := os.WriteFile(filepath.Join(workDir, ".ezh.toml"), []byte(projectTOML), 0o600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		if code := run([]string{"doctor"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		out := stdout.String()
		if !strings.Contains(out, "[mcp.servers.spannercg]") || !strings.Contains(out, "deprecated") {
			t.Fatalf("missing deprecation notice:\n%s", out)
		}
		if !strings.Contains(out, "ezh mcp config --server spannercg") || strings.Contains(out, "problem:") {
			t.Fatalf("notice must be snippet-only guidance, not a problem:\n%s", out)
		}
		if err := os.Remove(filepath.Join(workDir, ".ezh.toml")); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(configPath); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("broken mcp config is a problem", func(t *testing.T) {
		configPath := filepath.Join(os.Getenv("EZH_HOME"), "config", "config.toml")
		if err := os.WriteFile(configPath, []byte("[mcp.servers.broken]\nenabled = true\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		if code := run([]string{"doctor"}, &stdout, &stderr); code != 1 {
			t.Fatalf("exit = %d, want 1 (stderr %q)", code, stderr.String())
		}
		out := stdout.String()
		if !strings.Contains(out, "problem:") || !strings.Contains(out, "broken") || !strings.Contains(out, "command") {
			t.Fatalf("doctor output = %q", out)
		}
	})
}

func TestAgentPresetShorthand(t *testing.T) {
	t.Setenv("EZH_HOME", t.TempDir())
	t.Setenv("EZH_SESSION", "preset-test")
	for _, name := range []string{"antigravity", "agy", "pi"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"agent", name}, &stdout, &stderr); code != 1 {
			t.Fatalf("%s: exit %d, stderr %q", name, code, stderr.String())
		}
		if !strings.Contains(stderr.String(), "no session") {
			t.Fatalf("%s: stderr = %q", name, stderr.String())
		}
		if strings.Contains(stderr.String(), "usage:") {
			t.Fatalf("%s: printed usage: %q", name, stderr.String())
		}
	}
}

func TestAgentRunRequiresCommandOrDefault(t *testing.T) {
	t.Setenv("EZH_HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	if code := run([]string{"agent", "run", "--no-attach"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "-- <command> [args...]") || !strings.Contains(stderr.String(), "agents.default") {
		t.Fatalf("missing command instructions: %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("unexpected agent launch output: %q", stdout.String())
	}
}

func TestAgentACPRequiresCommand(t *testing.T) {
	t.Setenv("EZH_HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	if code := run([]string{"agent", "acp", "--no-attach"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "ezh agent acp") || !strings.Contains(stderr.String(), "kimi acp") {
		t.Fatalf("missing ACP instructions: %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("unexpected ACP launch output: %q", stdout.String())
	}
}

func TestAgentRPCRequiresCommand(t *testing.T) {
	t.Setenv("EZH_HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	if code := run([]string{"agent", "rpc", "--no-attach"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "ezh agent rpc") || !strings.Contains(stderr.String(), "ezh agent rpc pi") {
		t.Fatalf("missing RPC instructions: %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("unexpected RPC launch output: %q", stdout.String())
	}
}

// TestAgentACPProfileFlag checks that ezh agent acp accepts --mcp-profile and
// passes it through: with no session running the start fails after flag
// parsing (exit 1), not with a flag/usage error (exit 2).
func TestAgentACPProfileFlag(t *testing.T) {
	t.Setenv("EZH_HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	if code := run([]string{"agent", "acp", "--session", "s13-nosuch", "--no-attach", "--mcp-profile", "coding", "kimi", "acp"}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	if strings.Contains(stderr.String(), "flag provided but not defined") || strings.Contains(stderr.String(), "usage:") {
		t.Fatalf("unexpected flag/usage error: %q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "no session") {
		t.Fatalf("missing no-session error: %q", stderr.String())
	}
}

// TestAgentRPCRejectsProfileFlag checks that ezh agent rpc does not know
// --mcp-profile in Stage 1: the flag package rejects it with a usage error.
func TestAgentRPCRejectsProfileFlag(t *testing.T) {
	t.Setenv("EZH_HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	if code := run([]string{"agent", "rpc", "--no-attach", "--mcp-profile", "coding", "pi"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "mcp-profile") {
		t.Fatalf("missing flag rejection: %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("unexpected RPC launch output: %q", stdout.String())
	}
}

func TestAgentCommandDefaultAndOverride(t *testing.T) {
	home := t.TempDir()
	t.Setenv("EZH_HOME", home)
	if err := os.MkdirAll(filepath.Join(home, "config"), 0o700); err != nil {
		t.Fatal(err)
	}
	body := []byte("[agents]\ndefault = [\"kimi\", \"--continue\"]\n")
	if err := os.WriteFile(filepath.Join(home, "config", "config.toml"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	command, err := agentCommand(nil)
	if err != nil || strings.Join(command, " ") != "kimi --continue" {
		t.Fatalf("configured command %v, %v", command, err)
	}
	command, err = agentCommand([]string{"opencode", "run"})
	if err != nil || strings.Join(command, " ") != "opencode run" {
		t.Fatalf("explicit command %v, %v", command, err)
	}
}

func TestGrammarFetchStaysInsideHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("EZH_HOME", home)
	bin := t.TempDir()
	git := `#!/bin/sh
for last; do :; done
mkdir -p "$last/src" "$last/queries"
printf '/* generated parser */' > "$last/src/parser.c"
printf '(comment) @comment\n' > "$last/queries/highlights.scm"
`
	cc := `#!/bin/sh
out=
while [ "$#" -gt 0 ]; do
  if [ "$1" = "-o" ]; then out="$2"; shift 2; else shift; fi
done
printf 'dynamic library' > "$out"
`
	for name, body := range map[string]string{"git": git, "cc": cc} {
		path := filepath.Join(bin, name)
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var stdout, stderr bytes.Buffer
	if code := run([]string{"grammar", "fetch", "go"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	library := syntax.GrammarLibrary(filepath.Join(home, "grammars"), "go")
	if got := strings.TrimSpace(stdout.String()); got != library {
		t.Fatalf("output %q, want %q", got, library)
	}
	for _, path := range []string{library, syntax.GrammarQuery(filepath.Join(home, "grammars"), "go"), filepath.Join(home, "cache", "grammars", "go", "src", "parser.c")} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"grammar", "fetch", "ld"}, &stdout, &stderr); code != 0 {
		t.Fatalf("ld alias exit %d: %s", code, stderr.String())
	}
	ldLib := syntax.GrammarLibrary(filepath.Join(home, "grammars"), "linkerscript")
	if got := strings.TrimSpace(stdout.String()); got != ldLib {
		t.Fatalf("ld output %q, want %q", got, ldLib)
	}
	for _, path := range []string{ldLib, syntax.GrammarQuery(filepath.Join(home, "grammars"), "linkerscript")} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestLSPStatusListsLanguages(t *testing.T) {
	t.Setenv("EZH_HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	if code := run([]string{"lsp", "status"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{"go", "gopls", "rust", "rust-analyzer", "typescript"} {
		if !strings.Contains(out, want) {
			t.Errorf("lsp status does not mention %q:\n%s", want, out)
		}
	}
}

func TestLSPInstallUsage(t *testing.T) {
	t.Setenv("EZH_HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	if code := run([]string{"lsp", "install"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "supported:") || !strings.Contains(stderr.String(), "gopls") {
		t.Fatalf("install usage %q", stderr.String())
	}
}
