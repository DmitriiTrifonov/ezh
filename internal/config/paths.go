// Package config resolves EZH_HOME paths and loads config.toml.
//
// Everything ezh writes to disk lives under a single root (EZH_HOME,
// ~/.ezh by default). See docs/ARCHITECTURE.md, section 11.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// EnvHome is the environment variable that overrides the root folder.
const EnvHome = "EZH_HOME"

// PortableDirName is a folder next to the executable that switches ezh into
// portable mode when EZH_HOME is not set.
const PortableDirName = "ezh-home"

// maxSocketPath is the longest Unix socket path we create. sun_path is 104
// bytes on macOS and 108 on Linux, including the trailing NUL.
const maxSocketPath = 103

// Source says how the root folder was chosen.
type Source string

const (
	SourceEnv      Source = "env"      // $EZH_HOME
	SourcePortable Source = "portable" // ezh-home/ next to the binary
	SourceDefault  Source = "default"  // ~/.ezh
)

// Paths lists every location ezh uses. All of them are inside Home, except a
// socket fallback (see SocketPath).
type Paths struct {
	Home   string
	Source Source

	Config   string // config.toml, init.lua, plugins.lock — the only part for dotfiles
	Plugins  string // plugin clones
	Data     string // per-plugin writable data
	Grammars string
	LSP      string
	State    string // undo history, sessions, layouts, agent logs
	Cache    string // safe to delete
	Run      string // sockets and pid files
	Logs     string
}

// Env abstracts the process environment so resolution is testable.
type Env struct {
	Getenv     func(string) string
	UserHome   func() (string, error)
	Executable func() (string, error)
	IsDir      func(string) bool
}

// OSEnv is the real process environment.
var OSEnv = Env{
	Getenv:     os.Getenv,
	UserHome:   os.UserHomeDir,
	Executable: os.Executable,
	IsDir: func(p string) bool {
		fi, err := os.Stat(p)
		return err == nil && fi.IsDir()
	},
}

// Resolve picks the root folder: $EZH_HOME, then ezh-home/ next to the
// executable, then ~/.ezh. It does not create anything on disk.
func Resolve(env Env) (Paths, error) {
	if h := env.Getenv(EnvHome); h != "" {
		abs, err := filepath.Abs(h)
		if err != nil {
			return Paths{}, fmt.Errorf("resolve %s: %w", EnvHome, err)
		}
		return newPaths(abs, SourceEnv), nil
	}

	if exe, err := env.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		p := filepath.Join(filepath.Dir(exe), PortableDirName)
		if env.IsDir(p) {
			return newPaths(p, SourcePortable), nil
		}
	}

	uh, err := env.UserHome()
	if err != nil {
		return Paths{}, fmt.Errorf("find user home: %w", err)
	}
	if uh == "" {
		return Paths{}, errors.New("find user home: empty path")
	}
	return newPaths(filepath.Join(uh, ".ezh"), SourceDefault), nil
}

func newPaths(home string, src Source) Paths {
	j := func(s string) string { return filepath.Join(home, s) }
	return Paths{
		Home:     home,
		Source:   src,
		Config:   j("config"),
		Plugins:  j("plugins"),
		Data:     j("data"),
		Grammars: j("grammars"),
		LSP:      j("lsp"),
		State:    j("state"),
		Cache:    j("cache"),
		Run:      j("run"),
		Logs:     j("logs"),
	}
}

// ConfigFile is the path of the main config file.
func (p Paths) ConfigFile() string { return filepath.Join(p.Config, "config.toml") }

// PluginData is the only folder a plugin may write to.
func (p Paths) PluginData(plugin string) string { return filepath.Join(p.Data, plugin) }

// SocketPath returns the socket for a session. When the path under Run would
// exceed the OS limit, it falls back to $TMPDIR/ezh-<uid>/ and reports
// fallback=true; the caller then leaves a pointer file in Run.
func (p Paths) SocketPath(session string) (path string, fallback bool) {
	name := session + ".sock"
	path = filepath.Join(p.Run, name)
	if len(path) <= maxSocketPath {
		return path, false
	}
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("ezh-%d", os.Getuid()))
	return filepath.Join(dir, name), true
}

// All returns every folder in a stable order, for `ezh where`.
func (p Paths) All() []struct{ Name, Path string } {
	return []struct{ Name, Path string }{
		{"home", p.Home},
		{"config", p.Config},
		{"plugins", p.Plugins},
		{"data", p.Data},
		{"grammars", p.Grammars},
		{"lsp", p.LSP},
		{"state", p.State},
		{"cache", p.Cache},
		{"run", p.Run},
		{"logs", p.Logs},
	}
}
