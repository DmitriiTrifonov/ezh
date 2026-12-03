package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")

	c, err := Load(path)
	if err != nil || c != Default() {
		t.Fatalf("missing file: %+v, %v", c, err)
	}

	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("[editor]\nkeys = \"select\"\ntab_width = 8\n")
	c, err = Load(path)
	if err != nil || c.Editor.Keys != "select" || c.Editor.TabWidth != 8 || !c.Editor.Mouse {
		t.Fatalf("got %+v, %v", c, err)
	}

	for in, want := range map[string]string{
		"[editor]\nkeyz = \"vim\"\n":   "keyz",
		"[editor]\nkeys = \"emacs\"\n": "emacs",
		"[editor]\ntab_width = 0\n":    "tab_width",
		"[editor\n":                    "config.toml",
	} {
		write(in)
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want it to mention %q", in, err, want)
		}
	}
}
