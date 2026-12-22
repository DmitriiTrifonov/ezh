package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	lua "github.com/yuin/gopher-lua"
)

// luaPlugin owns one Lua state. The state is only touched by the goroutine
// running serve: commands, events and init all run there, so Lua never sees
// concurrent calls.
type luaPlugin struct {
	name     string
	dir      string
	manifest Manifest
	opts     HostOptions
	L        *lua.LState

	commands map[string]*lua.LFunction
	events   map[string][]*lua.LFunction

	jobs   chan func()
	done   chan struct{}
	ready  chan struct{}
	mu     sync.Mutex
	closed bool
}

func newLuaPlugin(opts HostOptions, inst Installed) (*luaPlugin, error) {
	if _, err := inst.Manifest.EntryPath(inst.Dir); err != nil {
		return nil, err
	}
	return &luaPlugin{
		name:     inst.Manifest.Name,
		dir:      inst.Dir,
		manifest: inst.Manifest,
		opts:     opts,
		commands: make(map[string]*lua.LFunction),
		events:   make(map[string][]*lua.LFunction),
		jobs:     make(chan func(), 64),
		done:     make(chan struct{}),
		ready:    make(chan struct{}),
	}, nil
}

func (p *luaPlugin) serve() {
	defer close(p.done)
	L := lua.NewState(lua.Options{SkipOpenLibs: true})
	p.L = L
	defer L.Close()
	if err := p.init(); err != nil {
		close(p.ready)
		_ = p.opts.API.UnregisterPlugin(p.name)
		p.report(err)
		return
	}
	close(p.ready)
	for job := range p.jobs {
		job()
	}
}

func (p *luaPlugin) init() error {
	L := p.L
	for _, lib := range []struct {
		name string
		fn   lua.LGFunction
	}{
		{lua.BaseLibName, lua.OpenBase},
		{lua.TabLibName, lua.OpenTable},
		{lua.StringLibName, lua.OpenString},
		{lua.MathLibName, lua.OpenMath},
	} {
		L.Push(L.NewFunction(lib.fn))
		L.Push(lua.LString(lib.name))
		if err := L.PCall(1, 0, nil); err != nil {
			return err
		}
	}
	// Plugins read their own files through the host and their data folder
	// through ezh.*; the raw loaders would reach the whole disk.
	for _, name := range []string{"dofile", "loadfile", "load", "loadstring", "require", "module"} {
		L.SetGlobal(name, lua.LNil)
	}
	L.SetGlobal("print", L.NewFunction(func(L *lua.LState) int {
		var parts []string
		for i := 1; i <= L.GetTop(); i++ {
			parts = append(parts, lua.LVAsString(L.Get(i)))
		}
		p.logf("%s", strings.Join(parts, " "))
		return 0
	}))
	L.SetGlobal("ezh", p.apiTable())
	entry, err := p.manifest.EntryPath(p.dir)
	if err != nil {
		return err
	}
	return L.DoFile(entry)
}

func (p *luaPlugin) apiTable() *lua.LTable {
	L := p.L
	t := L.NewTable()
	L.SetField(t, "name", lua.LString(p.manifest.Name))
	L.SetField(t, "version", lua.LString(p.manifest.Version))
	L.SetField(t, "api", lua.LString(p.manifest.API))
	caps := L.NewTable()
	for _, c := range p.manifest.Capabilities {
		caps.Append(lua.LString(c))
	}
	L.SetField(t, "capabilities", caps)

	set := func(name string, fn lua.LGFunction) { L.SetField(t, name, L.NewFunction(fn)) }
	set("command", p.command)
	set("map", p.mapKey)
	set("on", p.on)
	set("buffer", p.buffer)
	set("buffers", p.buffers)
	set("edit", p.edit)
	set("save", p.save)
	set("open", p.open)
	set("reveal", p.reveal)
	set("panel", p.panel)
	set("notify", p.notify)
	set("task", p.task)
	set("preset", p.preset)
	set("data_path", p.dataPath)
	set("read_data", p.readData)
	set("write_data", p.writeData)
	set("log", p.logFn)
	return t
}

func (p *luaPlugin) require(cap string) {
	if !p.manifest.HasCapability(cap) {
		p.L.RaiseError("ezh: capability %q is not granted to plugin %q", cap, p.name)
	}
}

func (p *luaPlugin) command(L *lua.LState) int {
	p.require("command")
	name := L.CheckString(1)
	var detail string
	var fn *lua.LFunction
	if L.GetTop() >= 3 {
		detail = L.CheckString(2)
		fn = L.CheckFunction(3)
	} else {
		fn = L.CheckFunction(2)
		detail = "plugin " + p.name
	}
	if detail == "" {
		detail = "plugin " + p.name
	}
	if _, exists := p.commands[name]; exists {
		L.RaiseError("ezh: command %q is already registered", name)
	}
	if err := p.opts.API.RegisterCommand(p.name, name, detail); err != nil {
		L.RaiseError("ezh: register command %q: %s", name, err)
	}
	p.mu.Lock()
	p.commands[name] = fn
	p.mu.Unlock()
	return 0
}

func (p *luaPlugin) mapKey(L *lua.LState) int {
	p.require("keymap")
	mode := L.CheckString(1)
	key := L.CheckString(2)
	command := L.CheckString(3)
	if err := p.opts.API.RegisterKey(p.name, mode, key, command); err != nil {
		L.RaiseError("ezh: map %s: %s", key, err)
	}
	return 0
}

func (p *luaPlugin) on(L *lua.LState) int {
	p.require("events")
	name := L.CheckString(1)
	fn := L.CheckFunction(2)
	p.mu.Lock()
	p.events[name] = append(p.events[name], fn)
	p.mu.Unlock()
	return 0
}

func (p *luaPlugin) buffer(L *lua.LState) int {
	p.require("buffer.read")
	path := L.OptString(1, "")
	b, err := p.opts.API.Buffer(path)
	if err != nil {
		L.RaiseError("ezh: buffer: %s", err)
	}
	L.Push(bufferTable(L, b))
	return 1
}

func (p *luaPlugin) buffers(L *lua.LState) int {
	p.require("buffer.read")
	buffers, err := p.opts.API.Buffers()
	if err != nil {
		L.RaiseError("ezh: buffers: %s", err)
	}
	out := L.NewTable()
	for _, b := range buffers {
		out.Append(bufferTable(L, b))
	}
	L.Push(out)
	return 1
}

func (p *luaPlugin) edit(L *lua.LState) int {
	p.require("buffer.edit")
	version := uint64(L.CheckInt64(1))
	start := L.CheckInt(2)
	end := L.CheckInt(3)
	text := L.CheckString(4)
	path := L.OptString(5, "")
	next, err := p.opts.API.Edit(path, version, start, end, text)
	if err != nil {
		L.RaiseError("ezh: edit: %s", err)
	}
	L.Push(lua.LNumber(next))
	return 1
}

func (p *luaPlugin) save(L *lua.LState) int {
	p.require("buffer.save")
	path := L.OptString(1, "")
	if err := p.opts.API.Save(path); err != nil {
		L.RaiseError("ezh: save: %s", err)
	}
	return 0
}

func (p *luaPlugin) open(L *lua.LState) int {
	p.require("buffer.read")
	if err := p.opts.API.Open(L.CheckString(1)); err != nil {
		L.RaiseError("ezh: open: %s", err)
	}
	return 0
}

func (p *luaPlugin) reveal(L *lua.LState) int {
	p.require("buffer.read")
	path := L.CheckString(1)
	line := L.CheckInt(2)
	col := L.CheckInt(3)
	if err := p.opts.API.Reveal(path, line, col); err != nil {
		L.RaiseError("ezh: reveal: %s", err)
	}
	return 0
}

func (p *luaPlugin) panel(L *lua.LState) int {
	p.require("ui.panel")
	if err := p.opts.API.Panel(L.CheckString(1), L.CheckString(2)); err != nil {
		L.RaiseError("ezh: panel: %s", err)
	}
	return 0
}

func (p *luaPlugin) notify(L *lua.LState) int {
	p.require("ui.notify")
	if err := p.opts.API.Notify(L.CheckString(1)); err != nil {
		L.RaiseError("ezh: notify: %s", err)
	}
	return 0
}

func (p *luaPlugin) task(L *lua.LState) int {
	p.require("task")
	id, err := p.opts.API.Task(L.CheckString(1))
	if err != nil {
		L.RaiseError("ezh: task: %s", err)
	}
	L.Push(lua.LString(id))
	return 1
}

func (p *luaPlugin) preset(L *lua.LState) int {
	p.require("agent.preset")
	name := L.CheckString(1)
	command := strings.Fields(L.CheckString(2))
	acp := strings.Fields(L.CheckString(3))
	var opts PresetOptions
	if L.GetTop() >= 4 && L.Get(4) != lua.LNil {
		tbl := L.CheckTable(4)
		if v := tbl.RawGetString("reply_newline"); v != lua.LNil {
			opts.ReplyNewline = lua.LVAsBool(v)
		}
	}
	if err := p.opts.API.RegisterPreset(p.name, name, command, acp, opts); err != nil {
		L.RaiseError("ezh: preset %q: %s", name, err)
	}
	return 0
}

func (p *luaPlugin) dataPath(L *lua.LState) int {
	p.require("data")
	dir := p.opts.Paths.PluginData(p.name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		L.RaiseError("ezh: data path: %s", err)
	}
	L.Push(lua.LString(dir))
	return 1
}

func (p *luaPlugin) readData(L *lua.LState) int {
	p.require("data")
	path, err := p.dataFile(L.CheckString(1))
	if err != nil {
		L.RaiseError("ezh: read_data: %s", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		L.RaiseError("ezh: read_data: %s", err)
	}
	L.Push(lua.LString(string(data)))
	return 1
}

func (p *luaPlugin) writeData(L *lua.LState) int {
	p.require("data")
	path, err := p.dataFile(L.CheckString(1))
	if err != nil {
		L.RaiseError("ezh: write_data: %s", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		L.RaiseError("ezh: write_data: %s", err)
	}
	if err := os.WriteFile(path, []byte(L.CheckString(2)), 0o600); err != nil {
		L.RaiseError("ezh: write_data: %s", err)
	}
	return 0
}

func (p *luaPlugin) logFn(L *lua.LState) int {
	var parts []string
	for i := 1; i <= L.GetTop(); i++ {
		parts = append(parts, lua.LVAsString(L.Get(i)))
	}
	p.logf("%s", strings.Join(parts, " "))
	return 0
}

func (p *luaPlugin) dataFile(name string) (string, error) {
	if name == "" {
		return "", errors.New("empty file name")
	}
	clean := filepath.Clean(name)
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%q must stay inside the plugin data folder", name)
	}
	return filepath.Join(p.opts.Paths.PluginData(p.name), clean), nil
}

func bufferTable(L *lua.LState, b Buffer) *lua.LTable {
	t := L.NewTable()
	L.SetField(t, "path", lua.LString(b.Path))
	L.SetField(t, "name", lua.LString(b.Name))
	L.SetField(t, "text", lua.LString(b.Text))
	L.SetField(t, "dirty", lua.LBool(b.Dirty))
	L.SetField(t, "version", lua.LNumber(b.Version))
	return t
}

func (p *luaPlugin) runCommand(name, arg string) error {
	p.mu.Lock()
	fn := p.commands[name]
	p.mu.Unlock()
	if fn == nil {
		return fmt.Errorf("plugin %q has no command %q", p.name, name)
	}
	result := make(chan error, 1)
	if !p.enqueue(func() {
		result <- p.call(fn, lua.LString(arg))
	}) {
		return fmt.Errorf("plugin %q is not accepting commands", p.name)
	}
	select {
	case err := <-result:
		return err
	case <-p.done:
		return fmt.Errorf("plugin %q stopped", p.name)
	}
}

func (p *luaPlugin) event(name string, data map[string]any) {
	p.mu.Lock()
	list := append([]*lua.LFunction(nil), p.events[name]...)
	p.mu.Unlock()
	if len(list) == 0 {
		return
	}
	p.enqueue(func() {
		table, err := luaValue(p.L, data)
		if err != nil {
			p.report(err)
			return
		}
		for _, fn := range list {
			if err := p.call(fn, table); err != nil {
				p.report(err)
			}
		}
	})
}

func (p *luaPlugin) call(fn *lua.LFunction, args ...lua.LValue) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("lua: %v", r)
		}
	}()
	return p.L.CallByParam(lua.P{Fn: fn, NRet: 0, Protect: true}, args...)
}

func (p *luaPlugin) enqueue(job func()) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	select {
	case p.jobs <- job:
		return true
	default:
		return false
	}
}

func (p *luaPlugin) close() {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.jobs)
	}
	p.mu.Unlock()
}

func (p *luaPlugin) report(err error) {
	if err == nil || p.opts.OnError == nil {
		return
	}
	p.opts.OnError(p.name, err)
}

func (p *luaPlugin) logf(format string, args ...any) {
	if p.opts.Log == nil {
		return
	}
	fmt.Fprintf(p.opts.Log, "%s: "+format+"\n", append([]any{p.name}, args...)...)
}

// luaValue converts event data (maps, slices, strings, numbers, bools) into
// Lua values.
func luaValue(L *lua.LState, v any) (lua.LValue, error) {
	switch x := v.(type) {
	case nil:
		return lua.LNil, nil
	case string:
		return lua.LString(x), nil
	case bool:
		return lua.LBool(x), nil
	case int:
		return lua.LNumber(x), nil
	case int64:
		return lua.LNumber(x), nil
	case uint64:
		return lua.LNumber(x), nil
	case float64:
		return lua.LNumber(x), nil
	case []string:
		t := L.NewTable()
		for _, item := range x {
			t.Append(lua.LString(item))
		}
		return t, nil
	case map[string]any:
		t := L.NewTable()
		for key, item := range x {
			lv, err := luaValue(L, item)
			if err != nil {
				return lua.LNil, err
			}
			L.SetField(t, key, lv)
		}
		return t, nil
	default:
		return lua.LNil, fmt.Errorf("cannot pass %T to Lua", v)
	}
}
