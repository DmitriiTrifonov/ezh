package plugin

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/DmitriiTrifonov/ezh/internal/config"
)

// PresetOptions holds optional per-preset behavior flags passed by Lua plugins
// via ezh.preset(name, command, acp, opts).
type PresetOptions struct {
	ReplyNewline bool
}

// Buffer is the plugin's view of an open document.
type Buffer struct {
	Path    string
	Name    string
	Text    string
	Dirty   bool
	Version uint64
}

// API is the part of the Core API available to Lua plugins. The server
// implements it on top of its core goroutine; the plugin package never
// touches core.Core directly (docs/ARCHITECTURE.md, section 13).
type API interface {
	Buffer(path string) (Buffer, error)
	Buffers() ([]Buffer, error)
	Edit(path string, version uint64, start, end int, text string) (uint64, error)
	Save(path string) error
	Open(path string) error
	Reveal(path string, line, col int) error
	Panel(title, text string) error
	Notify(text string) error
	Task(name string) (string, error)
	RegisterCommand(plugin, name, detail string) error
	RegisterKey(plugin, mode, key, command string) error
	RegisterPreset(plugin, name string, command, acp []string, opts PresetOptions) error
	UnregisterPlugin(plugin string) error
}

// HostOptions configure the plugin host of one session.
type HostOptions struct {
	Paths      config.Paths
	Session    string
	Socket     string
	ProjectDir string
	API        API
	// OnError reports a plugin that failed to load, crashed or returned an
	// error from a callback. It must not block for long.
	OnError func(plugin string, err error)
	// Log receives host diagnostics; nil discards them.
	Log io.Writer
}

// Host loads installed plugins and owns their Lua states and processes.
type Host struct {
	opts HostOptions

	mu    sync.Mutex
	lua   []*luaPlugin
	procs []*processPlugin
	done  bool
	wg    sync.WaitGroup
}

// NewHost returns an empty host.
func NewHost(opt HostOptions) *Host { return &Host{opts: opt} }

// Load starts one installed plugin. Lua scripts initialize in their own
// goroutine; a broken script is reported through OnError and does not stop
// the session.
func (h *Host) Load(inst Installed) error {
	h.mu.Lock()
	if h.done {
		h.mu.Unlock()
		return fmt.Errorf("plugin host is closed")
	}
	h.mu.Unlock()
	switch inst.Manifest.Kind {
	case "lua":
		lp, err := newLuaPlugin(h.opts, inst)
		if err != nil {
			return err
		}
		h.mu.Lock()
		h.lua = append(h.lua, lp)
		h.mu.Unlock()
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			lp.serve()
		}()
		return nil
	case "process":
		pp, err := startProcess(h.opts, inst)
		if err != nil {
			return err
		}
		h.mu.Lock()
		h.procs = append(h.procs, pp)
		h.mu.Unlock()
		return nil
	default:
		return fmt.Errorf("unknown plugin kind %q", inst.Manifest.Kind)
	}
}

// LoadAll loads every discovered plugin and reports individual failures. It
// keeps going after a broken plugin so one bad install does not disable the
// others.
func (h *Host) LoadAll(instances []Installed) []error {
	var errs []error
	for _, inst := range instances {
		if err := h.Load(inst); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", inst.Manifest.Name, err))
		}
	}
	return errs
}

// WaitReady blocks until every Lua init script has finished (successfully or
// with an error reported through OnError). Commands are registered by then.
func (h *Host) WaitReady() {
	h.mu.Lock()
	list := append([]*luaPlugin(nil), h.lua...)
	h.mu.Unlock()
	for _, lp := range list {
		<-lp.ready
	}
}

// RunCommand invokes a command registered by a Lua plugin.
func (h *Host) RunCommand(plugin, command, arg string) error {
	h.mu.Lock()
	list := append([]*luaPlugin(nil), h.lua...)
	h.mu.Unlock()
	for _, lp := range list {
		if lp.name != plugin {
			continue
		}
		return lp.runCommand(command, arg)
	}
	return fmt.Errorf("plugin %q is not running", plugin)
}

// Event delivers a session event to Lua plugins that subscribed to it.
func (h *Host) Event(name string, data map[string]any) {
	h.mu.Lock()
	list := append([]*luaPlugin(nil), h.lua...)
	h.mu.Unlock()
	for _, lp := range list {
		lp.event(name, data)
	}
}

// Close stops every Lua state and process. It is safe to call twice.
func (h *Host) Close() {
	h.mu.Lock()
	if h.done {
		h.mu.Unlock()
		return
	}
	h.done = true
	lua := append([]*luaPlugin(nil), h.lua...)
	procs := append([]*processPlugin(nil), h.procs...)
	h.mu.Unlock()
	for _, lp := range lua {
		lp.close()
	}
	h.wg.Wait()
	for _, pp := range procs {
		pp.stop()
	}
}

func (h *Host) errorf(plugin string, err error) {
	if err == nil || h.opts.OnError == nil {
		return
	}
	h.opts.OnError(plugin, err)
}

func (h *Host) logf(format string, args ...any) {
	if h.opts.Log == nil {
		return
	}
	fmt.Fprintf(h.opts.Log, format+"\n", args...)
}

// SetLog redirects host and Lua print output. Call it before Load.
func (h *Host) SetLog(w io.Writer) {
	h.opts.Log = w
}

func pluginLogPath(p config.Paths, name string) string {
	return filepath.Join(p.State, "plugins", name+".log")
}

// OpenLog opens the per-plugin log under state/plugins, creating the folder.
func OpenLog(p config.Paths, name string) (*os.File, error) {
	dir := filepath.Join(p.State, "plugins")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(filepath.Join(dir, name+".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}
