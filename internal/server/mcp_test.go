package server

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/acp"
	"github.com/DmitriiTrifonov/ezh/internal/config"
)

func TestACPAgentSpannerCGMCPServers(t *testing.T) {
	enabled := true
	disabled := false
	cases := []struct {
		name        string
		global      config.SpannerCG
		projectTOML string
		want        []acp.MCPServer
	}{
		{
			name:   "disabled by default",
			global: config.SpannerCG{},
			want:   nil,
		},
		{
			name: "explicitly disabled",
			global: config.SpannerCG{
				Enabled: &disabled,
			},
			want: nil,
		},
		{
			name: "global enabled",
			global: config.SpannerCG{
				Enabled: &enabled,
				Env:     map[string]string{"Z_VAR": "last", "A_VAR": "first"},
				Tools:   "explore,node",
			},
			want: []acp.MCPServer{{
				Name: "spannercg", Command: "spannercg", Args: []string{"serve", "--mcp"},
				Env: []acp.MCPEnvVar{
					{Name: "A_VAR", Value: "first"},
					{Name: "SPANNERCG_MCP_TOOLS", Value: "explore,node"},
					{Name: "Z_VAR", Value: "last"},
				},
			}},
		},
		{
			name: "single command no env",
			global: config.SpannerCG{
				Enabled: &enabled,
				Command: []string{"/opt/bin/spannercg"},
			},
			want: []acp.MCPServer{{
				Name: "spannercg", Command: "/opt/bin/spannercg", Args: []string{}, Env: []acp.MCPEnvVar{},
			}},
		},
		{
			name: "project ezh toml override",
			global: config.SpannerCG{
				Enabled: &enabled,
				Command: []string{"global-sp", "serve"},
				Env:     map[string]string{"KEEP": "global", "SHARED": "global"},
				Tools:   "explore",
			},
			projectTOML: "[spannercg]\nenabled = true\ncommand = [\"project-sp\", \"--mcp\"]\ntools = \"callers\"\nenv = { SHARED = \"project\", EXTRA = \"yes\" }\n",
			want: []acp.MCPServer{{
				Name: "spannercg", Command: "project-sp", Args: []string{"--mcp"},
				Env: []acp.MCPEnvVar{
					{Name: "EXTRA", Value: "yes"},
					{Name: "KEEP", Value: "global"},
					{Name: "SHARED", Value: "project"},
					{Name: "SPANNERCG_MCP_TOOLS", Value: "callers"},
				},
			}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GO_WANT_SERVER_ACP", "1")
			recordPath := filepath.Join(t.TempDir(), "session-new.jsonl")
			t.Setenv("EZH_TEST_ACP_MCP_FILE", recordPath)

			_, s, _, cleanup := newTestSessionWith(t, "package main\n", func(o *Options) {
				o.SpannerCG = tc.global
				dir := t.TempDir()
				if tc.projectTOML != "" {
					if err := os.WriteFile(filepath.Join(dir, ".ezh.toml"), []byte(tc.projectTOML), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				o.Dir = dir
			})
			defer cleanup()

			info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.closeACPAgent(info.ID) }()

			a := s.acpAgent(info.ID)
			if a == nil {
				t.Fatal("ACP agent not found")
			}
			if !reflect.DeepEqual(a.mcpServers, tc.want) {
				t.Fatalf("a.mcpServers = %+v, want %+v", a.mcpServers, tc.want)
			}
			a.prompt("/clear")
			if got := a.cli.SessionID(); got != "s2" {
				t.Fatalf("session id after /clear = %q, want s2", got)
			}

			data, err := os.ReadFile(recordPath)
			if err != nil {
				t.Fatal(err)
			}
			lines := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
			if len(lines) != 2 {
				t.Fatalf("recorded %d session/new requests, want 2: %s", len(lines), data)
			}
			for i, line := range lines {
				var raw map[string]json.RawMessage
				if err := json.Unmarshal(line, &raw); err != nil {
					t.Fatalf("record %d: %v", i, err)
				}
				serversRaw, ok := raw["mcpServers"]
				if !ok || string(serversRaw) == "null" {
					t.Fatalf("record %d mcpServers = %s, want JSON array", i, serversRaw)
				}
				var servers []map[string]any
				if err := json.Unmarshal(serversRaw, &servers); err != nil {
					t.Fatal(err)
				}
				if tc.want == nil {
					if string(serversRaw) != "[]" {
						t.Fatalf("record %d mcpServers = %s, want []", i, serversRaw)
					}
					continue
				}
				if len(servers) != 1 {
					t.Fatalf("record %d servers = %v", i, servers)
				}
				srv := servers[0]
				if _, hasType := srv["type"]; hasType {
					t.Fatalf("record %d emitted ACP type field: %v", i, srv)
				}
				if srv["args"] == nil || srv["env"] == nil {
					t.Fatalf("record %d args/env must be arrays: %v", i, srv)
				}
				var typed []acp.MCPServer
				if err := json.Unmarshal(serversRaw, &typed); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(typed, tc.want) {
					gotBytes, _ := json.Marshal(typed)
					wantBytes, _ := json.Marshal(tc.want)
					t.Fatalf("record %d servers = %s, want %s", i, gotBytes, wantBytes)
				}
			}
		})
	}
}

func mcpBoolPtr(v bool) *bool { return &v }

// readSessionNewRecords reads the session/new request records written by
// TestACPServerHelperProcess into EZH_TEST_ACP_MCP_FILE.
func readSessionNewRecords(t *testing.T, path string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal(line, &rec); err != nil {
			t.Fatal(err)
		}
		out = append(out, rec)
	}
	return out
}

// mcpRecordServers decodes the mcpServers array of one session/new record.
func mcpRecordServers(t *testing.T, rec map[string]any) []acp.MCPServer {
	t.Helper()
	raw, err := json.Marshal(rec["mcpServers"])
	if err != nil {
		t.Fatal(err)
	}
	var servers []acp.MCPServer
	if err := json.Unmarshal(raw, &servers); err != nil {
		t.Fatal(err)
	}
	return servers
}

func mcpNames(servers []acp.MCPServer) []string {
	names := make([]string, 0, len(servers))
	for _, srv := range servers {
		names = append(names, srv.Name)
	}
	return names
}

func TestACPAgentMCPServersOrdered(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	recordPath := filepath.Join(t.TempDir(), "session-new.jsonl")
	t.Setenv("EZH_TEST_ACP_MCP_FILE", recordPath)

	_, s, _, cleanup := newTestSessionWith(t, "package main\n", func(o *Options) {
		o.MCP = config.MCP{Servers: map[string]config.MCPServer{
			"zulu": {
				Enabled: mcpBoolPtr(true), Command: []string{"zulu-cmd", "serve"},
				Env: map[string]string{"Z_VAR": "z", "A_VAR": "a"},
			},
			"alpha": {Enabled: mcpBoolPtr(true), Command: []string{"alpha-cmd"}},
			"mike":  {Enabled: mcpBoolPtr(true), Command: []string{"mike-cmd", "--x"}},
		}}
	})
	defer cleanup()

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.closeACPAgent(info.ID) }()

	a := s.acpAgent(info.ID)
	if a == nil {
		t.Fatal("ACP agent not found")
	}
	if want := []string{"alpha", "mike", "zulu"}; !reflect.DeepEqual(mcpNames(a.mcpServers), want) {
		t.Fatalf("server names = %v, want %v", mcpNames(a.mcpServers), want)
	}
	for _, srv := range a.mcpServers {
		if srv.Name != "zulu" {
			continue
		}
		wantEnv := []acp.MCPEnvVar{{Name: "A_VAR", Value: "a"}, {Name: "Z_VAR", Value: "z"}}
		if !reflect.DeepEqual(srv.Env, wantEnv) {
			t.Fatalf("zulu env = %+v, want %+v", srv.Env, wantEnv)
		}
		if wantArgs := []string{"serve"}; !reflect.DeepEqual(srv.Args, wantArgs) {
			t.Fatalf("zulu args = %v, want %v", srv.Args, wantArgs)
		}
	}

	records := readSessionNewRecords(t, recordPath)
	if len(records) != 1 {
		t.Fatalf("recorded %d session/new requests, want 1", len(records))
	}
	raw, err := json.Marshal(records[0]["mcpServers"])
	if err != nil {
		t.Fatal(err)
	}
	var rawServers []map[string]any
	if err := json.Unmarshal(raw, &rawServers); err != nil {
		t.Fatal(err)
	}
	if len(rawServers) != 3 {
		t.Fatalf("recorded %d servers, want 3: %s", len(rawServers), raw)
	}
	for i, srv := range rawServers {
		if _, hasType := srv["type"]; hasType {
			t.Fatalf("recorded server %d emitted ACP type field: %v", i, srv)
		}
		if srv["args"] == nil || srv["env"] == nil {
			t.Fatalf("recorded server %d args/env must be arrays: %v", i, srv)
		}
	}
	if !reflect.DeepEqual(mcpRecordServers(t, records[0]), a.mcpServers) {
		t.Fatalf("wire servers = %v, want %v", mcpRecordServers(t, records[0]), a.mcpServers)
	}
}

func TestACPAgentMCPServersProfileFilter(t *testing.T) {
	mcp := config.MCP{
		Profiles: map[string]config.MCPProfile{
			"coding": {Tags: []string{"code"}},
			"db":     {Tags: []string{"db"}},
			"all":    {Tags: []string{"*"}},
		},
		Servers: map[string]config.MCPServer{
			"search": {Enabled: mcpBoolPtr(true), Command: []string{"search-cmd"}, Tags: []string{"code"}},
			"dbtool": {Enabled: mcpBoolPtr(true), Command: []string{"dbtool-cmd"}, Tags: []string{"db"}},
			"plain":  {Enabled: mcpBoolPtr(true), Command: []string{"plain-cmd"}},
		},
	}
	cases := []struct {
		name   string
		mutate func(*Options)
		want   []string
	}{
		{
			name:   "session profile keeps only matching tags",
			mutate: func(o *Options) { o.MCPProfile = "coding" },
			want:   []string{"search"},
		},
		{
			name:   "wildcard profile keeps every server including untagged",
			mutate: func(o *Options) { o.MCPProfile = "all" },
			want:   []string{"dbtool", "plain", "search"},
		},
		{
			name:   "no profile keeps every enabled server",
			mutate: nil,
			want:   []string{"dbtool", "plain", "search"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GO_WANT_SERVER_ACP", "1")
			recordPath := filepath.Join(t.TempDir(), "session-new.jsonl")
			t.Setenv("EZH_TEST_ACP_MCP_FILE", recordPath)

			_, s, _, cleanup := newTestSessionWith(t, "package main\n", func(o *Options) {
				o.MCP = mcp
				if tc.mutate != nil {
					tc.mutate(o)
				}
			})
			defer cleanup()

			info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.closeACPAgent(info.ID) }()

			a := s.acpAgent(info.ID)
			if a == nil {
				t.Fatal("ACP agent not found")
			}
			if !reflect.DeepEqual(mcpNames(a.mcpServers), tc.want) {
				t.Fatalf("server names = %v, want %v", mcpNames(a.mcpServers), tc.want)
			}
			records := readSessionNewRecords(t, recordPath)
			if len(records) != 1 {
				t.Fatalf("recorded %d session/new requests, want 1", len(records))
			}
			if !reflect.DeepEqual(mcpRecordServers(t, records[0]), a.mcpServers) {
				t.Fatalf("wire servers = %v, want %v", mcpRecordServers(t, records[0]), a.mcpServers)
			}
		})
	}

	// The default_profile of the global config applies when no session
	// profile is selected.
	t.Run("global default profile", func(t *testing.T) {
		t.Setenv("GO_WANT_SERVER_ACP", "1")
		recordPath := filepath.Join(t.TempDir(), "session-new.jsonl")
		t.Setenv("EZH_TEST_ACP_MCP_FILE", recordPath)

		mcpWithDefault := mcp
		mcpWithDefault.DefaultProfile = "db"
		_, s, _, cleanup := newTestSessionWith(t, "package main\n", func(o *Options) {
			o.MCP = mcpWithDefault
		})
		defer cleanup()

		info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.closeACPAgent(info.ID) }()

		a := s.acpAgent(info.ID)
		if a == nil {
			t.Fatal("ACP agent not found")
		}
		if want := []string{"dbtool"}; !reflect.DeepEqual(mcpNames(a.mcpServers), want) {
			t.Fatalf("server names = %v, want %v", mcpNames(a.mcpServers), want)
		}
	})
}

// TestACPAgentMCPServersExplicitProfile covers the per-agent --mcp-profile
// plumbing: an explicit profile overrides the session-level Options.MCPProfile
// (EZH_MCP_PROFILE) and reaches the recorded session/new, while an unknown
// profile fails the start fast.
func TestACPAgentMCPServersExplicitProfile(t *testing.T) {
	mcp := config.MCP{
		Profiles: map[string]config.MCPProfile{
			"coding": {Tags: []string{"code"}},
			"db":     {Tags: []string{"db"}},
		},
		Servers: map[string]config.MCPServer{
			"search": {Enabled: mcpBoolPtr(true), Command: []string{"search-cmd"}, Tags: []string{"code"}},
			"dbtool": {Enabled: mcpBoolPtr(true), Command: []string{"dbtool-cmd"}, Tags: []string{"db"}},
			"plain":  {Enabled: mcpBoolPtr(true), Command: []string{"plain-cmd"}},
		},
	}

	t.Run("explicit profile overrides session profile", func(t *testing.T) {
		t.Setenv("GO_WANT_SERVER_ACP", "1")
		recordPath := filepath.Join(t.TempDir(), "session-new.jsonl")
		t.Setenv("EZH_TEST_ACP_MCP_FILE", recordPath)

		_, s, _, cleanup := newTestSessionWith(t, "package main\n", func(o *Options) {
			o.MCP = mcp
			o.MCPProfile = "db"
		})
		defer cleanup()

		info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "coding")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.closeACPAgent(info.ID) }()

		a := s.acpAgent(info.ID)
		if a == nil {
			t.Fatal("ACP agent not found")
		}
		if want := []string{"search"}; !reflect.DeepEqual(mcpNames(a.mcpServers), want) {
			t.Fatalf("server names = %v, want %v", mcpNames(a.mcpServers), want)
		}
		records := readSessionNewRecords(t, recordPath)
		if len(records) != 1 {
			t.Fatalf("recorded %d session/new requests, want 1", len(records))
		}
		if !reflect.DeepEqual(mcpRecordServers(t, records[0]), a.mcpServers) {
			t.Fatalf("wire servers = %v, want %v", mcpRecordServers(t, records[0]), a.mcpServers)
		}
	})

	t.Run("unknown explicit profile fails start", func(t *testing.T) {
		t.Setenv("GO_WANT_SERVER_ACP", "1")
		recordPath := filepath.Join(t.TempDir(), "session-new.jsonl")
		t.Setenv("EZH_TEST_ACP_MCP_FILE", recordPath)

		_, s, _, cleanup := newTestSessionWith(t, "package main\n", func(o *Options) {
			o.MCP = mcp
		})
		defer cleanup()

		_, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "nope")
		if err == nil || !strings.Contains(err.Error(), "unknown profile") {
			t.Fatalf("startACPAgent error = %v, want one containing %q", err, "unknown profile")
		}
		s.acpMu.Lock()
		published := len(s.acpSet)
		s.acpMu.Unlock()
		if published != 0 {
			t.Fatal("a failed agent start published an agent")
		}
		if _, statErr := os.Stat(recordPath); !os.IsNotExist(statErr) {
			t.Fatalf("session/new was recorded despite the resolve error: %v", statErr)
		}
	})
}

func TestACPAgentMCPServersOffline(t *testing.T) {
	mcp := config.MCP{Servers: map[string]config.MCPServer{
		"online":  {Enabled: mcpBoolPtr(true), Command: []string{"online-cmd"}},
		"offline": {Enabled: mcpBoolPtr(true), Command: []string{"offline-cmd"}, AllowOffline: mcpBoolPtr(true)},
	}}
	cases := []struct {
		name    string
		offline bool
		want    []string
	}{
		{name: "online mode keeps every server", offline: false, want: []string{"offline", "online"}},
		{name: "offline mode keeps only allow_offline servers", offline: true, want: []string{"offline"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GO_WANT_SERVER_ACP", "1")
			recordPath := filepath.Join(t.TempDir(), "session-new.jsonl")
			t.Setenv("EZH_TEST_ACP_MCP_FILE", recordPath)

			_, s, _, cleanup := newTestSessionWith(t, "package main\n", func(o *Options) {
				o.MCP = mcp
				o.MCPOffline = tc.offline
			})
			defer cleanup()

			info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.closeACPAgent(info.ID) }()

			a := s.acpAgent(info.ID)
			if a == nil {
				t.Fatal("ACP agent not found")
			}
			if !reflect.DeepEqual(mcpNames(a.mcpServers), tc.want) {
				t.Fatalf("server names = %v, want %v", mcpNames(a.mcpServers), tc.want)
			}
			records := readSessionNewRecords(t, recordPath)
			if len(records) != 1 {
				t.Fatalf("recorded %d session/new requests, want 1", len(records))
			}
			if !reflect.DeepEqual(mcpRecordServers(t, records[0]), a.mcpServers) {
				t.Fatalf("wire servers = %v, want %v", mcpRecordServers(t, records[0]), a.mcpServers)
			}
		})
	}
}

func TestACPAgentMCPServersWorktrees(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	t.Setenv("EZH_TEST_MCP_TOKEN", "s3cret-token")
	recordPath := filepath.Join(t.TempDir(), "session-new.jsonl")
	t.Setenv("EZH_TEST_ACP_MCP_FILE", recordPath)

	_, s, cleanup := newGitTestSessionWith(t, func(o *Options) {
		o.MCP = config.MCP{Servers: map[string]config.MCPServer{
			"ws": {
				Enabled: mcpBoolPtr(true),
				Command: []string{"ws-server", "--root={workspace}"},
				Env:     map[string]string{"WS": "{workspace}/data", "TOKEN": "$EZH_TEST_MCP_TOKEN"},
			},
		}}
	})
	defer cleanup()

	dirs := make(map[string]string)
	for _, branch := range []string{"feature/one", "feature/two"} {
		info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, branch, "", "")
		if err != nil {
			t.Fatal(err)
		}
		defer func(id string) { _ = s.closeACPAgent(id) }(info.ID)

		a := s.acpAgent(info.ID)
		if a == nil {
			t.Fatal("ACP agent not found")
		}
		if !strings.HasPrefix(a.dir, s.opts.Paths.State+string(filepath.Separator)) {
			t.Fatalf("agent %s dir %q is not under the session state %q", info.ID, a.dir, s.opts.Paths.State)
		}
		if len(a.mcpServers) != 1 {
			t.Fatalf("agent %s: %d MCP servers, want 1", info.ID, len(a.mcpServers))
		}
		srv := a.mcpServers[0]
		wantArgs := []string{"--root=" + a.dir}
		wantEnv := []acp.MCPEnvVar{{Name: "TOKEN", Value: "s3cret-token"}, {Name: "WS", Value: a.dir + "/data"}}
		if !reflect.DeepEqual(srv.Args, wantArgs) || !reflect.DeepEqual(srv.Env, wantEnv) {
			t.Fatalf("agent %s: args = %v env = %+v, want args %v env %+v", info.ID, srv.Args, srv.Env, wantArgs, wantEnv)
		}
		dirs[info.ID] = a.dir

		// The transcript and the journal carry server names only.
		a.mu.Lock()
		found := false
		for _, line := range a.lines {
			if line == "mcp: ws" {
				found = true
			}
			if strings.Contains(line, "s3cret-token") {
				a.mu.Unlock()
				t.Fatalf("agent %s transcript leaks the expanded secret: %q", info.ID, a.lines)
			}
		}
		a.mu.Unlock()
		if !found {
			t.Fatalf("agent %s transcript has no mcp names line: %q", info.ID, a.lines)
		}
		journal, err := s.journal.Read(a.id)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(journal, "mcp.servers") || !strings.Contains(journal, "ws") {
			t.Fatalf("agent %s journal missing the mcp.servers entry:\n%s", info.ID, journal)
		}
		if strings.Contains(journal, "s3cret-token") {
			t.Fatalf("agent %s journal leaks the expanded secret:\n%s", info.ID, journal)
		}
	}
	if len(dirs) != 2 {
		t.Fatalf("agents are not in two worktrees: %v", dirs)
	}
	var one, two string
	for _, dir := range dirs {
		if one == "" {
			one = dir
			continue
		}
		two = dir
	}
	if one == "" || two == "" || one == two {
		t.Fatalf("worktrees are not distinct: %q, %q", one, two)
	}

	records := readSessionNewRecords(t, recordPath)
	if len(records) != 2 {
		t.Fatalf("recorded %d session/new requests, want 2", len(records))
	}
	seen := make(map[string]bool)
	for _, rec := range records {
		cwd, _ := rec["cwd"].(string)
		if cwd != one && cwd != two {
			t.Fatalf("session/new cwd %q is neither worktree (%q, %q)", cwd, one, two)
		}
		seen[cwd] = true
		servers := mcpRecordServers(t, rec)
		if len(servers) != 1 || servers[0].Name != "ws" {
			t.Fatalf("cwd %q: servers = %+v, want one ws server", cwd, servers)
		}
		if wantArgs := []string{"--root=" + cwd}; !reflect.DeepEqual(servers[0].Args, wantArgs) {
			t.Fatalf("cwd %q: args = %v, want %v", cwd, servers[0].Args, wantArgs)
		}
		wantEnv := map[string]string{"TOKEN": "s3cret-token", "WS": cwd + "/data"}
		for _, v := range servers[0].Env {
			if want, ok := wantEnv[v.Name]; !ok || want != v.Value {
				t.Fatalf("cwd %q: env %s = %q, want %q", cwd, v.Name, v.Value, wantEnv[v.Name])
			}
		}
	}
	if len(seen) != 2 {
		t.Fatalf("session/new did not cover both worktrees: %v", seen)
	}
}

func TestACPAgentMCPServersResolveErrorFailsStart(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Options)
		want   string
	}{
		{
			name: "enabled server without command",
			mutate: func(o *Options) {
				o.MCP = config.MCP{Servers: map[string]config.MCPServer{
					"broken": {Enabled: mcpBoolPtr(true)},
				}}
			},
			want: `server "broken"`,
		},
		{
			name:   "unknown session profile",
			mutate: func(o *Options) { o.MCPProfile = "nope" },
			want:   "unknown profile",
		},
		{
			name: "missing env var while expanding",
			mutate: func(o *Options) {
				o.MCP = config.MCP{Servers: map[string]config.MCPServer{
					"broken": {
						Enabled: mcpBoolPtr(true), Command: []string{"c"},
						Env: map[string]string{"X": "$EZH_TEST_MCP_ABSENT_VAR"},
					},
				}}
			},
			want: "EZH_TEST_MCP_ABSENT_VAR",
		},
		{
			name: "unknown token",
			mutate: func(o *Options) {
				o.MCP = config.MCP{Servers: map[string]config.MCPServer{
					"broken": {Enabled: mcpBoolPtr(true), Command: []string{"c", "{nowhere}"}},
				}}
			},
			want: "unknown token",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GO_WANT_SERVER_ACP", "1")
			recordPath := filepath.Join(t.TempDir(), "session-new.jsonl")
			t.Setenv("EZH_TEST_ACP_MCP_FILE", recordPath)

			_, s, _, cleanup := newTestSessionWith(t, "package main\n", tc.mutate)
			defer cleanup()

			_, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("startACPAgent error = %v, want one containing %q", err, tc.want)
			}
			s.acpMu.Lock()
			published := len(s.acpSet)
			s.acpMu.Unlock()
			if published != 0 {
				t.Fatal("a failed agent start published an agent")
			}
			if _, statErr := os.Stat(recordPath); !os.IsNotExist(statErr) {
				t.Fatalf("session/new was recorded despite the resolve error: %v", statErr)
			}
		})
	}
}
