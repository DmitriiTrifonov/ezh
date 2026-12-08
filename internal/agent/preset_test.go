package agent

import (
	"strings"
	"testing"
)

func TestResolvePresets(t *testing.T) {
	tests := []struct {
		name    string
		command []string
		acp     bool
		want    string
	}{
		{name: "empty", command: nil, want: ""},
		{name: "unknown", command: []string{"pi", "--continue"}, want: "pi --continue"},
		{name: "kimi pty", command: []string{"kimi"}, want: "kimi"},
		{name: "kimi acp", command: []string{"kimi"}, acp: true, want: "kimi acp"},
		{name: "kimi acp args", command: []string{"kimi", "--model", "x"}, acp: true, want: "kimi acp --model x"},
		{name: "kimi full acp", command: []string{"kimi", "acp"}, acp: true, want: "kimi acp"},
		{name: "antigravity pty", command: []string{"antigravity"}, want: "agy"},
		{name: "antigravity pty args", command: []string{"antigravity", "--continue"}, want: "agy --continue"},
		{name: "antigravity acp", command: []string{"Antigravity"}, acp: true, want: "agy acp"},
		{name: "antigravity acp args", command: []string{"antigravity", "--sandbox"}, acp: true, want: "agy acp --sandbox"},
		{name: "antigravity full acp", command: []string{"antigravity", "acp", "--sandbox"}, acp: true, want: "agy acp --sandbox"},
		{name: "agy acp", command: []string{"agy", "acp", "--sandbox"}, acp: true, want: "agy acp --sandbox"},
		{name: "opencode pty", command: []string{"opencode"}, want: "opencode"},
		{name: "opencode acp", command: []string{"opencode"}, acp: true, want: "opencode acp"},
		{name: "opencode acp args", command: []string{"opencode", "--model", "x"}, acp: true, want: "opencode acp --model x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Resolve(tt.command, tt.acp)
			if strings.Join(got, " ") != tt.want {
				t.Fatalf("Resolve(%q, %v) = %q, want %q", tt.command, tt.acp, got, tt.want)
			}
		})
	}
}

func TestResolveDoesNotMutateInput(t *testing.T) {
	command := []string{"antigravity", "--sandbox"}
	_ = Resolve(command, true)
	if strings.Join(command, " ") != "antigravity --sandbox" {
		t.Fatalf("input changed: %q", command)
	}
}

func TestIsPreset(t *testing.T) {
	if !IsPreset("kimi") || !IsPreset("antigravity") || !IsPreset("Antigravity") || !IsPreset("agy") || !IsPreset("opencode") {
		t.Fatal("known CLI preset is not recognized")
	}
	if IsPreset("pi") {
		t.Fatal("unknown CLI must stay an ordinary command")
	}
}
