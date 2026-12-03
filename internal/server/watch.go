package server

import (
	"path/filepath"

	"github.com/fsnotify/fsnotify"
)

// fileWatcher reports changes to the open file. It watches the file's
// directory, not the file: Claude Code and most editors save by writing a new
// file and renaming it over the old one, which ends a watch on the file
// itself.
type fileWatcher struct {
	w         *fsnotify.Watcher
	dir, file string // resolved through symlinks
	want      string // the path as the core gave it
}

func newWatcher() (*fileWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return &fileWatcher{}, err
	}
	return &fileWatcher{w: w}, nil
}

// set watches path ("" for nothing); repeated calls with the same path are
// cheap. It runs on the core goroutine, like matches.
func (w *fileWatcher) set(path string) {
	if w == nil || w.w == nil || path == w.want {
		return
	}
	w.want = path
	file := path
	if r, err := filepath.EvalSymlinks(path); err == nil {
		file = r
	}
	dir := filepath.Dir(file)
	if path == "" {
		dir, file = "", ""
	}
	if dir != w.dir {
		if w.dir != "" {
			_ = w.w.Remove(w.dir)
		}
		w.dir = ""
		if dir != "" && w.w.Add(dir) == nil {
			w.dir = dir
		}
	}
	w.file = file
}

func (w *fileWatcher) matches(name string) bool {
	return w != nil && w.file != "" && filepath.Clean(name) == w.file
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
