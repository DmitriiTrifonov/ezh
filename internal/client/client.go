// Package client is the TUI client: it paints frames and forwards input
// (tcell). In M0 it drives the core in-process; in M1 the same loop talks to
// a session server and paints cell diffs (docs/ARCHITECTURE.md, section 3).
package client

import (
	"fmt"
	"os"
	"syscall"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// Options configure the terminal.
type Options struct {
	Mouse bool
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
	t := &term{scr: scr, core: c, full: true}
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
	w.set(c.WatchPath())

	var reload <-chan time.Time
	var timer *time.Timer
	for !c.Quit() {
		t.paint()
		select {
		case ev := <-events:
			t.handle(ev)
			for len(events) > 0 && !c.Quit() { // a paste or a fast typist: paint once
				t.handle(<-events)
			}
		case ev := <-w.events():
			if w.matches(ev.Name) {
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
			c.DiskChanged()
		}
		w.set(c.WatchPath()) // :e may have opened another file
	}
	return nil
}

type term struct {
	scr     tcell.Screen
	core    *core.Core
	g, prev ui.Grid
	full    bool
	cursor  ui.CursorShape
	title   string
	mouse   mouseState
}

func (t *term) handle(ev tcell.Event) {
	switch ev := ev.(type) {
	case *tcell.EventKey:
		k := keyName(ev)
		switch k {
		case "":
		case "<C-z>":
			t.suspend()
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
	if err := t.scr.Suspend(); err != nil {
		return
	}
	_ = syscall.Kill(os.Getpid(), syscall.SIGTSTP)
	_ = t.scr.Resume()
	t.full = true
}

// paint renders a frame and sends only the cells that changed.
func (t *term) paint() {
	cur := t.core.Render(&t.g)
	g := &t.g
	if g.W != t.prev.W || g.H != t.prev.H {
		t.full = true
	}
	if t.full {
		t.scr.Clear()
	}
	for i, cell := range g.Cells {
		if cell.Ch == 0 || (!t.full && cell == t.prev.Cells[i]) {
			continue // a continuation cell is painted by its wide character
		}
		t.scr.SetContent(i%g.W, i/g.W, cell.Ch, nil, style(cell.Style))
	}
	if cur.Shape != t.cursor {
		switch cur.Shape {
		case ui.CursorBar:
			t.scr.SetCursorStyle(tcell.CursorStyleSteadyBar)
		case ui.CursorBlock:
			t.scr.SetCursorStyle(tcell.CursorStyleSteadyBlock)
		}
		t.cursor = cur.Shape
	}
	if cur.Shape == ui.CursorHidden {
		t.scr.HideCursor()
	} else {
		t.scr.ShowCursor(cur.X, cur.Y)
	}
	if title := t.core.Title(); title != t.title {
		t.scr.SetTitle(title)
		t.title = title
	}
	if t.full {
		t.scr.Sync()
	} else {
		t.scr.Show()
	}
	t.full = false
	t.prev.Resize(g.W, g.H)
	copy(t.prev.Cells, g.Cells)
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
}

// keyName converts a tcell key to the keymaps' notation, "" for keys ezh
// does not use.
func keyName(ev *tcell.EventKey) string {
	k, r, mod := ev.Key(), ev.Rune(), ev.Modifiers()
	if n, ok := named[k]; ok {
		return n
	}
	switch {
	case k == tcell.KeyRune && mod&tcell.ModAlt != 0:
		return fmt.Sprintf("<A-%c>", r)
	case k == tcell.KeyRune && mod&tcell.ModCtrl != 0 && r >= 'a' && r <= 'z':
		return fmt.Sprintf("<C-%c>", r)
	case k == tcell.KeyRune:
		return string(r)
	case k >= tcell.KeyCtrlA && k <= tcell.KeyCtrlZ:
		return fmt.Sprintf("<C-%c>", 'a'+rune(k-tcell.KeyCtrlA))
	case k >= 1 && k <= 26: // a raw control code
		return fmt.Sprintf("<C-%c>", 'a'+rune(k-1))
	}
	return ""
}

// mouseState turns tcell's button masks into press, drag and release.
type mouseState struct {
	down bool
	x, y int
}

func (s *mouseState) translate(ev *tcell.EventMouse) (core.Mouse, bool) {
	x, y := ev.Position()
	b := ev.Buttons()
	switch {
	case b&tcell.WheelUp != 0:
		return core.Mouse{X: x, Y: y, Action: core.WheelUp}, true
	case b&tcell.WheelDown != 0:
		return core.Mouse{X: x, Y: y, Action: core.WheelDown}, true
	}
	held := b&tcell.Button1 != 0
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
	return core.Mouse{X: x, Y: y, Action: act}, true
}
