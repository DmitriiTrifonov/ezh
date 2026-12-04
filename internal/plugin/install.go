package plugin

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/DmitriiTrifonov/ezh/internal/config"
)

// ErrNotApproved is returned when the user declined the requested
// capabilities.
var ErrNotApproved = errors.New("plugin installation was not approved")

// LockedPlugin is one entry in config/plugins.lock. Ref is the ref the user
// asked for ("" means the latest tag); Commit is the exact SHA that makes the
// installation reproducible.
type LockedPlugin struct {
	Name    string `toml:"name"`
	Source  string `toml:"source"`
	Ref     string `toml:"ref,omitempty"`
	Commit  string `toml:"commit"`
	Version string `toml:"version,omitempty"`
}

// Lock is config/plugins.lock.
type Lock struct {
	Plugins []LockedPlugin `toml:"plugin"`
}

// LockPath is the lock file inside Paths.Config.
func LockPath(p config.Paths) string { return filepath.Join(p.Config, "plugins.lock") }

// ReadLock loads plugins.lock; a missing file is an empty lock.
func ReadLock(p config.Paths) (Lock, error) {
	data, err := os.ReadFile(LockPath(p))
	if errors.Is(err, os.ErrNotExist) {
		return Lock{}, nil
	}
	if err != nil {
		return Lock{}, err
	}
	var lock Lock
	if err := toml.Unmarshal(data, &lock); err != nil {
		return Lock{}, fmt.Errorf("%s: %w", LockPath(p), err)
	}
	sort.Slice(lock.Plugins, func(i, j int) bool { return lock.Plugins[i].Name < lock.Plugins[j].Name })
	return lock, nil
}

// WriteLock replaces plugins.lock atomically so a crash never leaves half a
// file behind.
func WriteLock(p config.Paths, lock Lock) error {
	sort.Slice(lock.Plugins, func(i, j int) bool { return lock.Plugins[i].Name < lock.Plugins[j].Name })
	data, err := toml.Marshal(lock)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(p.Config, 0o700); err != nil {
		return err
	}
	path := LockPath(p)
	tmp, err := os.CreateTemp(p.Config, "plugins.lock.tmp-")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func (l *Lock) find(name string) (LockedPlugin, bool) {
	for _, e := range l.Plugins {
		if e.Name == name {
			return e, true
		}
	}
	return LockedPlugin{}, false
}

func (l *Lock) put(entry LockedPlugin) {
	for i := range l.Plugins {
		if l.Plugins[i].Name == entry.Name {
			l.Plugins[i] = entry
			return
		}
	}
	l.Plugins = append(l.Plugins, entry)
}

func (l *Lock) remove(name string) {
	out := l.Plugins[:0]
	for _, e := range l.Plugins {
		if e.Name != name {
			out = append(out, e)
		}
	}
	l.Plugins = out
}

// AddOptions control an install or update.
type AddOptions struct {
	// Approve is called with the manifest before the plugin is installed.
	// nil rejects every install that requests capabilities.
	Approve func(Manifest) bool
	// Report receives update diffs; nil discards them.
	Report io.Writer
}

// Add clones source into Paths.Plugins, resolves its manifest and records the
// exact commit in plugins.lock (docs/ARCHITECTURE.md, section 10.1).
func Add(p config.Paths, source string, opt AddOptions) (LockedPlugin, error) {
	src, ref, err := SplitSource(source)
	if err != nil {
		return LockedPlugin{}, err
	}
	lock, err := ReadLock(p)
	if err != nil {
		return LockedPlugin{}, err
	}
	if err := os.MkdirAll(p.Plugins, 0o700); err != nil {
		return LockedPlugin{}, err
	}
	tmp, err := os.MkdirTemp(p.Plugins, ".tmp-")
	if err != nil {
		return LockedPlugin{}, err
	}
	defer os.RemoveAll(tmp)
	commit, err := checkout(src, ref, tmp)
	if err != nil {
		return LockedPlugin{}, err
	}
	m, err := LoadManifest(tmp)
	if err != nil {
		return LockedPlugin{}, err
	}
	target := filepath.Join(p.Plugins, m.Name)
	if _, err := os.Stat(target); err == nil {
		return LockedPlugin{}, fmt.Errorf("plugin %q is already installed", m.Name)
	} else if !errors.Is(err, os.ErrNotExist) {
		return LockedPlugin{}, err
	}
	if _, ok := lock.find(m.Name); ok {
		return LockedPlugin{}, fmt.Errorf("plugin %q is already in %s", m.Name, LockPath(p))
	}
	if !approve(opt.Approve, m) {
		return LockedPlugin{}, ErrNotApproved
	}
	if err := os.Rename(tmp, target); err != nil {
		return LockedPlugin{}, err
	}
	entry := LockedPlugin{Name: m.Name, Source: src, Ref: ref, Commit: commit, Version: m.Version}
	lock.put(entry)
	if err := WriteLock(p, lock); err != nil {
		os.RemoveAll(target)
		return LockedPlugin{}, err
	}
	return entry, nil
}

// Remove deletes a plugin and its data folder. It also drops the lock entry.
func Remove(p config.Paths, name string) error {
	if !ValidName(name) {
		return fmt.Errorf("invalid plugin name %q", name)
	}
	dir := filepath.Join(p.Plugins, name)
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.RemoveAll(p.PluginData(name)); err != nil {
		return err
	}
	lock, err := ReadLock(p)
	if err != nil {
		return err
	}
	lock.remove(name)
	return WriteLock(p, lock)
}

// Update re-resolves one plugin, prints what would change and swaps the
// folder atomically. Empty name updates every lock entry.
func Update(p config.Paths, name string, opt AddOptions) ([]LockedPlugin, error) {
	lock, err := ReadLock(p)
	if err != nil {
		return nil, err
	}
	var targets []LockedPlugin
	if name != "" {
		entry, ok := lock.find(name)
		if !ok {
			return nil, fmt.Errorf("plugin %q is not installed", name)
		}
		targets = []LockedPlugin{entry}
	} else {
		targets = append(targets, lock.Plugins...)
	}
	var updated []LockedPlugin
	var errs []error
	for _, old := range targets {
		entry, err := updateOne(p, old, opt)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", old.Name, err))
			continue
		}
		if entry.Commit != old.Commit {
			lock.put(entry)
			updated = append(updated, entry)
		}
	}
	if err := WriteLock(p, lock); err != nil {
		errs = append(errs, err)
	}
	return updated, errors.Join(errs...)
}

func updateOne(p config.Paths, old LockedPlugin, opt AddOptions) (LockedPlugin, error) {
	tmp, err := os.MkdirTemp(p.Plugins, ".update-")
	if err != nil {
		return old, err
	}
	defer os.RemoveAll(tmp)
	commit, err := checkout(old.Source, old.Ref, tmp)
	if err != nil {
		return old, err
	}
	m, err := LoadManifest(tmp)
	if err != nil {
		return old, err
	}
	if m.Name != old.Name {
		return old, fmt.Errorf("manifest name changed to %q", m.Name)
	}
	if commit == old.Commit {
		return old, nil
	}
	report := opt.Report
	if report != nil {
		log, _ := gitOutput(tmp, "log", "--oneline", "--no-decorate", old.Commit+".."+commit)
		if log == "" {
			log, _ = gitOutput(tmp, "log", "-1", "--format=%h %s", commit)
		}
		stat, _ := gitOutput(tmp, "diff", "--stat", old.Commit, commit)
		if log == "" && stat == "" {
			fmt.Fprintf(report, "%s: %s -> %s\n", old.Name, short(old.Commit), short(commit))
		} else {
			fmt.Fprintf(report, "%s:\n%s%s\n", old.Name, log, stat)
		}
	}
	newCaps := NewCapabilities(currentManifest(p, old.Name), m)
	if len(newCaps) > 0 && !approve(opt.Approve, m) {
		return old, ErrNotApproved
	}
	dir := filepath.Join(p.Plugins, old.Name)
	backup := dir + ".old"
	_ = os.RemoveAll(backup)
	if err := os.Rename(dir, backup); err != nil {
		return old, err
	}
	if err := os.Rename(tmp, dir); err != nil {
		_ = os.Rename(backup, dir)
		return old, err
	}
	_ = os.RemoveAll(backup)
	return LockedPlugin{Name: m.Name, Source: old.Source, Ref: old.Ref, Commit: commit, Version: m.Version}, nil
}

func currentManifest(p config.Paths, name string) Manifest {
	m, err := LoadManifest(filepath.Join(p.Plugins, name))
	if err != nil {
		return Manifest{Name: name}
	}
	return m
}

// Sync makes the installation match sources from [plugins] install in
// config.toml: missing plugins are added, pinned ones updated, and lock
// entries that are no longer configured are removed.
func Sync(p config.Paths, sources []string, opt AddOptions) error {
	var errs []error
	failed := false
	wanted := make(map[string]bool, len(sources))
	for _, source := range sources {
		src, ref, err := SplitSource(source)
		if err != nil {
			errs = append(errs, err)
			failed = true
			continue
		}
		lock, err := ReadLock(p)
		if err != nil {
			errs = append(errs, err)
			failed = true
			continue
		}
		if entry, ok := lock.findBySource(src); ok {
			wanted[entry.Name] = true
			if entry.Ref == ref {
				continue
			}
			next := entry
			next.Ref = ref
			updated, err := updateOne(p, next, opt)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", source, err))
				failed = true
				continue
			}
			lock, err := ReadLock(p)
			if err != nil {
				errs = append(errs, err)
				failed = true
				continue
			}
			lock.put(updated)
			if err := WriteLock(p, lock); err != nil {
				errs = append(errs, err)
				failed = true
			}
			continue
		}
		entry, err := Add(p, source, opt)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", source, err))
			failed = true
			continue
		}
		wanted[entry.Name] = true
	}
	if failed {
		return errors.Join(errs...)
	}
	lock, err := ReadLock(p)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, entry := range append([]LockedPlugin(nil), lock.Plugins...) {
		if !wanted[entry.Name] {
			if err := Remove(p, entry.Name); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", entry.Name, err))
			}
		}
	}
	return errors.Join(errs...)
}

func (l *Lock) findBySource(source string) (LockedPlugin, bool) {
	want := NormalizeURL(source)
	for _, e := range l.Plugins {
		if NormalizeURL(e.Source) == want {
			return e, true
		}
	}
	return LockedPlugin{}, false
}

// List returns installed plugins in name order, using the manifest as the
// source of truth and the lock for commit information when it is present.
func List(p config.Paths) ([]Installed, []error) {
	return Discover(p)
}

// checkout clones source into dir and checks out ref (or the latest tag).
// It returns the exact commit.
func checkout(source, ref, dir string) (commit string, err error) {
	url := NormalizeURL(source)
	if out, err := runGit("", "clone", "--quiet", "--no-checkout", url, dir); err != nil {
		return "", fmt.Errorf("git clone %s: %w: %s", url, err, out)
	}
	if ref == "" {
		tag := ""
		if out, err := gitOutput(dir, "tag", "--sort=-v:refname"); err == nil {
			for _, line := range strings.Split(out, "\n") {
				if t := strings.TrimSpace(line); t != "" {
					tag = t
					break
				}
			}
		}
		ref = tag
		if ref == "" {
			ref = "HEAD"
		}
	}
	commit, err = gitOutput(dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil || strings.TrimSpace(commit) == "" {
		return "", fmt.Errorf("git ref %q was not found", ref)
	}
	commit = strings.TrimSpace(commit)
	if out, err := runGit(dir, "checkout", "--quiet", "--detach", commit); err != nil {
		return "", fmt.Errorf("git checkout %s: %w: %s", short(commit), err, out)
	}
	return commit, nil
}

// SplitSource separates "host/user/repo@v1.2" into source and ref. An @ that
// belongs to an SSH user (git@host:path) is not a ref separator.
func SplitSource(input string) (source, ref string, err error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", "", errors.New("empty plugin source")
	}
	if i := strings.LastIndexByte(input, '@'); i > 0 {
		if i > strings.LastIndexAny(input, "/:") {
			input, ref = input[:i], input[i+1:]
		}
	}
	if strings.TrimSpace(input) == "" {
		return "", "", errors.New("empty plugin source")
	}
	return input, ref, nil
}

// NormalizeURL turns the short forms from the docs into cloneable URLs.
func NormalizeURL(source string) string {
	switch {
	case strings.HasPrefix(source, "github.com/"),
		strings.HasPrefix(source, "gitlab.com/"),
		strings.HasPrefix(source, "bitbucket.org/"):
		return "https://" + source
	case strings.Contains(source, "://"),
		strings.HasPrefix(source, "git@"),
		strings.HasPrefix(source, "/"),
		strings.HasPrefix(source, "."):
		return source
	}
	first, _, _ := strings.Cut(source, "/")
	if strings.Contains(first, ".") {
		return "https://" + source
	}
	return source
}

// SuggestedName derives the folder name from a source before the manifest is
// read; the manifest name wins when it has one.
func SuggestedName(source string) string {
	source = strings.TrimSuffix(strings.TrimRight(source, "/"), ".git")
	base := source
	if i := strings.LastIndexAny(base, "/:"); i >= 0 {
		base = base[i+1:]
	}
	base = strings.ToLower(base)
	return base
}

func approve(fn func(Manifest) bool, m Manifest) bool {
	if fn == nil {
		return len(m.Capabilities) == 0
	}
	return fn(m)
}

func runGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return strings.TrimSpace(buf.String()), err
}

func gitOutput(dir string, args ...string) (string, error) { return runGit(dir, args...) }

func short(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}
