package core

import (
	"errors"
	"fmt"

	"github.com/DmitriiTrifonov/ezh/internal/buffer"
	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

// AuthorAgent marks edits that came through the Core API (an agent or a
// process plugin) rather than the keyboard or the disk.
const AuthorAgent buffer.Author = 3

// BufferInfo describes the open document for the Core API.
type BufferInfo struct {
	Path    string
	Name    string
	Dirty   bool
	Version uint64
}

// BufferInfo returns the open document's identity and version.
func (c *Core) BufferInfo() BufferInfo {
	d := c.doc
	return BufferInfo{Path: d.Path, Name: d.Name, Dirty: d.Dirty(), Version: d.buf.Version()}
}

// BufferText returns the buffer text and the version it belongs to.
func (c *Core) BufferText() (string, uint64) {
	return c.text().String(), c.doc.buf.Version()
}

// EditAt applies one versioned edit on behalf of author. It fails with
// buffer.ErrStale when the caller read an older version, so an agent never
// overwrites an edit it has not seen (docs/ARCHITECTURE.md, section 4.3).
func (c *Core) EditAt(version uint64, start, end int, text string, author buffer.Author) (uint64, error) {
	d := c.doc
	if have := d.buf.Version(); version != have {
		return have, fmt.Errorf("%w: have %d, edit based on %d", buffer.ErrStale, have, version)
	}
	if start < 0 || start > end || end > d.buf.Len() {
		return version, fmt.Errorf("%w: edit [%d,%d) in document of %d bytes", buffer.ErrRange, start, end, d.buf.Len())
	}
	if err := d.ed.ApplyExternal(author, buffer.Edit{Start: start, End: end, Text: []byte(text)}); err != nil {
		return d.buf.Version(), err
	}
	if c.km.Mode() != vim.Insert {
		d.ed.ClampNormal()
	}
	c.follow()
	return d.buf.Version(), nil
}

// SaveBuffer writes the open document to disk. Unlike :w it never writes
// when the file changed on disk and the buffer has unsaved edits; the caller
// has to resolve the conflict first.
func (c *Core) SaveBuffer() (int64, error) {
	d := c.doc
	if d.Path == "" {
		return 0, errors.New("no file name")
	}
	if d.conflict {
		return 0, fmt.Errorf("%q changed on disk since it was loaded: resolve the conflict first", d.short())
	}
	n, err := d.save()
	if err != nil {
		return 0, err
	}
	c.info(fmt.Sprintf("%q %dL, %dB written", d.short(), d.buf.Snapshot().LineCount(), n))
	return n, nil
}

// Reveal puts the cursor at the 1-based line and column and scrolls it into
// view. Columns past the end of the line land on the line end.
func (c *Core) Reveal(line, col int) error {
	s := c.text()
	lines := edit.LastLine(s) + 1
	if line < 1 || line > lines {
		return fmt.Errorf("line %d is outside the file (1..%d)", line, lines)
	}
	off := edit.AtColumn(s, line-1, max(col-1, 0))
	if c.km.Mode() != vim.Insert {
		off = edit.ClampNormal(s, off)
	}
	c.doc.ed.SetSels([]edit.Range{edit.Cursor(off)})
	c.follow()
	return nil
}

// Keys returns the active keymap name ("vim" or "select").
func (c *Core) Keys() string { return c.km.Name() }

// SetKeys switches the session's keymap.
func (c *Core) SetKeys(name string) error {
	km, err := vim.New(name, c.doc.ed)
	if err != nil {
		return err
	}
	c.doc.ed.ClampNormal()
	c.km, c.cfg.Keys = km, name
	c.info("keys = " + name)
	return nil
}

// Detach reports that the current client asked to detach (:detach or Ctrl-q
// d). The server sends that client away and clears the flag; the session
// keeps running.
func (c *Core) Detach() bool { return c.detach }

// ClearDetach resets the detach request after it has been handled.
func (c *Core) ClearDetach() { c.detach = false }
