package core

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/buffer"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

type tabHit struct {
	start, end           int
	index                int
	closeStart, closeEnd int
}

type tabState struct {
	doc         *Doc
	km          vim.Keymap
	top, left   int
	topWrap     int
	preview     bool
	previewTop  int
	previewLink int
	mdCache     markdownCache
	help        bool
	helpKey     string
	scratch     bool
}

func (c *Core) syncTab() {
	if len(c.tabs) == 0 {
		return
	}
	t := c.tabs[c.activeTab]
	t.doc, t.km, t.top, t.left, t.topWrap = c.doc, c.km, c.top, c.left, c.topWrap
	t.preview, t.previewTop, t.previewLink = c.markdownPreview, c.markdownTop, c.markdownFocusLink
}

func (c *Core) loadTab(index int) {
	c.activeTab = index
	t := c.tabs[index]
	c.doc, c.km, c.top, c.left, c.topWrap = t.doc, t.km, t.top, t.left, t.topWrap
	c.markdownPreview, c.markdownTop, c.markdownFocusLink = t.preview, t.previewTop, t.previewLink
	c.freeScrollActive = false
	c.refreshDiagnosticText()
	c.gitDocChanged()
}

func (c *Core) openTab(path string) error {
	d, isNew, err := openDoc(path)
	if err != nil {
		return err
	}
	km, err := vim.New(c.cfg.Keys, d.ed)
	if err != nil {
		return err
	}
	for i, t := range c.tabs {
		if d.Path != "" && t.doc.Path == d.Path {
			c.switchTab(i)
			return nil
		}
	}
	c.syncTab()
	previous := c.activeTab
	c.tabs = append(c.tabs, &tabState{doc: d, km: km})
	index := len(c.tabs) - 1
	if c.splitValid() {
		if previous == c.splitLeft {
			c.splitLeft = index
		} else if previous == c.splitRight {
			c.splitRight = index
		}
	}
	c.loadTab(index)
	d.syncTests(c.testRoot())
	if isNew {
		c.info(fmt.Sprintf("%q [new file]", d.short()))
	}
	c.documentSwitched()
	c.follow()
	return nil
}

func (c *Core) switchTab(index int) {
	if index < 0 || index >= len(c.tabs) || index == c.activeTab {
		return
	}
	c.syncTab()
	if c.splitValid() {
		if index != c.splitOther(c.activeTab) {
			if c.activeTab == c.splitLeft {
				c.splitLeft = index
			} else {
				c.splitRight = index
			}
		}
	}
	c.loadTab(index)
	c.documentSwitched()
	c.follow()
}

func (c *Core) nextTab(delta int) {
	if len(c.tabs) < 2 {
		return
	}
	index := (c.activeTab + delta) % len(c.tabs)
	if index < 0 {
		index += len(c.tabs)
	}
	c.switchTab(index)
}

func (c *Core) closeTab(bang bool) {
	c.closeTabIndex(c.activeTab, bang)
}

// closeTabIndex closes one tab by index. A dirty buffer refuses unless bang is
// set, so a stray click cannot lose edits; a file deleted on disk with no
// user edits is the exception and closes right away.
func (c *Core) closeTabIndex(index int, bang bool) {
	if index < 0 || index >= len(c.tabs) {
		return
	}
	if c.tabs[index].doc.Dirty() && !bang && !c.tabs[index].doc.deletable() {
		c.fail("unsaved changes: :w saves, :tabclose! discards them")
		return
	}
	if len(c.tabs) == 1 {
		c.quit = true
		return
	}
	c.syncTab()
	c.split = false
	c.tabs = append(c.tabs[:index], c.tabs[index+1:]...)
	if index < c.activeTab {
		c.activeTab--
	}
	if c.activeTab >= len(c.tabs) {
		c.activeTab = len(c.tabs) - 1
	}
	c.loadTab(c.activeTab)
	c.documentSwitched()
	c.follow()
}

func (c *Core) tabName(index int) string {
	if index < 0 || index >= len(c.tabs) {
		return ""
	}
	d := c.tabs[index].doc
	name := d.short()
	if d.Dirty() {
		name += " [+]"
	}
	return name
}

// Buffers lists every open document in tab order.
func (c *Core) Buffers() []BufferInfo {
	c.syncTab()
	out := make([]BufferInfo, 0, len(c.tabs))
	seen := make(map[*Doc]bool, len(c.tabs))
	for _, t := range c.tabs {
		if !seen[t.doc] {
			out = append(out, bufferInfo(t.doc))
			seen[t.doc] = true
		}
	}
	return out
}

func bufferInfo(d *Doc) BufferInfo {
	return BufferInfo{Path: d.Path, Name: d.Name, Dirty: d.Dirty(), Version: d.buf.Version()}
}

func (c *Core) buffer(path string) (*tabState, error) {
	c.syncTab()
	if path == "" {
		return c.tabs[c.activeTab], nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	for _, t := range c.tabs {
		if t.doc.Path == abs {
			return t, nil
		}
	}
	return nil, fmt.Errorf("no buffer %q", path)
}

// BufferTexts returns the text of every document in Buffers order.
func (c *Core) BufferTexts() []string {
	c.syncTab()
	out := make([]string, 0, len(c.tabs))
	seen := make(map[*Doc]bool, len(c.tabs))
	for _, t := range c.tabs {
		if seen[t.doc] {
			continue
		}
		seen[t.doc] = true
		out = append(out, t.doc.ed.Text().String())
	}
	return out
}

// BufferTextPath returns a document without changing the active tab.
func (c *Core) BufferTextPath(path string) (BufferInfo, string, error) {
	t, err := c.buffer(path)
	if err != nil {
		return BufferInfo{}, "", err
	}
	return bufferInfo(t.doc), t.doc.ed.Text().String(), nil
}

// EditAtPath applies a versioned edit to any open document.
func (c *Core) EditAtPath(path string, version uint64, start, end int, text string, author buffer.Author) (BufferInfo, error) {
	t, err := c.buffer(path)
	if err != nil {
		return BufferInfo{}, err
	}
	d := t.doc
	if have := d.buf.Version(); version != have {
		return bufferInfo(d), fmt.Errorf("%w: have %d, edit based on %d", buffer.ErrStale, have, version)
	}
	if start < 0 || start > end || end > d.buf.Len() {
		return bufferInfo(d), fmt.Errorf("%w: edit [%d,%d) in document of %d bytes", buffer.ErrRange, start, end, d.buf.Len())
	}
	if err := d.ed.ApplyExternal(author, buffer.Edit{Start: start, End: end, Text: []byte(text)}); err != nil {
		return bufferInfo(d), err
	}
	if t.km.Mode() != vim.Insert {
		d.ed.ClampNormal()
	}
	d.syncSyntax()
	if d == c.doc {
		c.follow()
	}
	return bufferInfo(d), nil
}

// SaveBufferPath writes any open document without switching tabs.
func (c *Core) SaveBufferPath(path string) (BufferInfo, int64, error) {
	t, err := c.buffer(path)
	if err != nil {
		return BufferInfo{}, 0, err
	}
	d := t.doc
	if d.Path == "" {
		return bufferInfo(d), 0, fmt.Errorf("no file name")
	}
	if d.conflict {
		return bufferInfo(d), 0, fmt.Errorf("%q changed on disk since it was loaded: resolve the conflict first", d.short())
	}
	n, err := d.save()
	if err != nil {
		return bufferInfo(d), 0, err
	}
	c.savedPaths = append(c.savedPaths, d.Path)
	c.gitDocChanged()
	c.info(fmt.Sprintf("%q %dL, %dB written", d.short(), d.buf.Snapshot().LineCount(), n))
	return bufferInfo(d), n, nil
}

// WatchPaths returns all files whose external changes the session watches.
func (c *Core) WatchPaths() []string {
	c.syncTab()
	paths := make([]string, 0, len(c.tabs))
	seen := make(map[string]bool, len(c.tabs))
	for _, t := range c.tabs {
		if t.doc.Path != "" && !seen[t.doc.Path] {
			paths = append(paths, t.doc.Path)
			seen[t.doc.Path] = true
		}
	}
	return paths
}

func (c *Core) anyDirty() bool {
	c.syncTab()
	for _, t := range c.tabs {
		if t.doc.Dirty() {
			return true
		}
	}
	return false
}

// BufferVersion identifies one open document at one version.
type BufferVersion struct {
	Path    string
	Version uint64
}

// BufferVersions lists every open document's path and version. The server
// uses it to find buffers that changed since the language servers last saw
// them; it copies no text.
func (c *Core) BufferVersions() []BufferVersion {
	c.syncTab()
	out := make([]BufferVersion, 0, len(c.tabs))
	seen := make(map[string]bool, len(c.tabs))
	for _, t := range c.tabs {
		p := t.doc.Path
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, BufferVersion{Path: p, Version: t.doc.buf.Version()})
	}
	return out
}

// TakeSavedPaths returns buffers written since the last call and clears the
// list. The server forwards them to language servers as didSave.
func (c *Core) TakeSavedPaths() []string {
	if len(c.savedPaths) == 0 {
		return nil
	}
	out := c.savedPaths
	c.savedPaths = nil
	return out
}

// BufferSummary is the :buffers message.
func (c *Core) BufferSummary() string {
	c.syncTab()
	var b strings.Builder
	for i, t := range c.tabs {
		if i > 0 {
			b.WriteString(" · ")
		}
		if i == c.activeTab {
			b.WriteByte('%')
		}
		fmt.Fprintf(&b, "%d:%s", i+1, t.doc.short())
		if t.doc.Dirty() {
			b.WriteString(" [+]")
		}
	}
	return b.String()
}

func (c *Core) tabRows() int {
	if len(c.tabs) > 1 {
		return 1
	}
	return 0
}

func (c *Core) renderTabs(g *ui.Grid) {
	if c.tabRows() == 0 {
		return
	}
	c.syncTab()
	c.tabHits = c.tabHits[:0]
	g.Fill(0, 0, g.W, 1, ' ', c.theme.StatusDim)
	c.ensureActiveTab(g.W)
	x := 0
	for i := c.tabTop; i < len(c.tabs); i++ {
		if x >= g.W {
			break
		}
		t := c.tabs[i]
		start := x
		st := c.theme.StatusDim
		if i == c.activeTab {
			st = c.theme.ModeNormal
		}
		x = g.Text(x, 0, g.W, " ", st)
		c.num = strconv.AppendInt(c.num[:0], int64(i+1), 10)
		for _, b := range c.num {
			x++
			g.Set(x-1, 0, rune(b), st)
		}
		x = g.Text(x, 0, g.W, ":", st)
		x = g.Text(x, 0, g.W, t.doc.short(), st)
		if t.doc.Dirty() {
			x = g.Text(x, 0, g.W, " [+]", st)
		}
		x = g.Text(x, 0, g.W, " ", st)
		closeStart := x
		x = g.Text(x, 0, g.W, "×", st)
		closeEnd := x
		x = g.Text(x, 0, g.W, " ", st)
		c.tabHits = append(c.tabHits, tabHit{start: start, end: x, index: i, closeStart: closeStart, closeEnd: closeEnd})
	}
}

// digits is the decimal width of n, computed without formatting.
func digits(n int) int {
	d := 1
	for n >= 10 {
		n /= 10
		d++
	}
	return d
}

// tabLabelWidth is the number of cells one tab occupies; it matches renderTabs.
func (c *Core) tabLabelWidth(i int) int {
	t := c.tabs[i]
	w := 1 + digits(i+1) + 1 // " ", number, ":"
	w += ui.TextWidth(t.doc.short())
	if t.doc.Dirty() {
		w += 4 // " [+]"
	}
	w += 3 // " ", "×", " "
	return w
}

// ensureActiveTab scrolls the strip so the active tab stays visible.
func (c *Core) ensureActiveTab(width int) {
	if c.tabTop < 0 {
		c.tabTop = 0
	}
	if c.tabTop >= len(c.tabs) {
		c.tabTop = max(len(c.tabs)-1, 0)
	}
	if c.activeTab < c.tabTop {
		c.tabTop = c.activeTab
		return
	}
	for {
		x := 0
		for i := c.tabTop; i <= c.activeTab && i < len(c.tabs); i++ {
			x += c.tabLabelWidth(i)
		}
		if x > width && c.tabTop < c.activeTab {
			c.tabTop++
			continue
		}
		break
	}
	for c.tabTop > 0 {
		x := 0
		for i := c.tabTop - 1; i <= c.activeTab; i++ {
			x += c.tabLabelWidth(i)
		}
		if x > width {
			break
		}
		c.tabTop--
	}
}

func (c *Core) tabAt(x, y int) (int, bool) {
	if y != 0 || c.tabRows() == 0 {
		return 0, false
	}
	for _, hit := range c.tabHits {
		if x >= hit.start && x < hit.end {
			return hit.index, true
		}
	}
	return 0, false
}

// tabCloseAt reports the tab whose × button is at the given editor cell.
func (c *Core) tabCloseAt(x, y int) (int, bool) {
	if y != 0 || c.tabRows() == 0 {
		return 0, false
	}
	for _, hit := range c.tabHits {
		if hit.closeEnd > hit.closeStart && x >= hit.closeStart && x < hit.closeEnd {
			return hit.index, true
		}
	}
	return 0, false
}
