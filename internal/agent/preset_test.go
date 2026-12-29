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
		{name: "unknown", command: []string{"codex", "--continue"}, want: "codex --continue"},
		{name: "pi pty", command: []string{"pi"}, want: "pi"},
		{name: "pi pty args", command: []string{"pi", "--continue"}, want: "pi --continue"},
		{name: "pi acp fallback", command: []string{"pi"}, acp: true, want: "pi"},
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

func TestRegisterWithOptionsAndOptionsFor(t *testing.T) {
	t.Cleanup(func() { Unregister("opt-test") })
	if err := RegisterWithOptions("opt-test", "corp-opt", []string{"corp"}, []string{"corp", "acp"}, PresetOptions{ReplyNewline: true}); err != nil {
		t.Fatal(err)
	}
	got := OptionsFor([]string{"corp-opt"})
	if !got.ReplyNewline {
		t.Fatalf("OptionsFor(corp-opt) = %+v, want ReplyNewline=true", got)
	}
	if def := OptionsFor([]string{"unknown"}); def.ReplyNewline {
		t.Fatalf("OptionsFor(unknown) = %+v, want zero value", def)
	}
}

func TestResolveRPCPresets(t *testing.T) {
	tests := []struct {
		name    string
		command []string
		want    string
	}{
		{name: "empty", command: nil, want: ""},
		{name: "unknown", command: []string{"custom-rpc", "--flag"}, want: "custom-rpc --flag"},
		{name: "pi", command: []string{"pi"}, want: "pi --mode rpc"},
		{name: "pi case", command: []string{"Pi", "--no-session"}, want: "pi --mode rpc --no-session"},
		{name: "pi explicit mode", command: []string{"pi", "--mode", "rpc", "--model", "sonnet"}, want: "pi --mode rpc --model sonnet"},
		{name: "pi equals mode", command: []string{"pi", "--mode=rpc", "--no-session"}, want: "pi --mode rpc --no-session"},
		{name: "non-rpc preset", command: []string{"kimi", "--flag"}, want: "kimi --flag"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ResolveRPC(tt.command)
			if strings.Join(got, " ") != tt.want {
				t.Fatalf("ResolveRPC(%q) = %q, want %q", tt.command, got, tt.want)
			}
		})
	}
}

func TestIsPreset(t *testing.T) {
	if !IsPreset("kimi") || !IsPreset("antigravity") || !IsPreset("Antigravity") || !IsPreset("agy") || !IsPreset("opencode") || !IsPreset("pi") || !IsPreset("Pi") {
		t.Fatal("known CLI preset is not recognized")
	}
	if IsPreset("codex") {
		t.Fatal("unknown CLI must stay an ordinary command")
	}
}

func TestRegisterResolvesAndUnregisters(t *testing.T) {
	if err := Register("demo", "myagent", []string{"myagent"}, []string{"myagent", "acp"}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if !IsPreset("myagent") || !IsPreset("MyAgent") {
		t.Fatal("registered preset is not recognized case-insensitively")
	}
	if got := Resolve([]string{"myagent"}, false); strings.Join(got, " ") != "myagent" {
		t.Fatalf("pty resolve = %q", got)
	}
	if got := Resolve([]string{"MYAGENT", "--flag"}, true); strings.Join(got, " ") != "myagent acp --flag" {
		t.Fatalf("acp resolve = %q", got)
	}
	Unregister("demo")
	if IsPreset("myagent") {
		t.Fatal("preset survived Unregister")
	}
}

func TestDisplayCommandUsesExecutableBaseName(t *testing.T) {
	command := []string{"/opt/tools/demo/bin/myagent", "acp", "--sandbox"}
	got := DisplayCommand(command)
	if strings.Join(got, " ") != "myagent acp --sandbox" {
		t.Fatalf("DisplayCommand = %q, want %q", got, "myagent acp --sandbox")
	}
	if command[0] != "/opt/tools/demo/bin/myagent" {
		t.Fatalf("DisplayCommand mutated input: %q", command)
	}
	if got := DisplayCommand(nil); len(got) != 0 {
		t.Fatalf("DisplayCommand(nil) = %q", got)
	}
}

func TestRegisterRejectsDuplicates(t *testing.T) {
	if err := Register("demo", "myagent", []string{"myagent"}, nil); err != nil {
		t.Fatalf("first Register: %v", err)
	}
	defer Unregister("demo")
	if err := Register("other", "myagent", []string{"other"}, nil); err == nil {
		t.Fatal("second plugin claimed the same name")
	}
	if err := Register("demo", "kimi", []string{"kimi"}, nil); err == nil {
		t.Fatal("built-in preset was overridden")
	}
	if err := Register("demo", "", []string{"x"}, nil); err == nil {
		t.Fatal("empty name accepted")
	}
	if err := Register("demo", "empty-cmd", nil, nil); err == nil {
		t.Fatal("empty command accepted")
	}
}
