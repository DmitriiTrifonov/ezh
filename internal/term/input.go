package term

import "strings"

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
