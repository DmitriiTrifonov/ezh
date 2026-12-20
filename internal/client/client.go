// Package client is the TUI client: it paints frames and forwards input
// (tcell). Attach is the thin client of a session server: it sends input and
// paints the cell diffs the server pushes. Run drives a core in-process and
// stays for tests and local experiments.
package client

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"time"
	"unicode"

	"github.com/gdamore/tcell/v2"

	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// Options configure the terminal.
type Options struct {
	Mouse bool
	Keys  string // keymap to request from the session, "" to keep its own
	Agent string // detach when this agent exits (ezh agent run)
	// Done, when non-nil and closed, detaches this client without touching
	// the session. `ezh mergetool` closes it once the conflict is gone.
	Done <-chan struct{}
}

// debounce coalesces the bursts of events one save produces (write,
// chmod, rename) into one reload.
const debounce = 40 * time.Millisecond

// Run drives c in the terminal until it quits. The terminal is restored
// even when the core panics: the panic continues after Fini.
func Run(c *core.Core, opt Options) error {
	scr, err := tcell.NewScreen()
	if err != nil {
		return err
	}
	return run(scr, c, opt)
}

func run(scr tcell.Screen, c *core.Core, opt Options) error {
	if err := scr.Init(); err != nil {
		return err
	}
	defer scr.Fini()
	t := &term{scr: scr, core: c, mouseOn: opt.Mouse}
	if opt.Mouse {
		scr.EnableMouse(tcell.MouseDragEvents)
	}
	scr.EnablePaste()
	c.Resize(scr.Size())

	events := make(chan tcell.Event, 256)
	quit := make(chan struct{})
	defer close(quit)
	go scr.ChannelEvents(events, quit)

	w, err := newWatcher()
	if err != nil {
		c.Warn("not watching files for changes on disk: " + err.Error())
	}
	defer w.close()
	w.setAll(c.WatchPaths())

	var reload <-chan time.Time
	var timer *time.Timer
	pending := make(map[string]bool)
	for !c.Quit() && !c.Detach() {
		t.paint()
		select {
		case <-opt.Done:
			return nil
		case ev := <-events:
			t.handle(ev)
			for len(events) > 0 && !c.Quit() && !c.Detach() { // a paste or a fast typist: paint once
				t.handle(<-events)
			}
		case ev := <-w.events():
			if path, ok := w.match(ev.Name); ok {
				pending[path] = true
				if timer == nil {
					timer = time.NewTimer(debounce)
				} else {
					timer.Reset(debounce)
				}
				reload = timer.C
			}
		case err := <-w.errors():
			c.Warn("file watcher: " + err.Error())
		case <-reload:
			reload = nil
			for path := range pending {
				c.DiskChangedPath(path)
				delete(pending, path)
			}
		}
		if _, ok := c.TakeAgentRequest(); ok {
			c.Warn(":agent works only in a server session")
		}
		if _, ok := c.TakeLSPRequest(); ok {
			c.Warn("language servers work only in a server session")
		}
		if _, ok := c.TakeTestRequest(); ok {
			c.Warn("running tests works only in a server session")
		}
		if text, ok := c.TakeClipboard(); ok {
			copyToClipboard(scr, text)
		}
		if rawURL, ok := c.TakeOpenURL(); ok {
			openExternalURL(scr, rawURL)
		}
		_ = c.TakeSavedPaths()
		w.setAll(c.WatchPaths())
	}
	if c.Detach() {
		c.ClearDetach()
	}
	return nil
}

type term struct {
	scr     tcell.Screen
	core    *core.Core
	p       painter
	mouse   mouseState
	mouseOn bool // the screen currently captures the mouse
}

// painter owns the screen-side state of a frame. Both the in-process client
// and the remote one use it, so cell diffing, cursor handling and the title
// are shared.
type painter struct {
	g, prev ui.Grid
	full    bool
	cursor  ui.Cursor
	title   string
}

func (t *term) handle(ev tcell.Event) {
	switch ev := ev.(type) {
	case *tcell.EventKey:
		k := keyName(ev)
		switch k {
		case "":
		case "<C-z>":
			t.suspend()
		case "<Paste>":
			t.core.PasteText(readClipboard(t.scr))
		default:
			t.core.Key(k)
		}
	case *tcell.EventMouse:
		if m, ok := t.mouse.translate(ev); ok {
			t.core.Mouse(m)
		}
	case *tcell.EventPaste:
		t.core.Paste(ev.Start())
	case *tcell.EventResize:
		// paint notices the new size and repaints everything; forcing a
		// full repaint here would loop, as some screens answer Sync with a
		// resize event.
		t.core.Resize(t.scr.Size())
	}
}

// suspend hands the terminal back to the shell (Ctrl-Z) until fg.
func (t *term) suspend() {
	if suspend(t.scr) {
		t.p.full = true
	}
}

// suspend returns whether the terminal was resumed.
func suspend(scr tcell.Screen) bool {
	if err := scr.Suspend(); err != nil {
		return false
	}
	_ = syscall.Kill(os.Getpid(), syscall.SIGTSTP)
	_ = scr.Resume()
	return true
}

// paint renders a frame and sends only the cells that changed.
func (t *term) paint() {
	if on := t.core.MouseCapture(); on != t.mouseOn {
		if on {
			t.scr.EnableMouse(tcell.MouseDragEvents)
		} else {
			t.scr.DisableMouse()
		}
		t.mouseOn = on
	}
	cur := t.core.Render(&t.p.g)
	t.p.paint(t.scr, cur, t.core.Title())
}

func (p *painter) paint(scr tcell.Screen, cur ui.Cursor, title string) {
	g := &p.g
	if g.W != p.prev.W || g.H != p.prev.H {
		p.full = true
	}
	if p.full {
		scr.Clear()
	}
	for i, cell := range g.Cells {
		if cell.Ch == 0 || (!p.full && cell == p.prev.Cells[i]) {
			continue // a continuation cell is painted by its wide character
		}
		scr.SetContent(i%g.W, i/g.W, cell.Ch, nil, style(cell.Style))
	}
	if cur.Shape != p.cursor.Shape {
		switch cur.Shape {
		case ui.CursorBar:
			scr.SetCursorStyle(tcell.CursorStyleSteadyBar)
		case ui.CursorBlock:
			scr.SetCursorStyle(tcell.CursorStyleSteadyBlock)
		}
	}
	if cur.Shape == ui.CursorHidden {
		scr.HideCursor()
	} else {
		scr.ShowCursor(cur.X, cur.Y)
	}
	p.cursor = cur
	if title != p.title {
		scr.SetTitle(title)
		p.title = title
	}
	if p.full {
		scr.Sync()
	} else {
		scr.Show()
	}
	p.full = false
	p.prev.Resize(g.W, g.H)
	copy(p.prev.Cells, g.Cells)
}

func (p *painter) repaint(scr tcell.Screen) {
	p.full = true
	p.paint(scr, p.cursor, p.title)
}

func style(s ui.Style) tcell.Style {
	st := tcell.StyleDefault.Foreground(color(s.Fg)).Background(color(s.Bg))
	if s.Attr&ui.Bold != 0 {
		st = st.Bold(true)
	}
	if s.Attr&ui.Dim != 0 {
		st = st.Dim(true)
	}
	if s.Attr&ui.Italic != 0 {
		st = st.Italic(true)
	}
	if s.Attr&ui.Underline != 0 {
		st = st.Underline(true)
	}
	if s.Attr&ui.Reverse != 0 {
		st = st.Reverse(true)
	}
	return st
}

func color(c ui.Color) tcell.Color {
	if c.IsRGB() {
		r, g, b := c.Split()
		return tcell.NewRGBColor(int32(r), int32(g), int32(b))
	}
	if i, ok := c.Index(); ok {
		return tcell.PaletteColor(int(i))
	}
	return tcell.ColorDefault
}

var named = map[tcell.Key]string{
	tcell.KeyEnter: "<CR>", tcell.KeyTab: "<Tab>", tcell.KeyBacktab: "<S-Tab>",
	tcell.KeyBackspace: "<BS>", tcell.KeyBackspace2: "<BS>", tcell.KeyEsc: "<Esc>",
	tcell.KeyDelete: "<Del>", tcell.KeyInsert: "<Insert>",
	tcell.KeyLeft: "<Left>", tcell.KeyRight: "<Right>", tcell.KeyUp: "<Up>", tcell.KeyDown: "<Down>",
	tcell.KeyHome: "<Home>", tcell.KeyEnd: "<End>", tcell.KeyPgUp: "<PgUp>", tcell.KeyPgDn: "<PgDn>",
	tcell.KeyF5: "<F5>", tcell.KeyF9: "<F9>", tcell.KeyF10: "<F10>", tcell.KeyF11: "<F11>",
	tcell.KeyCtrlSpace: "<C-Space>", tcell.KeyF1: "<F1>",
}

// keyName converts a tcell key to the keymaps' notation, "" for keys ezh
// does not use.
func keyName(ev *tcell.EventKey) string {
	if key := platformClipboardKey(ev, runtime.GOOS); key != "" {
		return key
	}
	k, r, mod := ev.Key(), ev.Rune(), ev.Modifiers()
	if mod&tcell.ModShift != 0 {
		switch k {
		case tcell.KeyPgUp:
			return "<S-PgUp>"
		case tcell.KeyPgDn:
			return "<S-PgDn>"
		case tcell.KeyF5:
			return "<S-F5>"
		case tcell.KeyF11:
			return "<S-F11>"
		case tcell.KeyEnter:
			return "<S-CR>"
		}
	}
	if mod&tcell.ModAlt != 0 && k == tcell.KeyEnter {
		return "<A-CR>"
	}
	if n, ok := named[k]; ok {
		return n
	}
	switch {
	case k == tcell.KeyRune && mod&tcell.ModAlt != 0:
		return fmt.Sprintf("<A-%c>", r)
	case k == tcell.KeyRune && mod&tcell.ModCtrl != 0:
		if c, ok := ctrlKey(r); ok {
			return fmt.Sprintf("<C-%c>", c)
		}
		return string(r)
	case k == tcell.KeyRune:
		return string(r)
	case k >= tcell.KeyCtrlA && k <= tcell.KeyCtrlZ:
		return fmt.Sprintf("<C-%c>", 'a'+rune(k-tcell.KeyCtrlA))
	case k >= 1 && k <= 26: // a raw control code
		return fmt.Sprintf("<C-%c>", 'a'+rune(k-1))
	}
	return ""
}

func platformClipboardKey(ev *tcell.EventKey, goos string) string {
	if ev.Key() != tcell.KeyRune {
		return ""
	}
	r := unicode.ToLower(ev.Rune())
	if r != 'c' && r != 'v' {
		return ""
	}
	mod := ev.Modifiers()
	matched := goos == "darwin" && mod&tcell.ModMeta != 0 ||
		goos == "linux" && mod&tcell.ModCtrl != 0 && mod&tcell.ModShift != 0
	if !matched {
		return ""
	}
	if r == 'c' {
		return "<C-c>"
	}
	return "<Paste>"
}

// ctrlKey maps a letter from the current layout to the Latin key in the same
// physical position. Ghostty and other Kitty-protocol terminals send the
// Cyrillic character with ModCtrl instead of a control byte on a Russian
// layout, so Ctrl-q would otherwise reach the agent as Ctrl-й.
func ctrlKey(r rune) (rune, bool) {
	switch {
	case r >= 'a' && r <= 'z':
		return r, true
	case r >= 'A' && r <= 'Z':
		return r - 'A' + 'a', true
	}
	if c, ok := cyrillicKeys[unicode.ToLower(r)]; ok {
		return c, true
	}
	return 0, false
}

// cyrillicKeys is the Russian ЙЦУКЕН layout over the US physical letters.
var cyrillicKeys = map[rune]rune{
	'й': 'q', 'ц': 'w', 'у': 'e', 'к': 'r', 'е': 't', 'н': 'y', 'г': 'u',
	'ш': 'i', 'щ': 'o', 'з': 'p',
	'ф': 'a', 'ы': 's', 'в': 'd', 'а': 'f', 'п': 'g', 'р': 'h', 'о': 'j',
	'л': 'k', 'д': 'l',
	'я': 'z', 'ч': 'x', 'с': 'c', 'м': 'v', 'и': 'b', 'т': 'n', 'ь': 'm',
}

// mouseState turns tcell's button masks into press, drag and release.
type mouseState struct {
	down       bool
	rightDown  bool
	middleDown bool
	x, y       int
}

func (s *mouseState) translate(ev *tcell.EventMouse) (core.Mouse, bool) {
	x, y := ev.Position()
	b := ev.Buttons()
	ctrl := ev.Modifiers()&tcell.ModCtrl != 0
	shift := ev.Modifiers()&tcell.ModShift != 0
	switch {
	case b&tcell.WheelUp != 0:
		return core.Mouse{X: x, Y: y, Action: core.WheelUp, Ctrl: ctrl, Shift: shift}, true
	case b&tcell.WheelDown != 0:
		return core.Mouse{X: x, Y: y, Action: core.WheelDown, Ctrl: ctrl, Shift: shift}, true
	}
	if b&tcell.ButtonMiddle != 0 {
		if !s.middleDown {
			s.middleDown = true
			return core.Mouse{X: x, Y: y, Action: core.Middle, Ctrl: ctrl, Shift: shift}, true
		}
		return core.Mouse{}, false
	}
	s.middleDown = false
	if b&tcell.ButtonSecondary != 0 {
		if !s.rightDown {
			s.rightDown = true
			return core.Mouse{X: x, Y: y, Action: core.Context, Ctrl: ctrl, Shift: shift}, true
		}
		return core.Mouse{}, false
	}
	s.rightDown = false
	held := b&tcell.ButtonPrimary != 0
	var act core.MouseAction
	switch {
	case held && !s.down:
		act = core.Press
	case held && (x != s.x || y != s.y):
		act = core.Drag
	case !held && s.down:
		act = core.Release
	default:
		return core.Mouse{}, false
	}
	s.down, s.x, s.y = held, x, y
	return core.Mouse{X: x, Y: y, Action: act, Ctrl: ctrl, Shift: shift}, true
}
