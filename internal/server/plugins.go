package server

import (
	"errors"

	"github.com/DmitriiTrifonov/ezh/internal/agent"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/plugin"
)

// pluginAPI is the bridge from a Lua plugin to the editor. Every method runs
// on the core goroutine through s.run/s.call; callbacks themselves always run
// on the plugin's own goroutine.
type pluginAPI struct{ s *Session }

var errSessionStopping = errors.New("session is stopping")

func (a pluginAPI) Buffer(path string) (plugin.Buffer, error) {
	var out plugin.Buffer
	var err error
	if !a.s.run(func(c *core.Core) {
		info, text, e := c.BufferTextPath(path)
		if e != nil {
			err = e
			return
		}
		out = plugin.Buffer{Path: info.Path, Name: info.Name, Text: text, Dirty: info.Dirty, Version: info.Version}
	}) {
		return out, errSessionStopping
	}
	return out, err
}

func (a pluginAPI) Buffers() ([]plugin.Buffer, error) {
	var out []plugin.Buffer
	if !a.s.run(func(c *core.Core) {
		buffers := c.Buffers()
		texts := c.BufferTexts()
		out = make([]plugin.Buffer, len(buffers))
		for i, b := range buffers {
			text := ""
			if i < len(texts) {
				text = texts[i]
			}
			out[i] = plugin.Buffer{Path: b.Path, Name: b.Name, Text: text, Dirty: b.Dirty, Version: b.Version}
		}
	}) {
		return nil, errSessionStopping
	}
	return out, nil
}

func (a pluginAPI) Edit(path string, version uint64, start, end int, text string) (uint64, error) {
	var (
		next uint64
		err  error
	)
	if !a.s.run(func(c *core.Core) {
		info, e := c.EditAtPath(path, version, start, end, text, core.AuthorPlugin)
		next, err = info.Version, e
	}) {
		return 0, errSessionStopping
	}
	return next, err
}

func (a pluginAPI) Save(path string) error {
	var err error
	if !a.s.run(func(c *core.Core) {
		_, _, err = c.SaveBufferPath(path)
	}) {
		return errSessionStopping
	}
	return err
}

func (a pluginAPI) Open(path string) error {
	var err error
	if !a.s.run(func(c *core.Core) { err = c.Open(path) }) {
		return errSessionStopping
	}
	return err
}

func (a pluginAPI) Reveal(path string, line, col int) error {
	var err error
	if !a.s.run(func(c *core.Core) { err = c.RevealPath(path, line, col) }) {
		return errSessionStopping
	}
	return err
}

func (a pluginAPI) Panel(title, text string) error {
	if !a.s.run(func(c *core.Core) { c.ShowScratch(title, text) }) {
		return errSessionStopping
	}
	return nil
}

func (a pluginAPI) Notify(text string) error {
	if !a.s.run(func(c *core.Core) { c.Info(text) }) {
		return errSessionStopping
	}
	return nil
}

func (a pluginAPI) Task(name string) (string, error) {
	run, err := a.s.tasks.StartName(name)
	if err != nil {
		return "", err
	}
	return run.ID, nil
}

func (a pluginAPI) RegisterCommand(pluginName, command, detail string) error {
	var err error
	if !a.s.run(func(c *core.Core) { err = c.RegisterPluginCommand(pluginName, command, detail) }) {
		return errSessionStopping
	}
	return err
}

func (a pluginAPI) RegisterKey(pluginName, mode, key, command string) error {
	var err error
	if !a.s.run(func(c *core.Core) { err = c.RegisterPluginKey(pluginName, mode, key, command) }) {
		return errSessionStopping
	}
	return err
}

// RegisterPreset adds an agent preset claimed by a plugin. It touches only the
// agent package's own registry (which is mutex-guarded), so it does not need
// the core goroutine.
func (a pluginAPI) RegisterPreset(pluginName, name string, command, acp []string, opts plugin.PresetOptions) error {
	return agent.RegisterWithOptions(pluginName, name, command, acp, agent.PresetOptions{
		ReplyNewline: opts.ReplyNewline,
	})
}

func (a pluginAPI) UnregisterPlugin(pluginName string) error {
	agent.Unregister(pluginName)
	if !a.s.run(func(c *core.Core) { c.UnregisterPlugin(pluginName) }) {
		return errSessionStopping
	}
	return nil
}

// servePlugins discovers, starts and then supervises installed plugins. It
// runs off the core goroutine; every call into the editor goes through s.run.
func (s *Session) servePlugins() {
	instances, errs := plugin.Discover(s.opts.Paths)
	for _, err := range errs {
		s.pluginError("", err)
	}
	if log, err := plugin.OpenLog(s.opts.Paths, "host"); err == nil {
		s.plugins.SetLog(log)
		defer log.Close()
	}
	for _, err := range s.plugins.LoadAll(instances) {
		s.pluginError("", err)
	}
	s.plugins.WaitReady()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.quit:
			return
		case req := <-s.pluginReqs:
			if err := s.plugins.RunCommand(req.Plugin, req.Command, req.Arg); err != nil {
				s.pluginError(req.Plugin, err)
			}
		}
	}
}

func (s *Session) pluginError(name string, err error) {
	if err == nil {
		return
	}
	msg := "plugin: " + err.Error()
	if name != "" {
		msg = "plugin " + name + ": " + err.Error()
	}
	s.run(func(c *core.Core) { c.Warn(msg) })
}

// collectPluginRequest hands a pending :plugin command to the plugin worker.
func (s *Session) collectPluginRequest(c *core.Core) {
	req, ok := c.TakePluginRequest()
	if !ok {
		return
	}
	select {
	case s.pluginReqs <- req:
	default:
		c.Warn("too many plugin commands; try again")
	}
}

// pluginEvent notifies Lua plugins; it must not block the core loop.
func (s *Session) pluginEvent(name string, data map[string]any) {
	if s.plugins != nil {
		s.plugins.Event(name, data)
	}
}

func (s *Session) pluginChanged(path string, version uint64) {
	s.pluginEvent("buffer.changed", map[string]any{"path": path, "version": version})
}

func (s *Session) pluginSaved(path string, version uint64) {
	s.pluginEvent("buffer.saved", map[string]any{"path": path, "version": version})
}
