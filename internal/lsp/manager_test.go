package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
)

func TestWorkspaceRoot(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := workspaceRoot(nested, []string{"go.mod", ".git"}); got != root {
		t.Fatalf("root = %q, want %q", got, root)
	}
	loose := t.TempDir()
	if got := workspaceRoot(loose, []string{"go.mod"}); got != loose {
		t.Fatalf("without a marker = %q, want %q", got, loose)
	}
}

func TestManagerLanguageForPath(t *testing.T) {
	m := NewManager(ManagerOptions{Languages: config.DefaultLanguages()})
	defer m.CloseAll()
	cases := map[string]string{
		"main.go": "go", "main.rs": "rust", "a.tsx": "tsx",
		"a.ts": "typescript", "a.py": "python", "a.unknown": "",
	}
	for path, want := range cases {
		name, _, ok := m.LanguageForPath(filepath.Join("/tmp", path))
		if want == "" {
			if ok {
				t.Errorf("%s: got language %q, want none", path, name)
			}
			continue
		}
		if !ok || name != want {
			t.Errorf("%s: got %q (%v), want %q", path, name, ok, want)
		}
	}
}

func TestManagerReportsMissingServer(t *testing.T) {
	status := make(chan string, 4)
	m := NewManager(ManagerOptions{
		Languages: map[string]config.Language{
			"foo": {Extensions: []string{".foo"}, Command: []string{"ezh-missing-lsp-server"}, LanguageID: "foo"},
		},
		OnStatus: func(language, s string) { status <- language + ": " + s },
	})
	defer m.CloseAll()
	path := filepath.Join(t.TempDir(), "a.foo")
	m.Update(path, "hello\n", 1)
	select {
	case s := <-status:
		if !strings.Contains(s, "not found") {
			t.Fatalf("status %q", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no status for a missing server")
	}
	if got := m.Status()["foo"]; !strings.Contains(got, "not found") {
		t.Fatalf("status map %q", got)
	}
}
