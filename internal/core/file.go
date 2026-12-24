package core

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/DmitriiTrifonov/ezh/internal/buffer"
	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/syntax"
	"github.com/DmitriiTrifonov/ezh/internal/task"
)

// Authors of buffer text (buffer.AuthorFile = 0 is text loaded from disk).
const (
	AuthorUser buffer.Author = 1 // typed in this editor
	AuthorDisk buffer.Author = 2 // changed on disk by someone else and reloaded
)

// Doc is an open file: its buffer, the editor driving it and how it relates
// to the file on disk.
type Doc struct {
	Path string // absolute; "" for a scratch buffer
	Name string // Path for display: relative to the working directory when inside it

	buf           *buffer.Buffer
	ed            *edit.Editor
	lang          *syntax.Document
	syntaxVersion uint64
	pendingSyntax *SyntaxRequest

	tests        []task.TestCase
	testsVersion uint64
	testsRoot    string
	testsReady   bool
	projectRoot  string

	saved    uint64 // buffer version that matches the file on disk
	conflict bool   // the file changed on disk while there were unsaved edits
	gone     bool   // the file was deleted on disk
}

// short is the file name for messages.
func (d *Doc) short() string {
	if d.Path == "" {
		if d.Name != "" {
			return d.Name
		}
		return "[scratch]"
	}
	return filepath.Base(d.Path)
}

// Dirty reports edits that are not on disk.
func (d *Doc) Dirty() bool { return d.buf.Version() != d.saved || d.gone }

// deletable reports whether the file was deleted on disk while the buffer
// holds no user edits: closing its tab loses nothing, so × and middle click
// close it without the unsaved-changes refusal.
func (d *Doc) deletable() bool { return d.gone && d.buf.Version() == d.saved }

// openDoc loads path; a file that does not exist yet is an empty new doc.
func openDoc(path string) (*Doc, bool, error) {
	d := &Doc{}
	if path == "" {
		d.attach(buffer.New(nil))
		return d, false, nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, false, err
	}
	d.setPath(abs)
	data, err := os.ReadFile(abs)
	isNew := errors.Is(err, fs.ErrNotExist)
	switch {
	case isNew:
	case err != nil:
		if fi, serr := os.Stat(abs); serr == nil && fi.IsDir() {
			return nil, false, fmt.Errorf("%s is a directory: open a file inside it", path)
		}
		return nil, false, err
	}
	d.attach(buffer.New(data))
	return d, isNew, nil
}

func (d *Doc) attach(b *buffer.Buffer) {
	d.buf = b
	d.ed = edit.New(b, AuthorUser)
	d.saved = b.Version()
	d.testsReady = false
	d.newSyntax()
}

func (d *Doc) setPath(abs string) {
	d.Path = abs
	d.Name = abs
	if wd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(wd, abs); err == nil && filepath.IsLocal(rel) {
			d.Name = rel
		}
	}
	d.lang.Close()
	d.lang = nil
	d.testsReady = false
	if d.buf != nil {
		d.newSyntax()
	}
}

func (d *Doc) syncTests(root string) {
	if root != "" {
		d.projectRoot = root
	}
	if d.buf == nil {
		return
	}
	version := d.buf.Version()
	if d.testsReady && d.testsVersion == version && d.testsRoot == d.projectRoot {
		return
	}
	d.testsVersion = version
	d.testsRoot = d.projectRoot
	d.testsReady = true
	if d.Path == "" {
		d.tests = nil
		return
	}
	d.tests = task.DiscoverTests(d.Path, d.projectRoot, d.buf.Snapshot().Bytes())
}

func (d *Doc) newSyntax() {
	d.syntaxVersion = d.buf.Version()
	d.lang = syntax.NewDocument(d.Path, d.syntaxVersion, d.buf.Snapshot().Bytes())
}

func (d *Doc) syncSyntax() {
	d.syncTests(d.projectRoot)
	if d.lang == nil {
		d.newSyntax()
		return
	}
	version := d.buf.Version()
	if d.syntaxVersion == version {
		return
	}
	d.syntaxVersion = version
	if d.lang.UsingTreeSitter() {
		if d.lang.RequestUpdate(version) {
			d.pendingSyntax = &SyntaxRequest{
				Path: d.Path, Version: version, Text: d.buf.Snapshot().Bytes(), Doc: d.lang,
			}
		}
		return
	}
	d.lang.Update(version, nil)
}

// SyntaxRequest is one buffer version waiting for a background tree-sitter
// parse. The server drains it with TakeSyntaxRequest.
type SyntaxRequest struct {
	Path    string
	Version uint64
	Text    []byte
	Doc     *syntax.Document
}

// TakeSyntaxRequest returns one buffer waiting for a background parse.
func (c *Core) TakeSyntaxRequest() (SyntaxRequest, bool) {
	for _, t := range c.tabs {
		if t.doc.pendingSyntax != nil {
			req := *t.doc.pendingSyntax
			t.doc.pendingSyntax = nil
			return req, true
		}
	}
	return SyntaxRequest{}, false
}

// SetSyntaxSpans installs spans parsed in the background for path/version.
func (c *Core) SetSyntaxSpans(path string, version uint64, lines [][]syntax.Span) {
	for _, t := range c.tabs {
		if t.doc.Path == path {
			t.doc.lang.Apply(version, lines)
			return
		}
	}
}

// save writes the buffer to d.Path atomically: a temporary file in the same
// directory, fsync, rename. A symlink is followed so the link stays a link;
// the file's permissions are kept.
func (d *Doc) save() (int64, error) {
	target := d.Path
	if t, err := filepath.EvalSymlinks(target); err == nil {
		target = t
	}
	mode := fs.FileMode(0o644)
	if fi, err := os.Stat(target); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".ezh-*")
	if err != nil {
		return 0, err
	}
	snap := d.buf.Snapshot()
	w := bufio.NewWriterSize(tmp, 64<<10)
	n, err := snap.WriteTo(w)
	if err == nil {
		err = w.Flush()
	}
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), target)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return 0, err
	}
	d.saved = snap.Version()
	d.conflict, d.gone = false, false
	return n, nil
}

// reload replaces the buffer text with data as one undoable external edit
// that touches only the region between the common prefix and suffix, so
// cursors outside it stay where they were.
func (d *Doc) reload(data []byte) error {
	cur := d.buf.Snapshot().Bytes()
	if e, ok := diff(cur, data); ok {
		if err := d.ed.ApplyExternal(AuthorDisk, e); err != nil {
			return err
		}
	}
	d.saved = d.buf.Version()
	d.conflict, d.gone = false, false
	return nil
}

// diff returns the single edit turning a into b, cut at rune boundaries.
func diff(a, b []byte) (buffer.Edit, bool) {
	if bytes.Equal(a, b) {
		return buffer.Edit{}, false
	}
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	for p > 0 && p < len(a) && !utf8.RuneStart(a[p]) {
		p--
	}
	s := 0
	for s < len(a)-p && s < len(b)-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	for s > 0 && !utf8.RuneStart(a[len(a)-s]) {
		s--
	}
	return buffer.Edit{Start: p, End: len(a) - s, Text: bytes.Clone(b[p : len(b)-s])}, true
}

// SaveRecovery writes the buffer of a dirty doc into dir (under EZH_HOME)
// so a crash does not lose unsaved edits, and returns the file written or
// "" when there was nothing to save. The buffer snapshot is immutable, so
// this is safe even after a panic in the middle of an edit.
func (c *Core) SaveRecovery(dir string) (string, error) {
	d := c.doc
	if d == nil || d.buf == nil || !d.Dirty() {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := d.short() + "." + time.Now().Format("20060102-150405") + ".ezh-recover"
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := d.buf.Snapshot().WriteTo(f); err != nil {
		f.Close()
		return "", err
	}
	return f.Name(), f.Close()
}
