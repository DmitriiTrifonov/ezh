package config

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

// MCP is the shared [mcp] section (docs/tasks/24-shared-mcp.md). One server
// set is declared here in config.toml and .ezh.toml, narrowed by profiles and
// tags, and passed to ACP agents or printed for PTY/external agents. The
// legacy [spannercg] section keeps working untouched; it is merged as the
// lowest layer for the server name "spannercg".
type MCP struct {
	DefaultProfile string                `toml:"default_profile"`
	Profiles       map[string]MCPProfile `toml:"profile"`
	Servers        map[string]MCPServer  `toml:"servers"`
}

// MCPProfile is one named tag set. A server is included under the profile
// when its tags intersect the profile tags; the profile tag "*" matches every
// server, and untagged servers are excluded while a profile is active.
type MCPProfile struct {
	Tags []string `toml:"tags"`
}

// MCPServer is one shared MCP server declaration. Enabled defaults to false
// at every layer; env values normally hold $VAR/${VAR} references that are
// expanded from the process environment at resolution time (in memory only).
type MCPServer struct {
	Enabled      *bool             `toml:"enabled"`
	Command      []string          `toml:"command"`
	Env          map[string]string `toml:"env"`
	Tags         []string          `toml:"tags"`
	AllowOffline *bool             `toml:"allow_offline"`
}

// ResolveSel selects how ResolveMCP resolves the server set.
type ResolveSel struct {
	// Profile is the per-agent selection (flag > session env). Empty falls
	// back to the project, then global default_profile.
	Profile string
	// Workspace is the consuming agent's directory (the worktree dir when
	// the agent runs with --worktree); it substitutes {workspace}.
	Workspace string
	// Offline is the machine/session offline guard (EZH_MCP_OFFLINE). Project
	// config can never disable it; servers without an authoritative
	// allow_offline = true are excluded.
	Offline bool
	// Expand is true for the ACP wire (in-memory $VAR/${VAR} and {workspace}
	// expansion via Getenv) and false for raw `ezh mcp config` snippets,
	// which must keep unexpanded references.
	Expand bool
	// Getenv reads process environment variables; used only when Expand is
	// true (defaults to os.Getenv).
	Getenv func(string) string
}

// ResolvedServer is one server as an agent should receive it.
type ResolvedServer struct {
	Name    string
	Command []string
	Env     map[string]string
	Tags    []string
}

// secretEnvNameRe matches env variable names that look like they carry a
// secret; in .ezh.toml their values must be $VAR/${VAR} references.
var secretEnvNameRe = regexp.MustCompile(`(?i)(token|secret|password|api[_-]?key|passwd)`)

// validateMCP checks the [mcp] section of path. isProject marks .ezh.toml,
// which is committed to the repo: it must not carry literal secret-shaped env
// values. The offline-relaxation guard (project allow_offline = true against
// a globally defined server) needs the global layer and lives in ResolveMCP.
func validateMCP(path, key string, section MCP, isProject bool) error {
	for name, prof := range section.Profiles {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("%s: %s.profile: empty profile name", path, key)
		}
		for _, tag := range prof.Tags {
			if strings.TrimSpace(tag) == "" {
				return fmt.Errorf("%s: %s.profile.%s.tags: empty tag", path, key, name)
			}
		}
	}
	for name, srv := range section.Servers {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("%s: %s.servers: empty server name", path, key)
		}
		if len(srv.Command) > 0 && strings.TrimSpace(srv.Command[0]) == "" {
			return fmt.Errorf("%s: %s.servers.%s.command must not start with an empty argument", path, key, name)
		}
		for _, tag := range srv.Tags {
			if strings.TrimSpace(tag) == "" {
				return fmt.Errorf("%s: %s.servers.%s.tags: empty tag", path, key, name)
			}
		}
		for envName, value := range srv.Env {
			if strings.TrimSpace(envName) == "" {
				return fmt.Errorf("%s: %s.servers.%s.env: variable name must not be empty", path, key, name)
			}
			if isProject && secretEnvNameRe.MatchString(envName) && !strings.Contains(value, "$") {
				return fmt.Errorf("%s: %s.servers.%s.env.%s: secret-looking values must use $VAR or ${VAR} references in .ezh.toml", path, key, name, envName)
			}
		}
	}
	return nil
}

// ResolveMCP merges the legacy [spannercg] base (server name "spannercg"
// only), the global and project [mcp.servers] layers, applies the offline,
// profile and tag filters and the selection-specific expansion, and returns
// the servers sorted by name. It is pure (no I/O beyond the optional Getenv)
// and safe on any goroutine. Resolve errors fail fast: unknown profile,
// enabled server without command, disallowed project allow_offline override,
// missing env var while expanding, unknown {token}.
func ResolveMCP(global, project MCP, legacy SpannerCG, sel ResolveSel) ([]ResolvedServer, error) {
	profile := sel.Profile
	if profile == "" {
		profile = project.DefaultProfile
	}
	if profile == "" {
		profile = global.DefaultProfile
	}
	var profileTags []string
	profileWildcard := false
	if profile != "" {
		prof, ok := project.Profiles[profile]
		if !ok {
			prof, ok = global.Profiles[profile]
		}
		if !ok {
			return nil, fmt.Errorf("mcp: unknown profile %q", profile)
		}
		profileTags = prof.Tags
		for _, tag := range profileTags {
			if tag == "*" {
				profileWildcard = true
			}
		}
	}

	legacyPresent := legacy.Enabled != nil || len(legacy.Command) > 0 || len(legacy.Env) > 0 || legacy.Tools != ""
	names := make([]string, 0, len(global.Servers)+len(project.Servers)+1)
	seen := make(map[string]bool, len(global.Servers)+len(project.Servers)+1)
	for name := range global.Servers {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	for name := range project.Servers {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	if legacyPresent && !seen[SpannerCGServerName] {
		names = append(names, SpannerCGServerName)
	}

	getenv := sel.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}

	out := make([]ResolvedServer, 0, len(names))
	for _, name := range names {
		var (
			enabled      *bool
			command      []string
			env          map[string]string
			tags         []string
			allowOffline *bool
		)
		// Legacy [spannercg] base layer, replicating ResolveSpannerCG's
		// semantics: tools become SPANNERCG_MCP_TOOLS unless the env already
		// has that key; there is no default command here (applied below only
		// when no layer set one).
		if name == SpannerCGServerName && legacyPresent {
			enabled = legacy.Enabled
			if len(legacy.Command) > 0 {
				command = append([]string(nil), legacy.Command...)
			}
			env = make(map[string]string, len(legacy.Env)+1)
			for k, v := range legacy.Env {
				env[k] = v
			}
			if legacy.Tools != "" {
				if _, ok := env["SPANNERCG_MCP_TOOLS"]; !ok {
					env["SPANNERCG_MCP_TOOLS"] = legacy.Tools
				}
			}
		}
		if g, ok := global.Servers[name]; ok {
			if g.Enabled != nil {
				enabled = g.Enabled
			}
			if len(g.Command) > 0 {
				command = append([]string(nil), g.Command...)
			}
			if len(g.Env) > 0 {
				if env == nil {
					env = make(map[string]string, len(g.Env))
				}
				for k, v := range g.Env {
					env[k] = v
				}
			}
			if len(g.Tags) > 0 {
				tags = append([]string(nil), g.Tags...)
			}
			if g.AllowOffline != nil {
				allowOffline = g.AllowOffline
			}
		}
		if p, ok := project.Servers[name]; ok {
			// Fail-closed offline guard: the global config is authoritative.
			// A committed .ezh.toml may not relax a server to allow_offline
			// when the global layer defines it without approval, or while
			// offline mode is enforced at all.
			if p.AllowOffline != nil && *p.AllowOffline {
				g, globalDefined := global.Servers[name]
				globalApproved := globalDefined && g.AllowOffline != nil && *g.AllowOffline
				if !globalApproved {
					if globalDefined {
						return nil, fmt.Errorf("mcp: project cannot set allow_offline = true for server %q: the global config defines it without allow_offline", name)
					}
					if sel.Offline {
						return nil, fmt.Errorf("mcp: project cannot set allow_offline = true for server %q while offline mode is enforced", name)
					}
				}
			}
			if p.Enabled != nil {
				enabled = p.Enabled
			}
			if len(p.Command) > 0 {
				command = append([]string(nil), p.Command...)
			}
			if len(p.Env) > 0 {
				if env == nil {
					env = make(map[string]string, len(p.Env))
				}
				for k, v := range p.Env {
					env[k] = v
				}
			}
			if len(p.Tags) > 0 {
				tags = append([]string(nil), p.Tags...)
			}
			if p.AllowOffline != nil {
				allowOffline = p.AllowOffline
			}
		}

		// 1. enabled filter: true only; the default at every layer is false.
		if enabled == nil || !*enabled {
			continue
		}
		// 2. offline filter: only servers with an effective allow_offline = true.
		if sel.Offline && !(allowOffline != nil && *allowOffline) {
			continue
		}
		// 3. profile filter: intersection of tags, "*" matches all, untagged
		// servers are excluded while a profile is active.
		if profile != "" && !profileWildcard && !tagsIntersect(tags, profileTags) {
			continue
		}
		// An enabled server needs a command from some layer; the legacy
		// "spannercg" name keeps its historical default.
		if len(command) == 0 {
			if name == SpannerCGServerName {
				command = []string{"spannercg", "serve", "--mcp"}
			} else {
				return nil, fmt.Errorf("mcp: server %q is enabled but no layer defines command", name)
			}
		}
		// 4./5. token validation and optional expansion of command and env.
		for i, arg := range command {
			expanded, err := resolveMCPString(name, fmt.Sprintf("command[%d]", i), arg, sel.Workspace, sel.Expand, getenv)
			if err != nil {
				return nil, err
			}
			command[i] = expanded
		}
		if len(env) > 0 {
			for k, v := range env {
				expanded, err := resolveMCPString(name, "env "+k, v, sel.Workspace, sel.Expand, getenv)
				if err != nil {
					return nil, err
				}
				env[k] = expanded
			}
		}
		out = append(out, ResolvedServer{Name: name, Command: command, Env: env, Tags: tags})
	}
	// 6. deterministic name-sorted output.
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// SpannerCGServerName is the shared MCP server name reserved for the legacy
// [spannercg] section.
const SpannerCGServerName = "spannercg"

func tagsIntersect(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

// resolveMCPString expands one command argument or env value. While expanding
// it validates tokens: {workspace} is the only known token, every other
// {...} is an error (in both Expand modes). With Expand it also substitutes
// $VAR/${VAR} via getenv (a missing variable is an error) and replaces
// {workspace} with workspace; without Expand the raw reference text is
// preserved for `ezh mcp config` snippets.
func resolveMCPString(server, where, s, workspace string, expand bool, getenv func(string) string) (string, error) {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		switch {
		case s[i] == '$' && i+1 < len(s) && s[i+1] == '{':
			if end := strings.IndexByte(s[i+2:], '}'); end >= 0 && isMCPEnvName(s[i+2:i+2+end]) {
				name := s[i+2 : i+2+end]
				raw := s[i : i+end+3]
				if expand {
					v := getenv(name)
					if v == "" {
						return "", fmt.Errorf("mcp: server %q: environment variable %s (%s) is not set", server, name, where)
					}
					b.WriteString(v)
				} else {
					b.WriteString(raw)
				}
				i += len(raw)
				continue
			}
			b.WriteByte(s[i])
			i++
		case s[i] == '$' && i+1 < len(s) && isMCPEnvStart(s[i+1]):
			j := i + 1
			for j < len(s) && isMCPEnvChar(s[j]) {
				j++
			}
			name := s[i+1 : j]
			if expand {
				v := getenv(name)
				if v == "" {
					return "", fmt.Errorf("mcp: server %q: environment variable %s (%s) is not set", server, name, where)
				}
				b.WriteString(v)
			} else {
				b.WriteString(s[i:j])
			}
			i = j
		case s[i] == '{':
			if end := strings.IndexByte(s[i:], '}'); end > 0 {
				token := s[i+1 : i+end]
				if token != "workspace" {
					return "", fmt.Errorf("mcp: server %q: unknown token {%s} in %s (only {workspace} is supported)", server, token, where)
				}
				if expand {
					b.WriteString(workspace)
				} else {
					b.WriteString(s[i : i+end+1])
				}
				i += end + 1
				continue
			}
			b.WriteByte(s[i])
			i++
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String(), nil
}

func isMCPEnvStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isMCPEnvChar(c byte) bool {
	return isMCPEnvStart(c) || (c >= '0' && c <= '9')
}

func isMCPEnvName(name string) bool {
	if name == "" || !isMCPEnvStart(name[0]) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !isMCPEnvChar(name[i]) {
			return false
		}
	}
	return true
}
