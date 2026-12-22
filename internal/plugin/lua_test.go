package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeAPI struct {
	mu         sync.Mutex
	notes      []string
	cmds       map[string]bool
	keys       []string
	presets    map[string][2][]string
	presetOpts map[string]PresetOptions
	text       string
	ver        uint64
	events     []string
}

func newFakeAPI() *fakeAPI {
	return &fakeAPI{
		cmds:       make(map[string]bool),
		presets:    make(map[string][2][]string),
		presetOpts: make(map[string]PresetOptions),
		text:       "hello",
		ver:        7,
	}
}

func (f *fakeAPI) Buffer(path string) (Buffer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return Buffer{Path: path, Name: "main.go", Text: f.text, Version: f.ver}, nil
}

func (f *fakeAPI) Buffers() ([]Buffer, error) { return []Buffer{{Path: "a", Version: 1}}, nil }

func (f *fakeAPI) Edit(path string, version uint64, start, end int, text string) (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if version != f.ver {
		return f.ver, errors.New("stale version")
	}
	f.text = f.text[:start] + text + f.text[end:]
	f.ver++
	return f.ver, nil
}

func (f *fakeAPI) Save(path string) error                  { return nil }
func (f *fakeAPI) Open(path string) error                  { return nil }
func (f *fakeAPI) Reveal(path string, line, col int) error { return nil }
func (f *fakeAPI) Panel(title, text string) error          { return nil }

func (f *fakeAPI) Notify(text string) error {
	f.mu.Lock()
	f.notes = append(f.notes, text)
	f.mu.Unlock()
	return nil
}

func (f *fakeAPI) Task(name string) (string, error) { return "run-1", nil }

func (f *fakeAPI) RegisterCommand(plugin, name, detail string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := plugin + ":" + name
	if f.cmds[key] {
		return fmt.Errorf("duplicate %s", key)
	}
	f.cmds[key] = true
	return nil
}

func (f *fakeAPI) RegisterKey(plugin, mode, key, command string) error {
	f.mu.Lock()
	f.keys = append(f.keys, mode+":"+key+"="+command)
	f.mu.Unlock()
	return nil
}

func (f *fakeAPI) RegisterPreset(plugin, name string, command, acp []string, opts PresetOptions) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.presets[name]; exists {
		return fmt.Errorf("duplicate preset %s", name)
	}
	f.presets[name] = [2][]string{append([]string(nil), command...), append([]string(nil), acp...)}
	f.presetOpts[name] = opts
	return nil
}

func (f *fakeAPI) UnregisterPlugin(plugin string) error {
	f.mu.Lock()
	for key := range f.cmds {
		if strings.HasPrefix(key, plugin+":") {
			delete(f.cmds, key)
		}
	}
	f.mu.Unlock()
	return nil
}

func (f *fakeAPI) notifications() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.notes...)
}

func waitFor(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !fn() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func loadLua(t *testing.T, m Manifest, body string, api API) (*Host, chan error) {
	t.Helper()
	p := testPaths(t)
	dir := filepath.Join(p.Plugins, m.Name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writePlugin(t, dir, m, body)
	errs := make(chan error, 8)
	host := NewHost(HostOptions{
		Paths: p, Session: "test", ProjectDir: t.TempDir(), API: api,
		OnError: func(name string, err error) {
			select {
			case errs <- err:
			default:
			}
		},
	})
	if err := host.Load(Installed{Manifest: m, Dir: dir}); err != nil {
		t.Fatal(err)
	}
	host.WaitReady()
	return host, errs
}

func TestLuaCommandsEventsAndData(t *testing.T) {
	m := Manifest{
		Name: "hello", Version: "1", API: "1", Kind: "lua", Entry: "init.lua",
		Capabilities: []string{"command", "ui.notify", "buffer.read", "buffer.edit", "data", "events"},
	}
	body := `
ezh.command("say", function(arg) ezh.notify("say:" .. arg) end)
ezh.command("replace", function()
  local v = ezh.buffer().version
  ezh.edit(v, 0, 5, "world")
  ezh.notify("edited")
end)
ezh.command("data", function()
  ezh.write_data("sub/a.txt", "stored")
  ezh.notify(ezh.read_data("sub/a.txt"))
end)
ezh.on("buffer.saved", function(ev) ezh.notify("saved:" .. ev.path) end)
`
	api := newFakeAPI()
	host, errs := loadLua(t, m, body, api)
	defer host.Close()
	select {
	case err := <-errs:
		t.Fatalf("init error: %v", err)
	default:
	}
	api.mu.Lock()
	registered := api.cmds["hello:say"] && api.cmds["hello:replace"] && api.cmds["hello:data"]
	api.mu.Unlock()
	if !registered {
		t.Fatalf("commands not registered: %+v", api.cmds)
	}
	if err := host.RunCommand("hello", "say", "there"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "say notification", func() bool {
		for _, n := range api.notifications() {
			if n == "say:there" {
				return true
			}
		}
		return false
	})
	if err := host.RunCommand("hello", "replace", ""); err != nil {
		t.Fatal(err)
	}
	api.mu.Lock()
	text, ver := api.text, api.ver
	api.mu.Unlock()
	if text != "world" || ver != 8 {
		t.Fatalf("edit result %q version %d", text, ver)
	}
	if err := host.RunCommand("hello", "data", ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "data notification", func() bool {
		for _, n := range api.notifications() {
			if n == "stored" {
				return true
			}
		}
		return false
	})
	data, err := os.ReadFile(filepath.Join(host.opts.Paths.PluginData("hello"), "sub", "a.txt"))
	if err != nil || string(data) != "stored" {
		t.Fatalf("data file: %q %v", data, err)
	}
	host.Event("buffer.saved", map[string]any{"path": "/tmp/x", "version": 2})
	waitFor(t, "saved event", func() bool {
		for _, n := range api.notifications() {
			if n == "saved:/tmp/x" {
				return true
			}
		}
		return false
	})
}

func TestLuaCapabilityDenied(t *testing.T) {
	m := Manifest{Name: "denied", API: "1", Kind: "lua", Entry: "init.lua", Capabilities: []string{"command"}}
	api := newFakeAPI()
	host, errs := loadLua(t, m, `ezh.command("partial", function() end)
ezh.notify('nope')
`, api)
	defer host.Close()
	select {
	case err := <-errs:
		if !strings.Contains(err.Error(), "ui.notify") {
			t.Fatalf("error does not mention the capability: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("denied capability produced no error")
	}
	api.mu.Lock()
	left := len(api.cmds)
	api.mu.Unlock()
	if left != 0 {
		t.Fatalf("commands from a failed init were left registered: %v", api.cmds)
	}
}

func TestLuaCallbackErrorDoesNotStopPlugin(t *testing.T) {
	m := Manifest{Name: "boom", API: "1", Kind: "lua", Entry: "init.lua", Capabilities: []string{"command", "ui.notify"}}
	body := `
ezh.command("boom", function() error("broken") end)
ezh.command("ok", function() ezh.notify("still here") end)
`
	api := newFakeAPI()
	host, _ := loadLua(t, m, body, api)
	defer host.Close()
	if err := host.RunCommand("boom", "boom", ""); err == nil || !strings.Contains(err.Error(), "broken") {
		t.Fatalf("boom error: %v", err)
	}
	if err := host.RunCommand("boom", "ok", ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "notification after error", func() bool {
		for _, n := range api.notifications() {
			if n == "still here" {
				return true
			}
		}
		return false
	})
	if err := host.RunCommand("boom", "missing", ""); err == nil {
		t.Fatal("missing command accepted")
	}
}

func TestLuaDataStaysInsideFolder(t *testing.T) {
	m := Manifest{Name: "data", API: "1", Kind: "lua", Entry: "init.lua", Capabilities: []string{"command", "data"}}
	body := `ezh.command("bad", function() ezh.read_data("../outside") end)`
	api := newFakeAPI()
	host, _ := loadLua(t, m, body, api)
	defer host.Close()
	if err := host.RunCommand("data", "bad", ""); err == nil || !strings.Contains(err.Error(), "data folder") {
		t.Fatalf("path traversal: %v", err)
	}
}

func TestLuaMap(t *testing.T) {
	m := Manifest{Name: "mapper", API: "1", Kind: "lua", Entry: "init.lua", Capabilities: []string{"command", "keymap"}}
	body := `
ezh.command("go", function() end)
ezh.map("n", "<F2>", "go")
`
	api := newFakeAPI()
	host, errs := loadLua(t, m, body, api)
	defer host.Close()
	select {
	case err := <-errs:
		t.Fatal(err)
	default:
	}
	api.mu.Lock()
	keys := append([]string(nil), api.keys...)
	api.mu.Unlock()
	if len(keys) != 1 || keys[0] != "n:<F2>=go" {
		t.Fatalf("keys: %v", keys)
	}
}

func TestLuaPreset(t *testing.T) {
	m := Manifest{Name: "preset", API: "1", Kind: "lua", Entry: "init.lua", Capabilities: []string{"agent.preset"}}
	body := `ezh.preset("myagent", "myagent", "myagent acp")`
	api := newFakeAPI()
	host, errs := loadLua(t, m, body, api)
	defer host.Close()
	select {
	case err := <-errs:
		t.Fatal(err)
	default:
	}
	api.mu.Lock()
	got, ok := api.presets["myagent"]
	api.mu.Unlock()
	if !ok {
		t.Fatalf("preset not registered: %+v", api.presets)
	}
	if strings.Join(got[0], " ") != "myagent" || strings.Join(got[1], " ") != "myagent acp" {
		t.Fatalf("preset = %v / %v", got[0], got[1])
	}
}

func TestLuaPresetReplyNewlineOption(t *testing.T) {
	m := Manifest{Name: "preset", API: "1", Kind: "lua", Entry: "init.lua", Capabilities: []string{"agent.preset"}}
	body := `ezh.preset("corp", "corp", "corp acp", { reply_newline = true })`
	api := newFakeAPI()
	host, errs := loadLua(t, m, body, api)
	defer host.Close()
	select {
	case err := <-errs:
		t.Fatal(err)
	default:
	}
	api.mu.Lock()
	opts, ok := api.presetOpts["corp"]
	api.mu.Unlock()
	if !ok {
		t.Fatalf("preset not registered: %+v", api.presets)
	}
	if !opts.ReplyNewline {
		t.Fatalf("expected ReplyNewline=true, got %+v", opts)
	}
}

func TestLuaPresetCapabilityDenied(t *testing.T) {
	m := Manifest{Name: "preset", API: "1", Kind: "lua", Entry: "init.lua", Capabilities: []string{"command"}}
	api := newFakeAPI()
	host, errs := loadLua(t, m, `ezh.preset("myagent", "myagent", "myagent acp")`, api)
	defer host.Close()
	select {
	case err := <-errs:
		if !strings.Contains(err.Error(), "agent.preset") {
			t.Fatalf("error does not mention the capability: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("denied capability produced no error")
	}
}
