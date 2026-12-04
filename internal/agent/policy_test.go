package agent

import (
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/config"
)

func TestDecide(t *testing.T) {
	p := config.Policy{
		Allow: []string{"buffer.*", "lsp.*", "git.status"},
		Ask:   []string{"buffer.edit", "git.stage"},
		Deny:  []string{"git.commit", "buffer.edit.special"},
	}
	cases := []struct {
		method string
		want   Decision
	}{
		{"buffer.read", Allow},
		{"buffer.edit", Ask},
		{"buffer.edit.special", Deny},
		{"git.status", Allow},
		{"git.stage", Ask},
		{"git.commit", Deny},
		{"git.diff", Deny}, // no allow entry: an allow-list denies the rest
		{"lsp.hover", Allow},
	}
	for _, c := range cases {
		if got := Decide(p, c.method); got != c.want {
			t.Errorf("Decide(%q) = %v, want %v", c.method, got, c.want)
		}
	}
	if got := Decide(config.Policy{}, "anything"); got != Allow {
		t.Fatalf("empty policy decides %v", got)
	}
}

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		pattern, method string
		want            bool
	}{
		{"*", "buffer.read", true},
		{"buffer.read", "buffer.read", true},
		{"buffer.read", "buffer.write", false},
		{"lsp.*", "lsp.hover", true},
		{"lsp.*", "lsp", true},
		{"lsp.*", "lspx.hover", false},
		{"git.*", "git.status", true},
		{"git.*", "buffer.read", false},
	} {
		if got := Match(c.pattern, c.method); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.pattern, c.method, got, c.want)
		}
	}
}
