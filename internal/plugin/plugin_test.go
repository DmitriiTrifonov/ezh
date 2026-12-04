package plugin

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/DmitriiTrifonov/ezh/internal/config"
)

func testPaths(t *testing.T) config.Paths {
	t.Helper()
	t.Setenv(config.EnvHome, t.TempDir())
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func writePlugin(t *testing.T, dir string, m Manifest, body string) {
	t.Helper()
	data, err := toml.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.toml"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, m.Entry)
	if err := os.MkdirAll(filepath.Dir(entry), 0o700); err != nil {
		t.Fatal(err)
	}
	mode := os.FileMode(0o600)
	if m.Kind == "process" {
		mode = 0o700
	}
	if err := os.WriteFile(entry, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func testRepo(t *testing.T, m Manifest, body, tag string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	writePlugin(t, dir, m, body)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=ezh", "-c", "user.email=ezh@example.invalid"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q")
	git("add", "-A")
	git("commit", "-qm", "init")
	if tag != "" {
		git("tag", tag)
	}
	return dir
}

func yes(Manifest) bool { return true }
