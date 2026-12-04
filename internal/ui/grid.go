// Package ui implements widgets, layout, the cell buffer and frame diffing.
//
// The core draws every frame into a Grid. The grid knows nothing about
// terminals: the server turns it into cell diffs for attached clients, and
// the client paints those diffs with tcell (docs/ARCHITECTURE.md, section 3).
package ui

import (
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

// Color is 0 for the terminal default, 1..256 for palette index c-1, or an
// RGB value with the RGB flag set.
type Color uint32

const rgbFlag = 1 << 24

// Default is the terminal's own foreground or background.
const Default Color = 0

// Palette returns palette color i (0..255).
func Palette(i uint8) Color { return Color(i) + 1 }

// RGB returns a true-color value.
func RGB(r, g, b uint8) Color { return rgbFlag | Color(r)<<16 | Color(g)<<8 | Color(b) }

// IsRGB reports a true-color value; Split returns its parts.
func (c Color) IsRGB() bool { return c&rgbFlag != 0 }

// Split returns the red, green and blue parts of an RGB color.
func (c Color) Split() (r, g, b uint8) { return uint8(c >> 16), uint8(c >> 8), uint8(c) }

// Index returns the palette index of a palette color.
func (c Color) Index() (uint8, bool) {
	if c == Default || c.IsRGB() {
		return 0, false
	}
	return uint8(c - 1), true
}

// Attr is a set of text attributes.
type Attr uint8

const (
	Bold Attr = 1 << iota
	Dim
	Italic
	Underline
	Reverse
)

// Style is how a cell is painted.
type Style struct {
	Fg, Bg Color
	Attr   Attr
}

// Cell is one terminal cell. A wide character occupies its cell and a
// following continuation cell with Ch == 0.
type Cell struct {
	Ch    rune
	Style Style
}

// Grid is a frame: a W×H matrix of cells.
type Grid struct {
	W, H  int
	Cells []Cell
}

// Resize sets the size, reusing the cell storage when it is large enough.
func (g *Grid) Resize(w, h int) {
	w, h = max(w, 0), max(h, 0)
	g.W, g.H = w, h
	if cap(g.Cells) < w*h {
		g.Cells = make([]Cell, w*h)
	}
	g.Cells = g.Cells[:w*h]
}

// Blit copies src into g at offset x, y, clipping at the destination edges.
func (g *Grid) Blit(src *Grid, x, y int) {
	for sy := 0; sy < src.H; sy++ {
		dy := y + sy
		if dy < 0 || dy >= g.H {
			continue
		}
		for sx := 0; sx < src.W; sx++ {
			dx := x + sx
			if dx >= 0 && dx < g.W {
				g.Cells[dy*g.W+dx] = src.Cells[sy*src.W+sx]
			}
		}
	}
}

// At returns the cell at x, y.
func (g *Grid) At(x, y int) Cell { return g.Cells[y*g.W+x] }

// Set paints one cell; out-of-range coordinates are ignored.
func (g *Grid) Set(x, y int, ch rune, st Style) {
	if x >= 0 && y >= 0 && x < g.W && y < g.H {
		g.Cells[y*g.W+x] = Cell{ch, st}
	}
}

// Fill paints a rectangle with ch.
func (g *Grid) Fill(x, y, w, h int, ch rune, st Style) {
	for yy := max(y, 0); yy < min(y+h, g.H); yy++ {
		for xx := max(x, 0); xx < min(x+w, g.W); xx++ {
			g.Cells[yy*g.W+xx] = Cell{ch, st}
		}
	}
}

// Text paints s from x on row y, clipped at limit (exclusive), and returns
// the column after the last cell painted. Wide characters that do not fit
// are not painted.
func (g *Grid) Text(x, y, limit int, s string, st Style) int {
	limit = min(limit, g.W)
	for _, r := range s {
		w := RuneWidth(r)
		if x+w > limit {
			break
		}
		g.Set(x, y, r, st)
		for i := 1; i < w; i++ {
			g.Set(x+i, y, 0, st)
		}
		x += w
	}
	return x
}

// SetRune paints one rune like Text and returns the next display column.
func (g *Grid) SetRune(x, y, limit int, r rune, st Style) int {
	w := RuneWidth(r)
	if x+w > min(limit, g.W) {
		return x
	}
	g.Set(x, y, r, st)
	for i := 1; i < w; i++ {
		g.Set(x+i, y, 0, st)
	}
	return x + w
}

// RuneWidth is the number of cells r takes: 0 for combining marks, 2 for
// wide (East Asian, emoji) characters.
func RuneWidth(r rune) int { return runewidth.RuneWidth(r) }

// TextWidth is the number of cells s takes.
func TextWidth(s string) int {
	n := 0
	for _, r := range s {
		n += RuneWidth(r)
	}
	return n
}

// Glyph describes how one rune of buffer text is shown at display column
// col: the characters to paint and the cells they take. Tabs expand to the
// next multiple of tab, control characters show as ^X, invalid bytes as �.
// It is the single source of truth for both rendering and mouse hit-testing.
func Glyph(r rune, col, tab int) (show [2]rune, width int) {
	switch {
	case r == '\t':
		return [2]rune{' ', 0}, tab - col%tab
	case r == utf8.RuneError:
		return [2]rune{'�', 0}, 1
	case r < 0x20 || r == 0x7f:
		return [2]rune{'^', r ^ 0x40}, 2
	}
	w := RuneWidth(r)
	if w == 0 { // combining mark alone: show it on a cell of its own
		w = 1
	}
	return [2]rune{r, 0}, w
}
