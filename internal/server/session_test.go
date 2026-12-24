package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
)

func newTestSession(t *testing.T, content string) (Options, *Session, <-chan struct{}, func()) {
	t.Helper()
	return newTestSessionWith(t, content, nil)
}

// newTestSessionWith lets a test change the options, such as agents.default,
// before the session starts.
func newTestSessionWith(t *testing.T, content string, mutate func(*Options)) (Options, *Session, <-chan struct{}, func()) {
	t.Helper()
	t.Setenv(config.EnvHome, t.TempDir())
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "main.go")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	opt := Options{Paths: paths, Name: "test", Path: path, Editor: config.Default().Editor,
		Languages: map[string]config.Language{"go": {Extensions: []string{".go"}}}}
	if mutate != nil {
		mutate(&opt)
	}
	s, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = s.Serve(context.Background()); close(done) }()
	cleanup := func() {
		s.Stop()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("session did not stop")
		}
	}
	return opt, s, done, cleanup
}

func dialSession(t *testing.T, p config.Paths, name string) *rpc.Client {
	t.Helper()
	nc, err := WaitDial(p, name, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return rpc.NewClient(nc)
}

func initialize(t *testing.T, cli *rpc.Client) proto.InitializeResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var init proto.InitializeResult
	if err := cli.Call(ctx, proto.MethodInitialize, proto.InitializeParams{Protocol: proto.Version, Client: "test"}, &init); err != nil {
		t.Fatal(err)
	}
	if init.Protocol != proto.Version || init.Session.Name != "test" {
		t.Fatalf("initialize: %+v", init)
	}
	return init
}

func callT[T any](t *testing.T, cli *rpc.Client, method string, params any) T {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var out T
	if err := cli.Call(ctx, method, params, &out); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return out
}

func notify(t *testing.T, cli *rpc.Client, method string, params any) {
	t.Helper()
	if err := cli.Notify(method, params); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
}

func TestSessionDetachAndReattach(t *testing.T) {
	opt, _, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()

	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	frames := make(chan proto.Frame, 8)
	cli.Handle(proto.MethodUIFrame, func(p json.RawMessage) {
		var f proto.Frame
		if err := json.Unmarshal(p, &f); err == nil {
			select {
			case frames <- f:
			default:
			}
		}
	})
	detached := make(chan struct{}, 1)
	cli.Handle(proto.MethodSessionDetach, func(json.RawMessage) {
		select {
		case detached <- struct{}{}:
		default:
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := cli.Call(ctx, proto.MethodUIAttach, proto.AttachParams{Width: 40, Height: 10}, nil); err != nil {
		t.Fatal(err)
	}
	var first proto.Frame
	select {
	case first = <-frames:
	case <-time.After(3 * time.Second):
		t.Fatal("no frame after attach")
	}
	if !first.Full || first.Width != 40 || first.Height != 10 {
		t.Fatalf("first frame: %+v", first)
	}
	if !frameContains(first, "package main") {
		t.Fatalf("frame does not show the file: %+v", frameText(first))
	}

	for _, k := range []string{"A", "!", "<Esc>"} {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: k})
	}
	read := callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
	if !strings.Contains(read.Text, "package main!") {
		t.Fatalf("text after keys: %q", read.Text)
	}
	saved := callT[proto.BufferSaveResult](t, cli, proto.MethodBufferSave, proto.BufferSaveParams{})
	if saved.Bytes == 0 {
		t.Fatal("nothing written")
	}
	if b, _ := os.ReadFile(opt.Path); !strings.Contains(string(b), "package main!") {
		t.Fatalf("file %q", b)
	}

	for _, k := range []string{":", "d", "e", "t", "a", "c", "h", "<CR>"} {
		_ = cli.Notify(proto.MethodInputKey, proto.InputKey{Key: k})
	}
	select {
	case <-detached:
	case <-time.After(3 * time.Second):
		t.Fatal("session did not detach the client")
	}
	cli.Close()

	// The session keeps running and still has the edit.
	cli2 := dialSession(t, opt.Paths, opt.Name)
	defer cli2.Close()
	initialize(t, cli2)
	read = callT[proto.BufferReadResult](t, cli2, proto.MethodBufferRead, proto.BufferReadParams{})
	if !strings.Contains(read.Text, "package main!") {
		t.Fatalf("text after reattach: %q", read.Text)
	}
}

func TestBufferEditVersioned(t *testing.T) {
	opt, _, _, cleanup := newTestSession(t, "abc\n")
	defer cleanup()

	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	read := callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
	if read.Text != "abc\n" || read.Buffer.Version != 0 {
		t.Fatalf("read: %+v", read)
	}
	edit := callT[proto.BufferEditResult](t, cli, proto.MethodBufferEdit, proto.BufferEditParams{
		Version: read.Buffer.Version, Start: 1, End: 2, Text: "X", Author: "agent:test",
	})
	if edit.Version != read.Buffer.Version+1 {
		t.Fatalf("version %d", edit.Version)
	}
	read = callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
	if read.Text != "aXc\n" {
		t.Fatalf("text %q", read.Text)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := cli.Call(ctx, proto.MethodBufferEdit, proto.BufferEditParams{
		Version: 0, Start: 0, End: 0, Text: "stale",
	}, nil)
	var rerr *rpc.Error
	if !errors.As(err, &rerr) || rerr.Code != proto.CodeStale {
		t.Fatalf("stale edit: %v", err)
	}
	data, ok := rerr.Data.(map[string]any)
	if !ok || data["text"] != "aXc\n" {
		t.Fatalf("stale data: %#v", rerr.Data)
	}

	callT[proto.BufferSaveResult](t, cli, proto.MethodBufferSave, proto.BufferSaveParams{})
	if b, _ := os.ReadFile(opt.Path); string(b) != "aXc\n" {
		t.Fatalf("file %q", b)
	}
}

func TestListAndKill(t *testing.T) {
	opt, s, done, cleanup := newTestSession(t, "x\n")
	defer cleanup()

	list, err := List(opt.Paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "test" || list[0].Stale {
		t.Fatalf("list: %+v", list)
	}
	if list[0].Info.PID != os.Getpid() {
		t.Fatalf("pid %d", list[0].Info.PID)
	}
	if err := Kill(opt.Paths, opt.Name); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("session did not stop after kill")
	}
	_ = s
	list, err = List(opt.Paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("stale session files left: %+v", list)
	}
}

func TestQuitStopsSession(t *testing.T) {
	opt, _, done, cleanup := newTestSession(t, "a\n")
	defer cleanup()

	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	for _, k := range []string{":", "q", "<CR>"} {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: k})
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal(":q did not stop the session")
	}
}

func TestTwoClientsShareState(t *testing.T) {
	opt, _, _, cleanup := newTestSession(t, "abc\n")
	defer cleanup()

	a := dialSession(t, opt.Paths, opt.Name)
	defer a.Close()
	initialize(t, a)
	b := dialSession(t, opt.Paths, opt.Name)
	defer b.Close()
	initialize(t, b)

	for _, cli := range []*rpc.Client{a, b} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if err := cli.Call(ctx, proto.MethodUIAttach, proto.AttachParams{Width: 30, Height: 8}, nil); err != nil {
			t.Fatal(err)
		}
		cancel()
	}
	notify(t, a, proto.MethodInputKey, proto.InputKey{Key: "A"})
	notify(t, a, proto.MethodInputKey, proto.InputKey{Key: "!"})
	notify(t, a, proto.MethodInputKey, proto.InputKey{Key: "<Esc>"})
	// A request on the same connection is ordered after its notifications.
	callT[proto.BufferReadResult](t, a, proto.MethodBufferRead, proto.BufferReadParams{})
	read := callT[proto.BufferReadResult](t, b, proto.MethodBufferRead, proto.BufferReadParams{})
	if read.Text != "abc!\n" {
		t.Fatalf("client B sees %q", read.Text)
	}
}

func TestEventsSubscribe(t *testing.T) {
	opt, _, _, cleanup := newTestSession(t, "a\n")
	defer cleanup()

	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	changed := make(chan proto.BufferChanged, 1)
	cli.Handle(proto.MethodBufferChanged, func(p json.RawMessage) {
		var ev proto.BufferChanged
		if err := json.Unmarshal(p, &ev); err == nil {
			select {
			case changed <- ev:
			default:
			}
		}
	})
	callT[bool](t, cli, proto.MethodEventsSubscribe, proto.SubscribeParams{Events: []string{proto.MethodBufferChanged}})
	callT[proto.BufferEditResult](t, cli, proto.MethodBufferEdit, proto.BufferEditParams{
		Version: 0, Start: 0, End: 0, Text: "x", Author: "agent:test",
	})
	select {
	case ev := <-changed:
		if ev.Author != "agent:test" || ev.Buffer.Version == 0 {
			t.Fatalf("event %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("buffer.changed not delivered")
	}
}

func TestAgentSurvivesDetach(t *testing.T) {
	opt, _, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	frames := make(chan proto.Frame, 32)
	cli.Handle(proto.MethodUIFrame, func(p json.RawMessage) {
		var f proto.Frame
		if json.Unmarshal(p, &f) == nil {
			select {
			case frames <- f:
			default:
			}
		}
	})
	detached := make(chan struct{}, 1)
	cli.Handle(proto.MethodSessionDetach, func(json.RawMessage) {
		select {
		case detached <- struct{}{}:
		default:
		}
	})
	callT[bool](t, cli, proto.MethodUIAttach, proto.AttachParams{Width: 60, Height: 12})
	started := callT[proto.AgentRunResult](t, cli, proto.MethodAgentRun, proto.AgentRunParams{Command: []string{
		"/bin/sh", "-c", `printf 'agent-ready\n'; while IFS= read -r line; do printf 'input:%s\n' "$line"; done`,
	}})
	id := started.Agent.ID
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = cli.Call(ctx, proto.MethodAgentClose, proto.AgentParams{ID: id}, nil)
	}()
	waitForFrame(t, frames, "agent-ready")

	for _, key := range []string{"h", "i", "<CR>"} {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: key})
	}
	waitForFrame(t, frames, "input:hi")

	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<C-q>"})
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "d"})
	select {
	case <-detached:
	case <-time.After(3 * time.Second):
		t.Fatal("TUI did not detach")
	}

	cli2 := dialSession(t, opt.Paths, opt.Name)
	defer cli2.Close()
	init := initialize(t, cli2)
	if init.Session.Agents != 1 {
		t.Fatalf("running agents after detach: %+v", init.Session)
	}
	list := callT[proto.AgentListResult](t, cli2, proto.MethodAgentList, struct{}{})
	if len(list.Agents) != 1 || !list.Agents[0].Running {
		t.Fatalf("agents after detach: %+v", list.Agents)
	}
	callT[bool](t, cli2, proto.MethodAgentShow, proto.AgentParams{ID: id})
	callT[bool](t, cli2, proto.MethodAgentClose, proto.AgentParams{ID: id})

	deadline := time.Now().Add(3 * time.Second)
	for {
		list = callT[proto.AgentListResult](t, cli2, proto.MethodAgentList, struct{}{})
		if !list.Agents[0].Running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("agent did not stop")
		}
		time.Sleep(10 * time.Millisecond)
	}
	log, err := os.ReadFile(started.Agent.Log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "agent-ready") || !strings.Contains(string(log), "input:hi") {
		t.Fatalf("agent log: %q", log)
	}
}

func waitForFrame(t *testing.T, frames <-chan proto.Frame, want string) {
	t.Helper()
	waitForFrameAll(t, frames, want)
}

func waitForFrameAll(t *testing.T, frames <-chan proto.Frame, wants ...string) {
	t.Helper()
	var (
		screen [][]rune
		w, h   int
		seen   []string
	)
	apply := func(f proto.Frame) {
		if f.Width <= 0 || f.Height <= 0 {
			return
		}
		if f.Full || f.Width != w || f.Height != h {
			w, h = f.Width, f.Height
			screen = make([][]rune, h)
			for y := range screen {
				screen[y] = make([]rune, w)
				for x := range screen[y] {
					screen[y][x] = ' '
				}
			}
		}
		for _, c := range f.Cells {
			if c.X >= 0 && c.X < w && c.Y >= 0 && c.Y < h {
				screen[c.Y][c.X] = c.Ch
			}
		}
	}
	text := func() string {
		var b strings.Builder
		for y := range screen {
			b.WriteString(string(screen[y]))
			b.WriteByte('\n')
		}
		return b.String()
	}
	matched := make([]bool, len(wants))
	remaining := len(wants)
	if remaining == 0 {
		return
	}
	for {
		select {
		case f := <-frames:
			apply(f)
			cur := text()
			for i, want := range wants {
				if !matched[i] && strings.Contains(cur, want) {
					matched[i] = true
					remaining--
				}
			}
			if remaining == 0 {
				return
			}
			if len(seen) < 5 && f.Width > 0 {
				seen = append(seen, cur)
			}
		case <-time.After(3 * time.Second):
			var missing []string
			for i, want := range wants {
				if !matched[i] {
					missing = append(missing, want)
				}
			}
			t.Fatalf("no frame containing %q; recent screens: %q", missing, seen)
		}
	}
}

func frameText(f proto.Frame) string {
	var b strings.Builder
	for _, c := range f.Cells {
		b.WriteRune(c.Ch)
	}
	return b.String()
}

func frameContains(f proto.Frame, want string) bool {
	return strings.Contains(frameText(f), want)
}

func TestSessionWrapPromptPersistsConfig(t *testing.T) {
	opt, _, _, cleanup := newTestSessionWith(t, "\n", func(o *Options) {
		o.Editor.ToolStrip = false
	})
	defer cleanup()

	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	_ = callT[bool](t, cli, proto.MethodUIAttach, proto.AttachParams{Width: 14, Height: 10})
	// Enter Insert mode and type 10 chars to overflow the 10-cell text width, then press Enter to save wrap=true.
	for _, k := range []string{"i", "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "<CR>"} {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: k})
	}
	// Sync on a round-trip RPC so the core loop has processed every key and saved config.toml.
	_ = callT[proto.BufferListResult](t, cli, proto.MethodBufferList, nil)

	loaded, err := config.Load(opt.Paths.ConfigFile())
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if !loaded.Editor.WrapConfigured() || !loaded.Editor.SoftWrap() {
		t.Fatalf("persisted config wrap = %v (configured=%v), want true", loaded.Editor.SoftWrap(), loaded.Editor.WrapConfigured())
	}
}

func TestSessionScrollPromptPersistsConfig(t *testing.T) {
	opt, _, _, cleanup := newTestSessionWith(t, "one\ntwo\nthree\n", func(o *Options) {
		o.Editor.ToolStrip = false
		o.Editor.MouseScroll = ""
	})
	defer cleanup()

	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	_ = callT[bool](t, cli, proto.MethodUIAttach, proto.AttachParams{Width: 40, Height: 10})
	notify(t, cli, proto.MethodInputMouse, proto.InputMouse{X: 10, Y: 2, Action: "wheel_down"})
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
	_ = callT[proto.BufferListResult](t, cli, proto.MethodBufferList, nil)

	loaded, err := config.Load(opt.Paths.ConfigFile())
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if loaded.Editor.MouseScroll != "free" {
		t.Fatalf("persisted mouse_scroll = %q, want free", loaded.Editor.MouseScroll)
	}
}

func TestSessionProjectTitleAndStatus(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "apollo")
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/apollo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "main.go")
	if err := os.WriteFile(file, []byte("package sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("default session name uses project root", func(t *testing.T) {
		ed := config.Default().Editor
		ed.ToolStrip = false
		opt := Options{Paths: paths, Name: NameForDir(sub), Path: file, Dir: sub, Editor: ed}
		s, err := New(opt)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- s.Serve(context.Background()) }()
		defer func() {
			s.Stop()
			<-done
		}()

		cli := dialSession(t, paths, opt.Name)
		defer cli.Close()
		_ = callT[proto.InitializeResult](t, cli, proto.MethodInitialize, proto.InitializeParams{Protocol: proto.Version, Client: "tui"})
		frames := make(chan proto.Frame, 8)
		cli.Handle(proto.MethodUIFrame, func(p json.RawMessage) {
			var f proto.Frame
			if json.Unmarshal(p, &f) == nil {
				frames <- f
			}
		})
		_ = callT[bool](t, cli, proto.MethodUIAttach, proto.AttachParams{Width: 80, Height: 10})
		select {
		case f := <-frames:
			if f.Title != "apollo — main.go" {
				t.Fatalf("frame Title = %q, want %q", f.Title, "apollo — main.go")
			}
			if !frameContains(f, "apollo") {
				t.Fatalf("frame status missing project name: %q", frameText(f))
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for initial frame")
		}
	})

	t.Run("explicit session name overrides project folder", func(t *testing.T) {
		ed := config.Default().Editor
		ed.ToolStrip = false
		opt := Options{Paths: paths, Name: "custom-sess", Path: file, Dir: sub, Editor: ed}
		s, err := New(opt)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- s.Serve(context.Background()) }()
		defer func() {
			s.Stop()
			<-done
		}()

		cli := dialSession(t, paths, opt.Name)
		defer cli.Close()
		_ = callT[proto.InitializeResult](t, cli, proto.MethodInitialize, proto.InitializeParams{Protocol: proto.Version, Client: "tui"})
		frames := make(chan proto.Frame, 8)
		cli.Handle(proto.MethodUIFrame, func(p json.RawMessage) {
			var f proto.Frame
			if json.Unmarshal(p, &f) == nil {
				frames <- f
			}
		})
		_ = callT[bool](t, cli, proto.MethodUIAttach, proto.AttachParams{Width: 80, Height: 10})
		select {
		case f := <-frames:
			if f.Title != "custom-sess — main.go" {
				t.Fatalf("frame Title = %q, want %q", f.Title, "custom-sess — main.go")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for initial frame")
		}
	})
}
