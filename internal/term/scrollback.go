package term

import (
	"bufio"
	"unicode"
	"unicode/utf8"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
	"github.com/hinshun/vt10x"
)

const maxScrollbackLines = 2000

type screenLine []ui.Cell

type terminalParseMode uint8

const (
	terminalParseNormal terminalParseMode = iota
	terminalParseEscape
	terminalParseCSI
)

func (p *Process) parseAvailable(r *bufio.Reader) error {
	for {
		ch, size, err := r.ReadRune()
		if err != nil {
			return err
		}
		if ch == unicode.ReplacementChar && size == 1 {
			return nil
		}
		p.writeOutputRune(ch)
		n := r.Buffered()
		if n == 0 || n < 4 && !fullRuneBuffered(r) {
			return nil
		}
	}
}

func fullRuneBuffered(r *bufio.Reader) bool {
	n := r.Buffered()
	buf, err := r.Peek(n)
	return err == nil && utf8.FullRune(buf)
}

func (p *Process) writeOutputRune(ch rune) {
	mode := p.parseMode
	p.advanceParseMode(ch)

	p.viewMu.Lock()
	defer p.viewMu.Unlock()

	p.vt.Lock()
	w, h := p.vt.Size()
	cur := p.vt.Cursor()
	candidate := p.scrollCandidate(mode, ch, cur, w, h)
	var before []ui.Cell
	if candidate {
		before = p.copyScreenLocked(w, h)
	}
	p.vt.Unlock()

	var data [utf8.UTFMax]byte
	n := utf8.EncodeRune(data[:], ch)
	_, _ = p.vt.Write(data[:n])
	if before == nil {
		return
	}

	p.vt.Lock()
	defer p.vt.Unlock()
	newWidth, newHeight := p.vt.Size()
	if newWidth != w || newHeight != h || p.vt.Mode()&vt10x.ModeAltScreen != 0 {
		return
	}
	after := p.copyScreenLocked(w, h)
	limit := 1
	if mode == terminalParseCSI && ch == 'S' {
		limit = h - 1
	}
	if scrolled := scrolledRows(before, after, w, h, limit); scrolled > 0 {
		p.appendHistory(before, w, scrolled)
	}
}

func (p *Process) scrollCandidate(mode terminalParseMode, ch rune, cur vt10x.Cursor, w, h int) bool {
	if p.vt.Mode()&vt10x.ModeAltScreen != 0 || w == 0 || h == 0 {
		return false
	}
	switch mode {
	case terminalParseNormal:
		if ch == '\n' || ch == '\v' || ch == '\f' {
			return cur.Y == h-1
		}
		return ch >= 0x20 && ch != 0x7f && cur.Y == h-1 && cur.X == w-1 && p.vt.Mode()&vt10x.ModeWrap != 0
	case terminalParseEscape:
		return (ch == 'D' || ch == 'E') && cur.Y == h-1
	case terminalParseCSI:
		return ch == 'S'
	}
	return false
}

func (p *Process) advanceParseMode(ch rune) {
	switch p.parseMode {
	case terminalParseNormal:
		if ch == 0x1b {
			p.parseMode = terminalParseEscape
		}
	case terminalParseEscape:
		if ch == '[' {
			p.parseMode = terminalParseCSI
		} else {
			p.parseMode = terminalParseNormal
		}
	case terminalParseCSI:
		if ch >= 0x40 && ch <= 0x7e {
			p.parseMode = terminalParseNormal
		}
	}
}

func scrolledRows(before, after []ui.Cell, w, h, limit int) int {
	for n := 1; n <= limit && n < h; n++ {
		match := true
		for y := 0; y < h-n && match; y++ {
			for x := 0; x < w; x++ {
				if before[(y+n)*w+x] != after[y*w+x] {
					match = false
					break
				}
			}
		}
		if match {
			return n
		}
	}
	return 0
}

func (p *Process) appendHistory(screen []ui.Cell, width, rows int) {
	for row := 0; row < rows; row++ {
		line := append(screenLine(nil), screen[row*width:(row+1)*width]...)
		if len(p.history) < maxScrollbackLines {
			p.history = append(p.history, line)
			continue
		}
		p.history[p.historyStart] = line
		p.historyStart = (p.historyStart + 1) % len(p.history)
	}
}

// captureShrinkHistoryLocked appends the rows that vt10x drops when the
// screen shrinks (the rows above the new viewport, mirrored by its internal
// slide) to the scrollback ring, so resizing a panel never loses output that
// already scrolled past the top. The caller must hold viewMu and vt.Lock;
// newH is the height the screen is about to get.
func (p *Process) captureShrinkHistoryLocked(newH int) {
	if newH <= 0 || p.vt.Mode()&vt10x.ModeAltScreen != 0 {
		return
	}
	w, h := p.vt.Size()
	if w == 0 || h == 0 || newH >= h {
		return
	}
	slide := p.vt.Cursor().Y - newH + 1
	if slide <= 0 {
		return
	}
	if slide > h {
		slide = h
	}
	screen := make([]ui.Cell, 0, slide*w)
	for y := 0; y < slide; y++ {
		for x := 0; x < w; x++ {
			screen = append(screen, snapshotCell(p.vt.Cell(x, y)))
		}
	}
	p.appendHistory(screen, w, slide)
}

func (p *Process) historyRowsLocked() int {
	return len(p.history)
}

func (p *Process) historyLineLocked(row int) screenLine {
	if len(p.history) < maxScrollbackLines {
		return p.history[row]
	}
	return p.history[(p.historyStart+row)%len(p.history)]
}

func (p *Process) copyScreenLocked(w, h int) []ui.Cell {
	cells := make([]ui.Cell, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			cells[y*w+x] = snapshotCell(p.vt.Cell(x, y))
		}
	}
	return cells
}

func snapshotCell(g vt10x.Glyph) ui.Cell {
	ch := g.Char
	if ch == 0 {
		ch = ' '
	}
	st := ui.Style{Fg: color(g.FG), Bg: color(g.BG)}
	const (
		reverse   = 1 << 0
		underline = 1 << 1
		bold      = 1 << 2
		italic    = 1 << 4
	)
	if g.Mode&reverse != 0 {
		st.Attr |= ui.Reverse
	}
	if g.Mode&underline != 0 {
		st.Attr |= ui.Underline
	}
	if g.Mode&bold != 0 {
		st.Attr |= ui.Bold
	}
	if g.Mode&italic != 0 {
		st.Attr |= ui.Italic
	}
	return ui.Cell{Ch: ch, Style: st}
}

// SnapshotAt returns an immutable viewport. A negative top selects the live
// screen; a non-negative top selects a row in the retained scrollback.
func (p *Process) SnapshotAt(top int) Frame {
	p.viewMu.Lock()
	defer p.viewMu.Unlock()
	p.vt.Lock()
	defer p.vt.Unlock()

	w, h := p.vt.Size()
	history := p.historyRowsLocked()
	mode := p.vt.Mode()
	f := Frame{
		Width:       w,
		Height:      h,
		HistoryRows: history,
		Cells:       make([]ui.Cell, w*h),
		Mouse:       mode&vt10x.ModeMouseMask != 0,
		MouseMotion: mode&(vt10x.ModeMouseMotion|vt10x.ModeMouseMany) != 0,
		MouseSGR:    mode&vt10x.ModeMouseSgr != 0,
	}
	if top < 0 || top >= history {
		copy(f.Cells, p.copyScreenLocked(w, h))
		cur := p.vt.Cursor()
		f.CursorX, f.CursorY, f.CursorVisible = cur.X, cur.Y, p.vt.CursorVisible()
		return f
	}

	f.Scrolled = true
	f.ScrollTop = top
	for i := range f.Cells {
		f.Cells[i].Ch = ' '
	}
	for y := 0; y < h; y++ {
		row := top + y
		if row < history {
			line := p.historyLineLocked(row)
			copy(f.Cells[y*w:(y+1)*w], line)
			continue
		}
		screenRow := row - history
		if screenRow >= h {
			break
		}
		for x := 0; x < w; x++ {
			f.Cells[y*w+x] = snapshotCell(p.vt.Cell(x, screenRow))
		}
	}
	return f
}
