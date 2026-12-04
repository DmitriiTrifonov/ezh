package client

import (
	"path/filepath"

	"github.com/fsnotify/fsnotify"
)

// fileWatcher watches the directories of all open files so atomic renames do
// not end the watch. Event paths are resolved back to core buffer paths.
type fileWatcher struct {
	w     *fsnotify.Watcher
	dirs  map[string]struct{}
	files map[string]string
}

func newWatcher() (*fileWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return &fileWatcher{}, err
	}
	return &fileWatcher{w: w}, nil
}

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
		if _, ok := w.dirs[dir]; !ok && w.w.Add(dir) == nil {
			if w.dirs == nil {
				w.dirs = make(map[string]struct{})
			}
			w.dirs[dir] = struct{}{}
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
