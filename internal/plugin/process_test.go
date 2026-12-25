package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProcessPluginEnvironmentAndStop(t *testing.T) {
	p := testPaths(t)
	m := Manifest{Name: "worker", API: "1", Kind: "process", Entry: "run.sh", Capabilities: []string{"buffer.read"}}
	dir := filepath.Join(p.Plugins, m.Name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `#!/bin/sh
printf '%s\n' "$EZH_PLUGIN|$EZH_SESSION|$EZH_CLIENT|$EZH_SOCKET|$EZH_PLUGIN_DATA" > "$EZH_PLUGIN_DATA/env"
exec sleep 30
`
	writePlugin(t, dir, m, body)
	errs := make(chan error, 4)
	host := NewHost(HostOptions{
		Paths: p, Session: "proj", Socket: "/tmp/ezh.sock", ProjectDir: p.Home,
		API: newFakeAPI(),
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
	env := filepath.Join(p.PluginData("worker"), "env")
	want := []string{"worker", "proj", "plugin", "/tmp/ezh.sock", p.PluginData("worker")}
	// Wait for the complete line, not just the file: the shell creates
	// the file before printf writes into it, so existence alone races
	// with an empty read.
	waitFor(t, "process environment", func() bool {
		data, err := os.ReadFile(env)
		if err != nil {
			return false
		}
		return len(strings.Split(strings.TrimSpace(string(data)), "|")) == len(want)
	})
	data, err := os.ReadFile(env)
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Split(strings.TrimSpace(string(data)), "|")
	if len(fields) != len(want) {
		t.Fatalf("environment: %q", data)
	}
	for i, value := range want {
		if fields[i] != value {
			t.Errorf("env field %d = %q, want %q", i, fields[i], value)
		}
	}
	start := time.Now()
	host.Close()
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("Close took %s", elapsed)
	}
	select {
	case err := <-errs:
		t.Fatalf("unexpected process error: %v", err)
	default:
	}
}

func TestProcessPluginExitIsReported(t *testing.T) {
	p := testPaths(t)
	m := Manifest{Name: "crash", API: "1", Kind: "process", Entry: "run.sh"}
	dir := filepath.Join(p.Plugins, m.Name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writePlugin(t, dir, m, "#!/bin/sh\nexit 3\n")
	errs := make(chan error, 4)
	host := NewHost(HostOptions{
		Paths: p, Session: "proj", ProjectDir: p.Home, API: newFakeAPI(),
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
	defer host.Close()
	select {
	case err := <-errs:
		if !strings.Contains(err.Error(), "process exited") {
			t.Fatalf("error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("process exit was not reported")
	}
}
