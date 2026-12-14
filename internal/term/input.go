package term

import (
	"fmt"
	"strings"
)

// KeyBytes translates the client's key notation to terminal input.
func KeyBytes(key string) []byte {
	switch key {
	case "<CR>":
		return []byte{'\r'}
	case "<Tab>":
		return []byte{'\t'}
	case "<S-Tab>":
		return []byte("\x1b[Z")
	case "<BS>":
		return []byte{0x7f}
	case "<Esc>":
		return []byte{0x1b}
	case "<Left>":
		return []byte("\x1b[D")
	case "<Right>":
		return []byte("\x1b[C")
	case "<Up>":
		return []byte("\x1b[A")
	case "<Down>":
		return []byte("\x1b[B")
	case "<Home>":
		return []byte("\x1b[H")
	case "<End>":
		return []byte("\x1b[F")
	case "<PgUp>":
		return []byte("\x1b[5~")
	case "<PgDn>":
		return []byte("\x1b[6~")
	case "<Del>":
		return []byte("\x1b[3~")
	case "<Insert>":
		return []byte("\x1b[2~")
	case "<lt>":
		return []byte{'<'}
	}
	if len(key) == 5 && strings.HasPrefix(key, "<C-") && key[4] == '>' && key[3] >= 'a' && key[3] <= 'z' {
		return []byte{key[3] - 'a' + 1}
	}
	if len(key) >= 5 && strings.HasPrefix(key, "<A-") && key[len(key)-1] == '>' {
		return append([]byte{0x1b}, []byte(key[3:len(key)-1])...)
	}
	if len(key) > 1 && strings.HasPrefix(key, "<") && strings.HasSuffix(key, ">") {
		return nil
	}
	return []byte(key)
}

// MouseReport is one xterm mouse event at zero-based cells inside the panel.
// Applications enable tracking with DECSET 1000/1002/1003 and SGR encoding
// (1006); older modes use three offset bytes.
type MouseReport struct {
	X, Y    int  // zero-based cells inside the panel
	Button  int  // 0 left, 1 middle, 2 right; a wheel event uses 64 (up) / 65 (down)
	Release bool // the button was released
	Motion  bool // the pointer moved while a button was held (or bare, under 1003)
	Wheel   bool // a wheel event
	SGR     bool // the application enabled SGR (1006) encoding
}

// MouseBytes is the xterm mouse report for the event.
func MouseBytes(r MouseReport) []byte {
	code := r.Button
	switch {
	case r.Motion:
		code = 32 + r.Button
	case r.Release:
		code = 3
	}
	if r.SGR {
		ending := 'M'
		if r.Release {
			ending = 'm'
		}
		return []byte(fmt.Sprintf("\x1b[<%d;%d;%d%c", code, r.X+1, r.Y+1, ending))
	}
	return []byte{0x1b, '[', 'M', byte(32 + code), byte(33 + r.X), byte(33 + r.Y)}
}
