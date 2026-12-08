package agent

import "strings"

// preset maps a short, stable agent name to the commands that launch its
// terminal UI and its ACP server. A preset is only a spelling for an explicit
// command: it never becomes a default, and arguments after the name are kept.
type preset struct {
	Command []string
	ACP     []string
}

var presets = map[string]preset{
	"kimi": {Command: []string{"kimi"}, ACP: []string{"kimi", "acp"}},
	// Antigravity CLI ships as `agy`; `agy acp` is its ACP stdio server.
	"antigravity": {Command: []string{"agy"}, ACP: []string{"agy", "acp"}},
	"agy":         {Command: []string{"agy"}, ACP: []string{"agy", "acp"}},
	// OpenCode's interactive TUI is `opencode`; `opencode acp` is its ACP
	// stdio server.
	"opencode": {Command: []string{"opencode"}, ACP: []string{"opencode", "acp"}},
}

// Resolve expands a known preset name into the command that starts the agent.
// Arguments after the preset name are appended, so ":agent antigravity
// --sandbox" becomes "agy --sandbox" and ":agent acp antigravity --sandbox"
// becomes "agy acp --sandbox". Unknown commands are returned unchanged.
func Resolve(command []string, acp bool) []string {
	if len(command) == 0 {
		return command
	}
	p, ok := presets[strings.ToLower(command[0])]
	if !ok {
		return command
	}
	base := p.Command
	if acp {
		base = p.ACP
	}
	extra := command[1:]
	// Accept the full spelling too: `antigravity acp` and `agy acp` both mean
	// `agy acp`, not `agy acp acp`.
	if acp && len(extra) > 0 && extra[0] == "acp" {
		extra = extra[1:]
	}
	out := make([]string, 0, len(base)+len(extra))
	out = append(out, base...)
	out = append(out, extra...)
	return out
}

// IsPreset reports whether name is a known agent preset.
func IsPreset(name string) bool {
	_, ok := presets[strings.ToLower(name)]
	return ok
}
