package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func testPluginRepo(t *testing.T, name string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	manifest := `name = "` + name + `"
version = "1.0.0"
api = "1"
kind = "lua"
entry = "init.lua"
capabilities = ["command"]
`
	if err := os.WriteFile(filepath.Join(dir, "plugin.toml"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte(`ezh.command("hello", function() end)`), 0o600); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=ezh", "-c", "user.email=ezh@example.invalid"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("add", "-A")
	git("commit", "-qm", "init")
	git("tag", "v1.0.0")
	return dir
}

func TestPluginAddListRemove(t *testing.T) {
	home := t.TempDir()
	t.Setenv("EZH_HOME", home)
	repo := testPluginRepo(t, "hello")

	var stdout, stderr bytes.Buffer
	if code := run([]string{"plugin", "add", "--yes", repo + "@v1.0.0"}, &stdout, &stderr); code != 0 {
		t.Fatalf("add exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "installed hello") {
		t.Fatalf("add output: %q", stdout.String())
	}
	if _, err := os.Stat(filepath.Join(home, "plugins", "hello", "init.lua")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "config", "plugins.lock")); err != nil {
		t.Fatal(err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"plugin", "list"}, &stdout, &stderr); code != 0 {
		t.Fatalf("list exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "hello") || !strings.Contains(stdout.String(), "command") {
		t.Fatalf("list output: %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"plugin", "rm", "--yes", "hello"}, &stdout, &stderr); code != 0 {
		t.Fatalf("rm exit %d: %s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(home, "plugins", "hello")); !os.IsNotExist(err) {
		t.Fatalf("plugin was not removed: %v", err)
	}
}

func TestPluginAddNeedsApproval(t *testing.T) {
	old := pluginStdin
	pluginStdin = strings.NewReader("n\n")
	defer func() { pluginStdin = old }()
	home := t.TempDir()
	t.Setenv("EZH_HOME", home)
	repo := testPluginRepo(t, "hello")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"plugin", "add", repo + "@v1.0.0"}, &stdout, &stderr); code == 0 {
		t.Fatal("plugin with capabilities was installed without approval")
	}
	if !strings.Contains(stderr.String(), "not approved") {
		t.Fatalf("stderr: %q", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(home, "plugins", "hello")); !os.IsNotExist(err) {
		t.Fatalf("unapproved plugin left on disk: %v", err)
	}
}

func TestPluginListEmpty(t *testing.T) {
	t.Setenv("EZH_HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	if code := run([]string{"plugin", "list"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "no plugins installed") {
		t.Fatalf("output: %q", stdout.String())
	}
}

func TestPluginUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"plugin"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(stderr.String(), "ezh plugin add") {
		t.Fatalf("usage: %q", stderr.String())
	}
}
