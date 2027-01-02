package server

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/fsnotify/fsnotify"
)

const maxProjectWatchDirs = 512

// fileWatcher watches directories of all open files and, while an external
// agent is running in the project root, also watches project directories so
// edits to unopened files and newly created files can open a review diff.
type fileWatcher struct {
	w            *fsnotify.Watcher
	watched      map[string]struct{}
	openDirs     map[string]struct{}
	projDirs     map[string]struct{}
	files        map[string]string // resolved event path -> path used by core
	skipRoots    []string          // resolved absolute dirs always ignored by project watching
	projOrig     string            // original project root (e.g. s.dir)
	projResolved string            // symlink-resolved project root
}

// setSkipRoots registers absolute directory trees (such as EZH_HOME) that
// project-wide external-edit watching must always ignore.
func (w *fileWatcher) setSkipRoots(paths ...string) {
	if w == nil {
		return
	}
	w.skipRoots = w.skipRoots[:0]
	for _, p := range paths {
		if p == "" {
			continue
		}
		if resolved := resolveWatchPath(p); resolved != "" {
			w.skipRoots = append(w.skipRoots, resolved)
		}
	}
}

func resolveWatchPath(path string) string {
	if path == "" {
		return ""
	}
	clean := filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(resolved)
	}
	// Resolve the deepest existing ancestor so non-existent targets under
	// symlinked roots (e.g. /var -> /private/var on macOS) still match.
	var suffix []string
	cur := clean
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, len(suffix)+1)
			parts = append(parts, filepath.Clean(resolved))
			for i := len(suffix) - 1; i >= 0; i-- {
				parts = append(parts, suffix[i])
			}
			return filepath.Join(parts...)
		}
	}
}

// shouldWatchProjectRoot reports whether dir is a safe project root for
// recursive external-edit watching. Broad roots like $HOME or the filesystem
// root receive constant unrelated writes (logs, shell history, XDG state) and
// must never auto-open diff reviews for unopened files.
func shouldWatchProjectRoot(dir string) bool {
	clean := resolveWatchPath(dir)
	if clean == "" {
		return false
	}
	if filepath.Dir(clean) == clean {
		return false
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if clean == resolveWatchPath(home) {
			return false
		}
	}
	return true
}

func (w *fileWatcher) isSkippedPath(clean string) bool {
	for _, root := range w.skipRoots {
		if clean == root || strings.HasPrefix(clean, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func newWatcher() (*fileWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return &fileWatcher{}, err
	}
	return &fileWatcher{w: w}, nil
}

// set keeps the single-file API used by older in-process clients.
func (w *fileWatcher) set(path string) { w.setAll([]string{path}) }

// setAll watches open paths without project-wide watching.
func (w *fileWatcher) setAll(paths []string) { w.sync(paths, "") }

// sync reconciles watches for open files and (when projectRoot != "") the
// project directory tree. It runs on the core goroutine; repeated calls with
// the same projectRoot do not re-walk the tree.
func (w *fileWatcher) sync(paths []string, projectRoot string) {
	if w == nil || w.w == nil {
		return
	}
	files := make(map[string]string, len(paths))
	openDirs := make(map[string]struct{})
	for _, path := range paths {
		if path == "" {
			continue
		}
		file := path
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			file = resolved
		}
		file = filepath.Clean(file)
		files[file] = path
		openDirs[filepath.Dir(file)] = struct{}{}
	}
	projChanged := projectRoot != w.projOrig
	if projChanged {
		w.projOrig = projectRoot
		w.projResolved = ""
		w.projDirs = nil
		if projectRoot != "" {
			resolved := projectRoot
			if r, err := filepath.EvalSymlinks(projectRoot); err == nil {
				resolved = r
			}
			w.projResolved = filepath.Clean(resolved)
			w.projDirs = w.collectProjectDirs(w.projResolved, maxProjectWatchDirs)
		}
	}
	if !projChanged && equalFiles(w.files, files) {
		return
	}
	w.files = files
	w.openDirs = openDirs
	w.reconcileDirs()
}

func (w *fileWatcher) reconcileDirs() {
	want := make(map[string]struct{}, len(w.openDirs)+len(w.projDirs))
	for dir := range w.openDirs {
		want[dir] = struct{}{}
	}
	for dir := range w.projDirs {
		want[dir] = struct{}{}
	}
	for dir := range w.watched {
		if _, ok := want[dir]; !ok {
			_ = w.w.Remove(dir)
			delete(w.watched, dir)
		}
	}
	for dir := range want {
		if _, ok := w.watched[dir]; !ok {
			if w.w.Add(dir) == nil {
				if w.watched == nil {
					w.watched = make(map[string]struct{})
				}
				w.watched[dir] = struct{}{}
			}
		}
	}
}

func (w *fileWatcher) collectProjectDirs(root string, limit int) map[string]struct{} {
	dirs := make(map[string]struct{})
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		clean := filepath.Clean(path)
		if path != root && (skipWatchDir(d.Name()) || w.isSkippedPath(clean)) {
			return filepath.SkipDir
		}
		if len(dirs) >= limit {
			return filepath.SkipDir
		}
		dirs[clean] = struct{}{}
		return nil
	})
	return dirs
}

func skipWatchDir(name string) bool {
	switch name {
	case ".git", ".hg", ".svn", "node_modules", "vendor", "target",
		"dist", "build", ".next", ".nuxt", ".cache", ".venv", "venv",
		"__pycache__", ".idea", ".vscode", ".ezh",
		".local", ".config", ".state", ".spannercg":
		return true
	}
	return false
}

func isTempWatchFile(base string) bool {
	if base == "" || base == ".DS_Store" {
		return true
	}
	if strings.HasPrefix(base, ".") && strings.Contains(base, ".ezh-") {
		return true
	}
	if strings.HasSuffix(base, "~") || strings.HasSuffix(base, ".swp") || strings.HasSuffix(base, ".swo") || strings.HasSuffix(base, ".tmp") {
		return true
	}
	if strings.HasPrefix(base, "#") && strings.HasSuffix(base, "#") {
		return true
	}
	return false
}

func (w *fileWatcher) hasSkippedAncestor(rel string) bool {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if skipWatchDir(part) {
			return true
		}
	}
	return false
}

func equalFiles(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for path, original := range a {
		if b[path] != original {
			return false
		}
	}
	return true
}

func (w *fileWatcher) match(name string) (string, bool) {
	if w == nil {
		return "", false
	}
	path, ok := w.files[filepath.Clean(name)]
	return path, ok
}

func (w *fileWatcher) matches(name string) bool {
	_, ok := w.match(name)
	return ok
}

// handleEvent classifies an fsnotify event into either an already-open file or
// one or more unopened/newly-created project files. Newly created project
// subdirectories are added to the watcher automatically.
func (w *fileWatcher) handleEvent(ev fsnotify.Event) (openPath string, projectPaths []string) {
	if w == nil {
		return "", nil
	}
	clean := filepath.Clean(ev.Name)
	if path, ok := w.files[clean]; ok {
		return path, nil
	}
	if w.projResolved == "" || ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Rename) == 0 {
		return "", nil
	}
	rel, err := filepath.Rel(w.projResolved, clean)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", nil
	}
	if w.hasSkippedAncestor(rel) || w.isSkippedPath(clean) {
		return "", nil
	}
	if ev.Op&fsnotify.Create != 0 {
		if fi, err := os.Lstat(clean); err == nil && fi.IsDir() {
			return "", w.watchNewProjectDir(clean)
		}
	}
	if isTempWatchFile(filepath.Base(clean)) {
		return "", nil
	}
	return "", []string{filepath.Join(w.projOrig, rel)}
}

func (w *fileWatcher) watchNewProjectDir(dir string) []string {
	if w.projDirs == nil {
		w.projDirs = make(map[string]struct{})
	}
	var found []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		clean := filepath.Clean(path)
		if d.IsDir() {
			if skipWatchDir(d.Name()) || w.isSkippedPath(clean) || len(w.projDirs) >= maxProjectWatchDirs {
				return filepath.SkipDir
			}
			w.projDirs[clean] = struct{}{}
			if _, ok := w.watched[clean]; !ok {
				if w.w.Add(clean) == nil {
					if w.watched == nil {
						w.watched = make(map[string]struct{})
					}
					w.watched[clean] = struct{}{}
				}
			}
			return nil
		}
		if isTempWatchFile(d.Name()) {
			return nil
		}
		if _, isOpen := w.files[clean]; isOpen {
			return nil
		}
		if rel, err := filepath.Rel(w.projResolved, clean); err == nil && filepath.IsLocal(rel) {
			found = append(found, filepath.Join(w.projOrig, rel))
		}
		return nil
	})
	return found
}

// events yields file system events; nil (never ready) without a watcher.
func (w *fileWatcher) events() <-chan fsnotify.Event {
	if w == nil || w.w == nil {
		return nil
	}
	return w.w.Events
}

func (w *fileWatcher) errors() <-chan error {
	if w == nil || w.w == nil {
		return nil
	}
	return w.w.Errors
}

func (w *fileWatcher) close() {
	if w != nil && w.w != nil {
		_ = w.w.Close()
	}
}
