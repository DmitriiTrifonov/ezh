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
	}
	if len(key) == 5 && strings.HasPrefix(key, "<C-") && key[4] == '>' && key[3] >= 'a' && key[3] <= 'z' {
		return []byte{key[3] - 'a' + 1}
	}
	if len(key) >= 5 && strings.HasPrefix(key, "<A-") && key[len(key)-1] == '>' {
		return append([]byte{0x1b}, []byte(key[3:len(key)-1])...)
	}
	if strings.HasPrefix(key, "<") {
		return nil
	}
	return []byte(key)
}

// MouseBytes is the xterm mouse report for a wheel event at zero-based cells
// inside the panel. Applications enable tracking with DECSET 1000/1002/1003
// and SGR encoding (1006); older modes use three offset bytes.
func MouseBytes(x, y int, up, sgr bool) []byte {
	button := 64
	if !up {
		button = 65
	}
	if sgr {
		return []byte(fmt.Sprintf("\x1b[<%d;%d;%dM", button, x+1, y+1))
	}
	return []byte{0x1b, '[', 'M', byte(32 + button), byte(33 + x), byte(33 + y)}
}
