package client

import (
	"path/filepath"

	"github.com/fsnotify/fsnotify"
)

// watcher reports changes to one file. It watches the file's directory, not
// the file: Claude Code and most editors save by writing a new file and
// renaming it over the old one, which ends a watch on the file itself.
type watcher struct {
	w         *fsnotify.Watcher
	dir, file string // resolved through symlinks
	want      string // the path as the core gave it
}

func newWatcher() (*watcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return &watcher{}, err
	}
	return &watcher{w: w}, nil
}

// set watches path ("" for nothing); repeated calls with the same path are
// cheap.
func (w *watcher) set(path string) {
	if w.w == nil || path == w.want {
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

func (w *watcher) matches(name string) bool {
	return w.file != "" && filepath.Clean(name) == w.file
}

// events yields file system events; nil (never ready) without a watcher.
func (w *watcher) events() <-chan fsnotify.Event {
	if w.w == nil {
		return nil
	}
	return w.w.Events
}

func (w *watcher) errors() <-chan error {
	if w.w == nil {
		return nil
	}
	return w.w.Errors
}

func (w *watcher) close() {
	if w.w != nil {
		w.w.Close()
	}
}
