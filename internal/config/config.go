package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// Config is config.toml (docs/ARCHITECTURE.md, section 11). Only the parts
// implemented so far are here; unknown keys are an error so typos show up.
type Config struct {
	Editor    Editor              `toml:"editor"`
	Agents    Agents              `toml:"agents"`
	Languages map[string]Language `toml:"languages"`
	Plugins   Plugins             `toml:"plugins"`
}

// Plugins is the declarative [plugins] section. Install lists plugin sources
// in the same form as `ezh plugin add`; `ezh plugin sync` makes the installed
// set match it (docs/ARCHITECTURE.md, section 10.1).
type Plugins struct {
	Install []string `toml:"install"`
}

// Language configures one LSP language: which files it owns, where its
// workspace root is, and which server to start. An empty Command disables
// the server while keeping the language known to the editor.
type Language struct {
	Extensions  []string       `toml:"extensions"`
	RootMarkers []string       `toml:"root_markers"`
	Command     []string       `toml:"command"`
	LanguageID  string         `toml:"language_id"`
	Settings    map[string]any `toml:"settings"`
}

// Agents is the [agents] section. The top-level mode/allow/ask/deny lists are
// the default policy for MCP and ACP agents; [agents.policies.<name>]
// overrides them per agent identity (docs/ARCHITECTURE.md, section 4.4).
type Agents struct {
	Default   []string          `toml:"default"`
	ClaudeIDE bool              `toml:"claude_ide"`
	Mode      string            `toml:"mode"`
	Allow     []string          `toml:"allow"`
	Ask       []string          `toml:"ask"`
	Deny      []string          `toml:"deny"`
	Policies  map[string]Policy `toml:"policies"`
}

// Policy is one agent's access policy. Mode is "propose" (edits accumulate in
// a reviewable changeset) or "direct" (edits apply immediately). Patterns are
// method names such as "buffer.read", "lsp.*" or "*".
type Policy struct {
	Mode  string   `toml:"mode"`
	Allow []string `toml:"allow"`
	Ask   []string `toml:"ask"`
	Deny  []string `toml:"deny"`
}

// Project is the optional .ezh.toml in a project root. It never contains
// machine state and is never created automatically.
type Project struct {
	Agents ProjectAgents   `toml:"agents"`
	Tasks  map[string]Task `toml:"tasks"`
}

// ProjectAgents is the [agents] section of .ezh.toml. Unlike config.toml it
// has no command and no Claude bridge switch.
type ProjectAgents struct {
	Mode     string            `toml:"mode"`
	Allow    []string          `toml:"allow"`
	Ask      []string          `toml:"ask"`
	Deny     []string          `toml:"deny"`
	Policies map[string]Policy `toml:"policies"`
}

// Task is one named command from .ezh.toml.
type Task struct {
	Command []string `toml:"command"`
	Dir     string   `toml:"dir,omitempty"` // relative to the project root
}

// Editor is the [editor] section.
type Editor struct {
	Keys        string `toml:"keys"`         // "vim" or "select"
	TabWidth    int    `toml:"tab_width"`    // display width of a tab
	Mouse       bool   `toml:"mouse"`        // capture the mouse
	LineNumbers bool   `toml:"line_numbers"` // show the gutter
	ScrollOff   int    `toml:"scroll_off"`   // lines kept visible around the cursor
}

// Default is the configuration used when config.toml is missing.
func Default() Config {
	return Config{
		Editor:    Editor{Keys: "vim", TabWidth: 4, Mouse: true, LineNumbers: true, ScrollOff: 3},
		Agents:    Agents{ClaudeIDE: false, Mode: "propose"},
		Languages: DefaultLanguages(),
	}
}

// DefaultLanguages are the built-in LSP servers (docs/ARCHITECTURE.md,
// section 8). They are used when config.toml does not override the language;
// a missing executable only disables that language, it is not an error.
func DefaultLanguages() map[string]Language {
	return map[string]Language{
		"go": {
			Extensions: []string{".go"}, RootMarkers: []string{"go.mod", "go.work", ".git"},
			Command: []string{"gopls"}, LanguageID: "go",
		},
		"rust": {
			Extensions: []string{".rs"}, RootMarkers: []string{"Cargo.toml", "rust-toolchain.toml", ".git"},
			Command: []string{"rust-analyzer"}, LanguageID: "rust",
		},
		"python": {
			Extensions: []string{".py", ".pyi"}, RootMarkers: []string{"pyproject.toml", "setup.py", "setup.cfg", "requirements.txt", ".git"},
			Command: []string{"pyright-langserver", "--stdio"}, LanguageID: "python",
		},
		"javascript": {
			Extensions: []string{".js", ".mjs", ".cjs", ".jsx"}, RootMarkers: []string{"package.json", "jsconfig.json", ".git"},
			Command: []string{"typescript-language-server", "--stdio"}, LanguageID: "javascript",
		},
		"typescript": {
			Extensions: []string{".ts", ".mts", ".cts"}, RootMarkers: []string{"tsconfig.json", "package.json", ".git"},
			Command: []string{"typescript-language-server", "--stdio"}, LanguageID: "typescript",
		},
		"tsx": {
			Extensions: []string{".tsx"}, RootMarkers: []string{"tsconfig.json", "package.json", ".git"},
			Command: []string{"typescript-language-server", "--stdio"}, LanguageID: "typescriptreact",
		},
		"json": {
			Extensions: []string{".json", ".jsonc"}, RootMarkers: []string{"package.json", ".git"},
			Command: []string{"vscode-json-language-server", "--stdio"}, LanguageID: "json",
		},
		"c": {
			Extensions: []string{".c", ".h"}, RootMarkers: []string{"compile_commands.json", "CMakeLists.txt", ".git"},
			Command: []string{"clangd"}, LanguageID: "c",
		},
		"cpp": {
			Extensions: []string{".cc", ".cpp", ".cxx", ".hh", ".hpp", ".hxx"}, RootMarkers: []string{"compile_commands.json", "CMakeLists.txt", ".git"},
			Command: []string{"clangd"}, LanguageID: "cpp",
		},
		"lua": {
			Extensions: []string{".lua"}, RootMarkers: []string{".luarc.json", ".git"},
			Command: []string{"lua-language-server"}, LanguageID: "lua",
		},
	}
}

// Load reads path over the defaults; a missing file is not an error.
func Load(path string) (Config, error) {
	c := Default()
	defaults := DefaultLanguages()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		var sm *toml.StrictMissingError
		if errors.As(err, &sm) {
			return c, fmt.Errorf("%s: %s", path, sm.String())
		}
		return c, fmt.Errorf("%s: %w", path, err)
	}
	c.mergeLanguages(defaults)
	return c, c.validate(path)
}

// mergeLanguages fills missing fields of user-defined languages from the
// built-in defaults, so `[languages.go]` may override only the command.
func (c *Config) mergeLanguages(defaults map[string]Language) {
	if c.Languages == nil {
		c.Languages = make(map[string]Language, len(defaults))
	}
	for name, def := range defaults {
		lang, ok := c.Languages[name]
		if !ok {
			c.Languages[name] = def
			continue
		}
		if len(lang.Extensions) == 0 {
			lang.Extensions = def.Extensions
		}
		if len(lang.RootMarkers) == 0 {
			lang.RootMarkers = def.RootMarkers
		}
		if len(lang.Command) == 0 {
			lang.Command = def.Command
		}
		if lang.LanguageID == "" {
			lang.LanguageID = def.LanguageID
		}
		c.Languages[name] = lang
	}
	for name, lang := range c.Languages {
		if lang.LanguageID == "" {
			lang.LanguageID = name
			c.Languages[name] = lang
		}
	}
}

func (c Config) validate(path string) error {
	e := c.Editor
	switch {
	case e.Keys != "vim" && e.Keys != "select":
		return fmt.Errorf("%s: editor.keys = %q, want \"vim\" or \"select\"", path, e.Keys)
	case e.TabWidth < 1 || e.TabWidth > 16:
		return fmt.Errorf("%s: editor.tab_width = %d, want 1..16", path, e.TabWidth)
	case e.ScrollOff < 0:
		return fmt.Errorf("%s: editor.scroll_off = %d, want >= 0", path, e.ScrollOff)
	}
	if len(c.Agents.Default) > 0 && c.Agents.Default[0] == "" {
		return fmt.Errorf("%s: agents.default command must not be empty", path)
	}
	if err := validatePolicy(path, "agents", Policy{
		Mode: c.Agents.Mode, Allow: c.Agents.Allow, Ask: c.Agents.Ask, Deny: c.Agents.Deny,
	}); err != nil {
		return err
	}
	for name, p := range c.Agents.Policies {
		if name == "" {
			return fmt.Errorf("%s: agents.policies: empty agent name", path)
		}
		if err := validatePolicy(path, "agents.policies."+name, p); err != nil {
			return err
		}
	}
	for name, lang := range c.Languages {
		if name == "" {
			return fmt.Errorf("%s: languages: empty language name", path)
		}
		for _, ext := range lang.Extensions {
			if len(ext) < 2 || ext[0] != '.' {
				return fmt.Errorf("%s: languages.%s.extensions: %q must start with a dot", path, name, ext)
			}
		}
		if len(lang.Command) > 0 && lang.Command[0] == "" {
			return fmt.Errorf("%s: languages.%s.command must not start with an empty argument", path, name)
		}
	}
	for _, source := range c.Plugins.Install {
		if strings.TrimSpace(source) == "" {
			return fmt.Errorf("%s: plugins.install: empty source", path)
		}
	}
	return nil
}

func validatePolicy(path, key string, p Policy) error {
	switch p.Mode {
	case "", "propose", "direct":
	default:
		return fmt.Errorf("%s: %s.mode = %q, want \"propose\" or \"direct\"", path, key, p.Mode)
	}
	for _, list := range []struct {
		name string
		vals []string
	}{{"allow", p.Allow}, {"ask", p.Ask}, {"deny", p.Deny}} {
		for _, v := range list.vals {
			if strings.TrimSpace(v) == "" {
				return fmt.Errorf("%s: %s.%s: empty method pattern", path, key, list.name)
			}
		}
	}
	return nil
}

// PolicyFor returns the configured policy for an agent identity. A policy
// named after the agent overrides the top-level [agents] fields; missing
// fields inherit. An unset mode means "propose".
func (a Agents) PolicyFor(name string) Policy {
	base := Policy{Mode: a.Mode, Allow: a.Allow, Ask: a.Ask, Deny: a.Deny}
	if p, ok := a.Policies[name]; ok {
		base = MergePolicy(base, p)
	}
	return normalizePolicy(base)
}

// PolicyForProject returns the effective policy when both config.toml and the
// project's .ezh.toml define one. Project fields win.
func (a Agents) PolicyForProject(name string, project ProjectAgents) Policy {
	p := a.PolicyFor(name)
	over := Policy{Mode: project.Mode, Allow: project.Allow, Ask: project.Ask, Deny: project.Deny}
	if named, ok := project.Policies[name]; ok {
		over = MergePolicy(over, named)
	}
	return normalizePolicy(MergePolicy(p, over))
}

// MergePolicy overlays non-zero fields of over on base.
func MergePolicy(base, over Policy) Policy {
	if over.Mode != "" {
		base.Mode = over.Mode
	}
	if over.Allow != nil {
		base.Allow = over.Allow
	}
	if over.Ask != nil {
		base.Ask = over.Ask
	}
	if over.Deny != nil {
		base.Deny = over.Deny
	}
	return base
}

func normalizePolicy(p Policy) Policy {
	if p.Mode == "" {
		p.Mode = "propose"
	}
	return p
}

// LoadProject reads the optional .ezh.toml in root. A missing file is not an
// error and returns an empty project.
func LoadProject(root string) (Project, error) {
	var p Project
	if root == "" {
		return p, nil
	}
	path := filepath.Join(root, ".ezh.toml")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		var sm *toml.StrictMissingError
		if errors.As(err, &sm) {
			return p, fmt.Errorf("%s: %s", path, sm.String())
		}
		return p, fmt.Errorf("%s: %w", path, err)
	}
	if err := validatePolicy(path, "agents", Policy{
		Mode: p.Agents.Mode, Allow: p.Agents.Allow, Ask: p.Agents.Ask, Deny: p.Agents.Deny,
	}); err != nil {
		return p, err
	}
	for name, pol := range p.Agents.Policies {
		if name == "" {
			return p, fmt.Errorf("%s: agents.policies: empty agent name", path)
		}
		if err := validatePolicy(path, "agents.policies."+name, pol); err != nil {
			return p, err
		}
	}
	for name, task := range p.Tasks {
		if name == "" {
			return p, fmt.Errorf("%s: tasks: empty task name", path)
		}
		if len(task.Command) == 0 || task.Command[0] == "" {
			return p, fmt.Errorf("%s: tasks.%s.command must not be empty", path, name)
		}
	}
	return p, nil
}

// LanguageForPath returns the configured language owning path. The longest
// matching extension wins, so .tsx is not mistaken for a generic .ts rule.
func (c Config) LanguageForPath(path string) (string, Language, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	bestName, bestLen := "", 0
	for name, lang := range c.Languages {
		for _, candidate := range lang.Extensions {
			if strings.EqualFold(candidate, ext) && len(candidate) > bestLen {
				bestName, bestLen = name, len(candidate)
			}
		}
	}
	if bestName == "" {
		return "", Language{}, false
	}
	return bestName, c.Languages[bestName], true
}
