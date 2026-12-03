package config

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func fakeEnv(vars map[string]string, home, exe string, dirs ...string) Env {
	set := map[string]bool{}
	for _, d := range dirs {
		set[d] = true
	}
	return Env{
		Getenv:     func(k string) string { return vars[k] },
		UserHome:   func() (string, error) { return home, nil },
		Executable: func() (string, error) { return exe, nil },
		IsDir:      func(p string) bool { return set[p] },
	}
}

func TestResolve(t *testing.T) {
	tests := []struct {
		name     string
		env      Env
		wantHome string
		wantSrc  Source
	}{
		{
			name:     "env wins over portable",
			env:      fakeEnv(map[string]string{EnvHome: "/custom/ezh"}, "/Users/u", "/opt/ezh/ezh", "/opt/ezh/ezh-home"),
			wantHome: "/custom/ezh",
			wantSrc:  SourceEnv,
		},
		{
			name:     "portable next to binary",
			env:      fakeEnv(nil, "/Users/u", "/opt/ezh/ezh", "/opt/ezh/ezh-home"),
			wantHome: "/opt/ezh/ezh-home",
			wantSrc:  SourcePortable,
		},
		{
			name:     "default in user home",
			env:      fakeEnv(nil, "/Users/u", "/opt/ezh/ezh"),
			wantHome: "/Users/u/.ezh",
			wantSrc:  SourceDefault,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Resolve(tt.env)
			if err != nil {
				t.Fatal(err)
			}
			if p.Home != tt.wantHome || p.Source != tt.wantSrc {
				t.Fatalf("got %s (%s), want %s (%s)", p.Home, p.Source, tt.wantHome, tt.wantSrc)
			}
		})
	}
}

func TestResolveNoHome(t *testing.T) {
	env := fakeEnv(nil, "", "/opt/ezh/ezh")
	env.UserHome = func() (string, error) { return "", errors.New("no home") }
	if _, err := Resolve(env); err == nil {
		t.Fatal("want error")
	}
}

func TestAllPathsInsideHome(t *testing.T) {
	p, err := Resolve(fakeEnv(nil, "/Users/u", "/opt/ezh/ezh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range p.All() {
		rel, err := filepath.Rel(p.Home, e.Path)
		if err != nil || strings.HasPrefix(rel, "..") {
			t.Errorf("%s = %s escapes home %s", e.Name, e.Path, p.Home)
		}
	}
	if got := p.PluginData("harpoon"); got != "/Users/u/.ezh/data/harpoon" {
		t.Errorf("PluginData = %s", got)
	}
}

func TestSocketPathFallback(t *testing.T) {
	short := newPaths("/Users/u/.ezh", SourceDefault)
	if path, fb := short.SocketPath("proj"); fb || path != "/Users/u/.ezh/run/proj.sock" {
		t.Errorf("short: got %s fallback=%v", path, fb)
	}

	long := newPaths("/"+strings.Repeat("x", 120), SourceEnv)
	path, fb := long.SocketPath("proj")
	if !fb {
		t.Fatal("long: want fallback")
	}
	if len(path) > maxSocketPath || !strings.HasSuffix(path, "proj.sock") {
		t.Errorf("long: bad fallback path %s", path)
	}
}
