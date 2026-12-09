package plugin

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/DmitriiTrifonov/ezh/internal/config"
)

// Manifest is plugin.toml (docs/ARCHITECTURE.md, section 10.2).
type Manifest struct {
	Name         string   `toml:"name"`
	Version      string   `toml:"version"`
	API          string   `toml:"api"`
	Kind         string   `toml:"kind"` // "lua" or "process"
	Entry        string   `toml:"entry"`
	Capabilities []string `toml:"capabilities"`
}

// API version understood by this build.
const APIVersion = "1"

// Capabilities a plugin may request. Every one maps to a function of the Lua
// table ezh.*; unknown names are rejected so typos do not silently disable a
// permission.
var capabilities = []string{
	"buffer.read", "buffer.edit", "buffer.save",
	"ui.notify", "ui.panel",
	"command", "keymap", "data", "events", "task",
	"agent.preset",
}

// CapabilityList returns the known capability names in a stable order.
func CapabilityList() []string { return append([]string(nil), capabilities...) }

// KnownCapability reports whether name is a capability this build supports.
func KnownCapability(name string) bool {
	for _, c := range capabilities {
		if c == name {
			return true
		}
	}
	return false
}

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// ValidName reports whether name is usable as a plugin and folder name.
func ValidName(name string) bool { return nameRE.MatchString(name) && len(name) <= 64 }

// ParseManifest decodes and validates plugin.toml. path is only for errors.
func ParseManifest(data []byte, path string) (Manifest, error) {
	var m Manifest
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		var sm *toml.StrictMissingError
		if errors.As(err, &sm) {
			return m, fmt.Errorf("%s: %s", path, sm.String())
		}
		return m, fmt.Errorf("%s: %w", path, err)
	}
	if err := m.Validate(); err != nil {
		return m, fmt.Errorf("%s: %w", path, err)
	}
	return m, nil
}

// Validate checks the manifest fields without touching the disk.
func (m Manifest) Validate() error {
	if !ValidName(m.Name) {
		return fmt.Errorf("name = %q: use lowercase letters, digits, '.', '_' and '-', starting with a letter or digit", m.Name)
	}
	if m.API != APIVersion {
		return fmt.Errorf("api = %q: this build supports plugin API %q", m.API, APIVersion)
	}
	switch m.Kind {
	case "lua", "process":
	default:
		return fmt.Errorf("kind = %q: want \"lua\" or \"process\"", m.Kind)
	}
	if err := ValidEntry(m.Entry); err != nil {
		return fmt.Errorf("entry: %w", err)
	}
	seen := make(map[string]bool, len(m.Capabilities))
	for _, c := range m.Capabilities {
		if !KnownCapability(c) {
			return fmt.Errorf("capability %q is not supported (known: %s)", c, strings.Join(capabilities, ", "))
		}
		if seen[c] {
			return fmt.Errorf("capability %q is listed twice", c)
		}
		seen[c] = true
	}
	return nil
}

// ValidEntry reports whether entry is a relative path inside the plugin
// folder. It is stricter than filepath.Clean on purpose: plugins must not
// reach their neighbours or EZH_HOME.
func ValidEntry(entry string) error {
	if entry == "" {
		return errors.New("must not be empty")
	}
	if filepath.IsAbs(entry) {
		return errors.New("must be relative to the plugin folder")
	}
	clean := filepath.Clean(entry)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return errors.New("must stay inside the plugin folder")
	}
	return nil
}

// EntryPath joins the manifest entry to the plugin directory after checking
// that it cannot escape it.
func (m Manifest) EntryPath(dir string) (string, error) {
	if err := ValidEntry(m.Entry); err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.FromSlash(m.Entry)), nil
}

// LoadManifest reads plugin.toml from a plugin folder and checks that its
// entry exists. Process entries must be executable.
func LoadManifest(dir string) (Manifest, error) {
	path := filepath.Join(dir, "plugin.toml")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Manifest{}, errors.New("plugin.toml is missing")
	}
	if err != nil {
		return Manifest{}, err
	}
	m, err := ParseManifest(data, path)
	if err != nil {
		return Manifest{}, err
	}
	entry, err := m.EntryPath(dir)
	if err != nil {
		return Manifest{}, err
	}
	info, err := os.Stat(entry)
	if errors.Is(err, fs.ErrNotExist) {
		return Manifest{}, fmt.Errorf("entry %q does not exist", m.Entry)
	}
	if err != nil {
		return Manifest{}, err
	}
	if info.IsDir() {
		return Manifest{}, fmt.Errorf("entry %q is a directory", m.Entry)
	}
	if m.Kind == "process" && info.Mode()&0o111 == 0 {
		return Manifest{}, fmt.Errorf("process entry %q is not executable", m.Entry)
	}
	return m, nil
}

// HasCapability reports whether the plugin may use cap.
func (m Manifest) HasCapability(cap string) bool {
	for _, c := range m.Capabilities {
		if c == cap {
			return true
		}
	}
	return false
}

// NewCapabilities returns the capabilities of next that current does not
// already grant. An update that only shrinks permissions needs no prompt.
func NewCapabilities(current, next Manifest) []string {
	var out []string
	for _, c := range next.Capabilities {
		if !current.HasCapability(c) {
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return out
}

// Installed is one plugin folder found on disk.
type Installed struct {
	Manifest Manifest
	Dir      string
}

// Discover lists valid plugin folders under Paths.Plugins. Broken folders are
// reported separately so one bad plugin does not hide the others.
func Discover(p config.Paths) ([]Installed, []error) {
	entries, err := os.ReadDir(p.Plugins)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []error{err}
	}
	var (
		out  []Installed
		errs []error
	)
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		dir := filepath.Join(p.Plugins, name)
		m, err := LoadManifest(dir)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		if m.Name != name {
			errs = append(errs, fmt.Errorf("%s: manifest name is %q", name, m.Name))
			continue
		}
		out = append(out, Installed{Manifest: m, Dir: dir})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest.Name < out[j].Manifest.Name })
	return out, errs
}
