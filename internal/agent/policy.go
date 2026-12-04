package agent

import (
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/config"
)

// Decision is what a policy says about one Core API method.
type Decision uint8

const (
	Allow Decision = iota
	Ask
	Deny
)

// Decide evaluates method against a policy. Deny wins over ask, ask over
// allow. When any of allow/ask/deny is configured, a method that matches none
// of them is denied (an allow-list); an empty policy allows everything.
func Decide(policy config.Policy, method string) Decision {
	configured := len(policy.Allow) > 0 || len(policy.Ask) > 0 || len(policy.Deny) > 0
	for _, pattern := range policy.Deny {
		if Match(pattern, method) {
			return Deny
		}
	}
	for _, pattern := range policy.Ask {
		if Match(pattern, method) {
			return Ask
		}
	}
	for _, pattern := range policy.Allow {
		if Match(pattern, method) {
			return Allow
		}
	}
	if configured {
		return Deny
	}
	return Allow
}

// Match reports whether a policy pattern covers method. Supported patterns
// are exact names ("buffer.read"), a namespace prefix ("lsp.*", which also
// matches "lsp") and the catch-all "*".
func Match(pattern, method string) bool {
	switch {
	case pattern == "*":
		return true
	case pattern == method:
		return true
	case strings.HasSuffix(pattern, ".*"):
		prefix := strings.TrimSuffix(pattern, ".*")
		return method == prefix || strings.HasPrefix(method, prefix+".")
	default:
		return false
	}
}

// Mode returns the effective editing mode for a policy.
func Mode(policy config.Policy) string {
	if policy.Mode == "direct" {
		return "direct"
	}
	return "propose"
}
