package server

import (
	"path/filepath"

	"github.com/fsnotify/fsnotify"
)

// fileWatcher watches directories of all open files. Watching directories
// rather than files survives editors that save by renaming a temporary file.
type fileWatcher struct {
	w     *fsnotify.Watcher
	dirs  map[string]struct{}
	files map[string]string // resolved event path -> path used by core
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

// setAll watches paths (none for scratch-only sessions); repeated calls with
// the same set are cheap. It runs on the core goroutine, like matches.
func (w *fileWatcher) setAll(paths []string) {
	if w == nil || w.w == nil {
		return
	}
	files := make(map[string]string, len(paths))
	dirs := make(map[string]struct{})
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
		dirs[filepath.Dir(file)] = struct{}{}
	}
	if equalFiles(w.files, files) {
		return
	}
	for dir := range w.dirs {
		if _, ok := dirs[dir]; !ok {
			_ = w.w.Remove(dir)
		}
	}
	for dir := range dirs {
		if _, ok := w.dirs[dir]; !ok {
			if w.w.Add(dir) == nil {
				if w.dirs == nil {
					w.dirs = make(map[string]struct{})
				}
				w.dirs[dir] = struct{}{}
			}
		}
	}
	w.files = files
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
