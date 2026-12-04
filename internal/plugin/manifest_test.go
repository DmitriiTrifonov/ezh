package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseManifest(t *testing.T) {
	body := `name = "harpoon"
version = "0.3.0"
api = "1"
kind = "lua"
entry = "init.lua"
capabilities = ["buffer.read", "keymap"]
`
	m, err := ParseManifest([]byte(body), "plugin.toml")
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "harpoon" || m.Kind != "lua" || !m.HasCapability("keymap") || m.HasCapability("buffer.edit") {
		t.Fatalf("manifest: %+v", m)
	}
}

func TestParseManifestRejectsBadFields(t *testing.T) {
	cases := map[string]string{
		"unknown key":   "name = \"a\"\napi = \"1\"\nkind = \"lua\"\nentry = \"init.lua\"\nextra = 1\n",
		"bad name":      "name = \"../a\"\napi = \"1\"\nkind = \"lua\"\nentry = \"init.lua\"\n",
		"api":           "name = \"a\"\napi = \"2\"\nkind = \"lua\"\nentry = \"init.lua\"\n",
		"kind":          "name = \"a\"\napi = \"1\"\nkind = \"wasm\"\nentry = \"init.lua\"\n",
		"escape entry":  "name = \"a\"\napi = \"1\"\nkind = \"lua\"\nentry = \"../init.lua\"\n",
		"capability":    "name = \"a\"\napi = \"1\"\nkind = \"lua\"\nentry = \"init.lua\"\ncapabilities = [\"root\"]\n",
		"duplicate cap": "name = \"a\"\napi = \"1\"\nkind = \"lua\"\nentry = \"init.lua\"\ncapabilities = [\"data\", \"data\"]\n",
	}
	for name, body := range cases {
		if _, err := ParseManifest([]byte(body), "plugin.toml"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestLoadManifestChecksEntry(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.toml"), []byte(`name = "a"
api = "1"
kind = "lua"
entry = "init.lua"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(dir); err == nil {
		t.Fatal("missing entry was accepted")
	}
	if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte("return true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(dir); err != nil {
		t.Fatal(err)
	}
}

func TestNewCapabilities(t *testing.T) {
	old := Manifest{Capabilities: []string{"buffer.read"}}
	next := Manifest{Capabilities: []string{"buffer.read", "keymap", "data"}}
	got := NewCapabilities(old, next)
	if strings.Join(got, ",") != "data,keymap" {
		t.Fatalf("new capabilities: %v", got)
	}
	if got := NewCapabilities(next, old); len(got) != 0 {
		t.Fatalf("shrinking requested approval: %v", got)
	}
}

func TestSplitSource(t *testing.T) {
	cases := []struct{ in, src, ref string }{
		{"github.com/user/repo", "github.com/user/repo", ""},
		{"github.com/user/repo@v1.2.0", "github.com/user/repo", "v1.2.0"},
		{"git@github.com:user/repo.git", "git@github.com:user/repo.git", ""},
		{"git@github.com:user/repo.git@abc123", "git@github.com:user/repo.git", "abc123"},
		{"https://user@host/repo.git@v1", "https://user@host/repo.git", "v1"},
		{"/tmp/repo@main", "/tmp/repo", "main"},
	}
	for _, c := range cases {
		src, ref, err := SplitSource(c.in)
		if err != nil || src != c.src || ref != c.ref {
			t.Errorf("%q -> %q %q %v, want %q %q", c.in, src, ref, err, c.src, c.ref)
		}
	}
	if _, _, err := SplitSource(" "); err == nil {
		t.Fatal("empty source accepted")
	}
}

func TestNormalizeURL(t *testing.T) {
	cases := map[string]string{
		"github.com/a/b":    "https://github.com/a/b",
		"gitlab.com/a/b@v1": "https://gitlab.com/a/b@v1",
		"https://host/a":    "https://host/a",
		"git@host:a/b":      "git@host:a/b",
		"/tmp/a":            "/tmp/a",
		"../a":              "../a",
		"user/repo":         "user/repo",
	}
	for in, want := range cases {
		if got := NormalizeURL(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestSuggestedName(t *testing.T) {
	cases := map[string]string{
		"github.com/user/ezh-harpoon": "ezh-harpoon",
		"https://host/z.git":          "z",
		"git@host:user/repo.git/":     "repo",
		"/tmp/MyPlugin":               "myplugin",
	}
	for in, want := range cases {
		if got := SuggestedName(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestDiscoverReportsBrokenPlugins(t *testing.T) {
	p := testPaths(t)
	if err := os.MkdirAll(filepath.Join(p.Plugins, "broken"), 0o700); err != nil {
		t.Fatal(err)
	}
	good := filepath.Join(p.Plugins, "good")
	if err := os.MkdirAll(good, 0o700); err != nil {
		t.Fatal(err)
	}
	writePlugin(t, good, Manifest{Name: "good", Version: "1", API: "1", Kind: "lua", Entry: "init.lua"}, "return true\n")
	installed, errs := Discover(p)
	if len(installed) != 1 || installed[0].Manifest.Name != "good" {
		t.Fatalf("installed: %+v", installed)
	}
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "broken") {
		t.Fatalf("errors: %v", errs)
	}
}

func TestDiscoverMissingFolder(t *testing.T) {
	p := testPaths(t)
	installed, errs := Discover(p)
	if len(installed) != 0 || len(errs) != 0 {
		t.Fatalf("installed %v errors %v", installed, errs)
	}
}

func TestAddRejectsUnapprovedCapabilities(t *testing.T) {
	p := testPaths(t)
	repo := testRepo(t, Manifest{Name: "hello", API: "1", Kind: "lua", Entry: "init.lua", Capabilities: []string{"buffer.read"}}, "return true\n", "v1.0.0")
	_, err := Add(p, repo+"@v1.0.0", AddOptions{})
	if !errors.Is(err, ErrNotApproved) {
		t.Fatalf("err = %v, want ErrNotApproved", err)
	}
	if _, err := os.Stat(filepath.Join(p.Plugins, "hello")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected plugin was left on disk: %v", err)
	}
}
