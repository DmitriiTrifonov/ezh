package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
