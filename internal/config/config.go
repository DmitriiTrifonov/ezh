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

// Agents is the [agents] section.
type Agents struct {
	Default   []string `toml:"default"`
	ClaudeIDE bool     `toml:"claude_ide"`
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
		Agents:    Agents{ClaudeIDE: false},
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
	return nil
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
