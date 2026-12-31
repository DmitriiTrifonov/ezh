package server

import (
	"sort"

	"github.com/DmitriiTrifonov/ezh/internal/acp"
	"github.com/DmitriiTrifonov/ezh/internal/config"
)

func (s *Session) agentMCPServers() []acp.MCPServer {
	sp := config.ResolveSpannerCG(s.opts.SpannerCG, s.project.SpannerCG)
	if !sp.IsEnabled() {
		return nil
	}
	cmd := sp.MCPCommand()
	args := append([]string{}, cmd[1:]...)
	envMap := sp.MCPEnv()
	env := make([]acp.MCPEnvVar, 0, len(envMap))
	for name, value := range envMap {
		env = append(env, acp.MCPEnvVar{Name: name, Value: value})
	}
	sort.Slice(env, func(i, j int) bool { return env[i].Name < env[j].Name })
	return []acp.MCPServer{{
		Name:    "spannercg",
		Command: cmd[0],
		Args:    args,
		Env:     env,
	}}
}
