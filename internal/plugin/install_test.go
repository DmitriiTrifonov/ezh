package plugin

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=ezh", "-c", "user.email=ezh@example.invalid"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commitPlugin(t *testing.T, dir, tag string, m Manifest, body string) {
	t.Helper()
	writePlugin(t, dir, m, body)
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", tag)
	if tag != "" {
		gitIn(t, dir, "tag", tag)
	}
}

func TestAddListUpdateRemove(t *testing.T) {
	p := testPaths(t)
	m := Manifest{Name: "hello", Version: "0.1.0", API: "1", Kind: "lua", Entry: "init.lua", Capabilities: []string{"command"}}
	repo := testRepo(t, m, `ezh.command("hello", function() end)`, "v1.0.0")
	wantCommit := gitIn(t, repo, "rev-parse", "v1.0.0")

	entry, err := Add(p, repo, AddOptions{Approve: yes})
	if err != nil {
		t.Fatal(err)
	}
	if entry.Name != "hello" || entry.Commit != wantCommit || entry.Ref != "" {
		t.Fatalf("entry: %+v (want commit %s)", entry, wantCommit)
	}
	if _, err := os.Stat(filepath.Join(p.Plugins, "hello", "init.lua")); err != nil {
		t.Fatal(err)
	}
	lock, err := ReadLock(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(lock.Plugins) != 1 || lock.Plugins[0].Commit != wantCommit {
		t.Fatalf("lock: %+v", lock)
	}
	installed, errs := List(p)
	if len(installed) != 1 || len(errs) != 0 || installed[0].Manifest.Name != "hello" {
		t.Fatalf("list: %+v %v", installed, errs)
	}
	if _, err := Add(p, repo+"@v1.0.0", AddOptions{Approve: yes}); err == nil {
		t.Fatal("duplicate install was accepted")
	}

	m.Version = "0.2.0"
	commitPlugin(t, repo, "v1.1.0", m, `ezh.command("hello", function(arg) ezh.notify(arg) end)`)
	wantNew := gitIn(t, repo, "rev-parse", "v1.1.0")
	var report bytes.Buffer
	updated, err := Update(p, "hello", AddOptions{Approve: yes, Report: &report})
	if err != nil {
		t.Fatal(err)
	}
	if len(updated) != 1 || updated[0].Commit != wantNew || updated[0].Version != "0.2.0" {
		t.Fatalf("updated: %+v", updated)
	}
	if !strings.Contains(report.String(), "hello:") {
		t.Fatalf("update report: %q", report.String())
	}
	lock, _ = ReadLock(p)
	if lock.Plugins[0].Commit != wantNew {
		t.Fatalf("lock after update: %+v", lock)
	}
	again, err := Update(p, "hello", AddOptions{Approve: yes})
	if err != nil || len(again) != 0 {
		t.Fatalf("second update: %+v %v", again, err)
	}

	data := p.PluginData("hello")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Remove(p, "hello"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(p.Plugins, "hello"), data} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s was not removed: %v", path, err)
		}
	}
	lock, _ = ReadLock(p)
	if len(lock.Plugins) != 0 {
		t.Fatalf("lock after remove: %+v", lock)
	}
}

func TestAddWithoutRefUsesLatestTag(t *testing.T) {
	p := testPaths(t)
	m := Manifest{Name: "hello", API: "1", Kind: "lua", Entry: "init.lua"}
	repo := testRepo(t, m, "return true", "v1.0.0")
	m.Version = "2"
	commitPlugin(t, repo, "v1.10.0", m, "return true")
	entry, err := Add(p, repo, AddOptions{Approve: yes})
	if err != nil {
		t.Fatal(err)
	}
	if entry.Ref != "" {
		t.Fatalf("floating ref stored as %q", entry.Ref)
	}
	if entry.Commit != gitIn(t, repo, "rev-parse", "v1.10.0") {
		t.Fatalf("commit: %+v", entry)
	}
}

func TestAddRejectsMissingRef(t *testing.T) {
	p := testPaths(t)
	repo := testRepo(t, Manifest{Name: "hello", API: "1", Kind: "lua", Entry: "init.lua"}, "return true", "v1.0.0")
	if _, err := Add(p, repo+"@v9.9.9", AddOptions{Approve: yes}); err == nil {
		t.Fatal("missing ref accepted")
	}
}

func TestUpdateRequiresApprovalForNewCapabilities(t *testing.T) {
	p := testPaths(t)
	m := Manifest{Name: "hello", API: "1", Kind: "lua", Entry: "init.lua", Capabilities: []string{"command"}}
	repo := testRepo(t, m, "return true", "v1.0.0")
	if _, err := Add(p, repo+"@v1.0.0", AddOptions{Approve: yes}); err != nil {
		t.Fatal(err)
	}
	m.Capabilities = append(m.Capabilities, "buffer.edit")
	commitPlugin(t, repo, "v1.1.0", m, "return true")
	lock, _ := ReadLock(p)
	entry := lock.Plugins[0]
	entry.Ref = "v1.1.0"
	lock.Plugins[0] = entry
	if err := WriteLock(p, lock); err != nil {
		t.Fatal(err)
	}
	if _, err := Update(p, "hello", AddOptions{Approve: nil}); err == nil {
		t.Fatal("new capability was approved silently")
	}
	if got := gitIn(t, filepath.Join(p.Plugins, "hello"), "rev-parse", "HEAD"); got != lock.Plugins[0].Commit {
		t.Fatalf("rejected update changed the checkout to %s", got)
	}
}

func TestSync(t *testing.T) {
	p := testPaths(t)
	m := Manifest{Name: "hello", Version: "1", API: "1", Kind: "lua", Entry: "init.lua"}
	repo := testRepo(t, m, "return true", "v1.0.0")
	if err := Sync(p, []string{repo + "@v1.0.0"}, AddOptions{Approve: yes}); err != nil {
		t.Fatal(err)
	}
	lock, _ := ReadLock(p)
	if len(lock.Plugins) != 1 || lock.Plugins[0].Ref != "v1.0.0" {
		t.Fatalf("lock after first sync: %+v", lock)
	}
	m.Version = "2"
	commitPlugin(t, repo, "v1.1.0", m, "return true")
	var report bytes.Buffer
	if err := Sync(p, []string{repo + "@v1.1.0"}, AddOptions{Approve: yes, Report: &report}); err != nil {
		t.Fatal(err)
	}
	lock, _ = ReadLock(p)
	if lock.Plugins[0].Ref != "v1.1.0" || lock.Plugins[0].Version != "2" {
		t.Fatalf("lock after second sync: %+v", lock)
	}
	if err := Sync(p, nil, AddOptions{Approve: yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(p.Plugins, "hello")); !os.IsNotExist(err) {
		t.Fatalf("sync did not remove the plugin: %v", err)
	}
}

func TestSyncKeepsPluginsWhenSourceFails(t *testing.T) {
	p := testPaths(t)
	repo := testRepo(t, Manifest{Name: "hello", API: "1", Kind: "lua", Entry: "init.lua"}, "return true", "v1.0.0")
	if err := Sync(p, []string{repo + "@v1.0.0"}, AddOptions{Approve: yes}); err != nil {
		t.Fatal(err)
	}
	if err := Sync(p, []string{repo + "@v9.9.9"}, AddOptions{Approve: yes}); err == nil {
		t.Fatal("missing ref was accepted")
	}
	if _, err := os.Stat(filepath.Join(p.Plugins, "hello")); err != nil {
		t.Fatalf("failed sync removed the installed plugin: %v", err)
	}
}

func TestRemoveInvalidName(t *testing.T) {
	p := testPaths(t)
	if err := Remove(p, "../escape"); err == nil {
		t.Fatal("invalid name accepted")
	}
}
