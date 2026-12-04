package core

import (
	"fmt"

	"github.com/DmitriiTrifonov/ezh/internal/buffer"
	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

// AuthorAgent marks edits that came through the Core API (an agent or a
// process plugin) rather than the keyboard or the disk.
const AuthorAgent buffer.Author = 3

// AuthorPlugin marks edits made by a Lua plugin through ezh.edit.
const AuthorPlugin buffer.Author = 4

// BufferInfo describes an open document for the Core API.
type BufferInfo struct {
	Path    string
	Name    string
	Dirty   bool
	Version uint64
}

// TabWidth is the configured display width of a tab.
func (c *Core) TabWidth() int { return c.cfg.TabWidth }

// BufferInfo returns the active document's identity and version.
func (c *Core) BufferInfo() BufferInfo { return bufferInfo(c.doc) }

// BufferText returns the active buffer text and the version it belongs to.
func (c *Core) BufferText() (string, uint64) {
	return c.text().String(), c.doc.buf.Version()
}

// EditAt applies one versioned edit on behalf of author. It fails with
// buffer.ErrStale when the caller read an older version, so an agent never
// overwrites an edit it has not seen (docs/ARCHITECTURE.md, section 4.3).
func (c *Core) EditAt(version uint64, start, end int, text string, author buffer.Author) (uint64, error) {
	info, err := c.EditAtPath("", version, start, end, text, author)
	return info.Version, err
}

// SaveBuffer writes the active document to disk. Unlike :w it never writes
// when the file changed on disk and the buffer has unsaved edits; the caller
// has to resolve the conflict first.
func (c *Core) SaveBuffer() (int64, error) {
	_, n, err := c.SaveBufferPath("")
	return n, err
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

// RevealPath opens path when needed, selects its tab and reveals the position.
func (c *Core) RevealPath(path string, line, col int) error {
	if path != "" {
		t, err := c.buffer(path)
		if err != nil {
			if err := c.openTab(path); err != nil {
				return err
			}
		} else {
			for i, candidate := range c.tabs {
				if candidate == t {
					c.switchTab(i)
					break
				}
			}
		}
	}
	return c.Reveal(line, col)
}

// Open opens a file in a new tab, or selects its existing tab.
func (c *Core) Open(path string) error { return c.openTab(path) }

// Keys returns the active keymap name ("vim" or "select").
func (c *Core) Keys() string { return c.km.Name() }

// SetKeys switches the keymap used by every editor tab.
func (c *Core) SetKeys(name string) error {
	c.syncTab()
	kms := make([]vim.Keymap, len(c.tabs))
	for i, t := range c.tabs {
		km, err := vim.New(name, t.doc.ed)
		if err != nil {
			return err
		}
		kms[i] = km
	}
	for i, t := range c.tabs {
		t.km = kms[i]
		t.doc.ed.ClampNormal()
	}
	c.cfg.Keys = name
	c.loadTab(c.activeTab)
	c.info("keys = " + name)
	return nil
}

// Detach reports that the current client asked to detach (:detach or Ctrl-q
// d). The server sends that client away and clears the flag; the session
// keeps running.
func (c *Core) Detach() bool { return c.detach }

// ClearDetach resets the detach request after it has been handled.
func (c *Core) ClearDetach() { c.detach = false }
