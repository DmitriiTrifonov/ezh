package server

import (
	"os"
	"sort"

	"github.com/DmitriiTrifonov/ezh/internal/acp"
	"github.com/DmitriiTrifonov/ezh/internal/config"
)

// agentMCPServers resolves the shared MCP server set for an ACP agent whose
// workspace is dir (the worktree dir when the agent runs with --worktree),
// narrowed by profile (the per-agent profile, or the session-level
// Options.MCPProfile when empty). It calls config.ResolveMCP in Expand mode:
// $VAR/${VAR} references and the {workspace} token are expanded in memory
// here and only here, never logged. Resolve errors (unknown profile, missing
// env var, enabled server without command, ...) fail fast so the agent never
// starts with a broken server set; the result is an immutable snapshot
// published before the agent and reused verbatim on /clear. Servers and env
// entries are sorted by name; an empty set yields nil.
func (s *Session) agentMCPServers(dir, profile string) ([]acp.MCPServer, error) {
	if profile == "" {
		profile = s.opts.MCPProfile
	}
	legacy := config.ResolveSpannerCG(s.opts.SpannerCG, s.project.SpannerCG)
	resolved, err := config.ResolveMCP(s.opts.MCP, s.project.MCP, legacy, config.ResolveSel{
		Profile:   profile,
		Workspace: dir,
		Offline:   s.opts.MCPOffline,
		Expand:    true,
		Getenv:    os.Getenv,
	})
	if err != nil {
		return nil, err
	}
	if len(resolved) == 0 {
		return nil, nil
	}
	out := make([]acp.MCPServer, 0, len(resolved))
	for _, srv := range resolved {
		env := make([]acp.MCPEnvVar, 0, len(srv.Env))
		for name, value := range srv.Env {
			env = append(env, acp.MCPEnvVar{Name: name, Value: value})
		}
		sort.Slice(env, func(i, j int) bool { return env[i].Name < env[j].Name })
		out = append(out, acp.MCPServer{
			Name:    srv.Name,
			Command: srv.Command[0],
			Args:    append([]string{}, srv.Command[1:]...),
			Env:     env,
		})
	}
	// ResolveMCP already returns name-sorted servers; sort again so the wire
	// order stays deterministic even if that contract ever changes.
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// mcpServerNames lists the server names of a resolved set, for transcript
// lines and journal entries that must never carry env values.
func mcpServerNames(servers []acp.MCPServer) []string {
	names := make([]string, 0, len(servers))
	for _, srv := range servers {
		names = append(names, srv.Name)
	}
	return names
}
