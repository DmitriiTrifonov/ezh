package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/pelletier/go-toml/v2"
)

// Config is config.toml (docs/ARCHITECTURE.md, section 11). Only the parts
// implemented so far are here; unknown keys are an error so typos show up.
type Config struct {
	Editor Editor `toml:"editor"`
	Agents Agents `toml:"agents"`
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
		Editor: Editor{Keys: "vim", TabWidth: 4, Mouse: true, LineNumbers: true, ScrollOff: 3},
		Agents: Agents{ClaudeIDE: false},
	}
}

// Load reads path over the defaults; a missing file is not an error.
func Load(path string) (Config, error) {
	c := Default()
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
	return c, c.validate(path)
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
	return nil
}
