package server

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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

			info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "")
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
