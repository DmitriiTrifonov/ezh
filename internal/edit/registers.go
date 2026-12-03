package edit

import (
	"regexp"
	"strings"
	"unicode"
)

// Clipboard is the system clipboard behind registers + and *.
type Clipboard interface {
	Get() (string, error)
	Set(string) error
}

// Registers is the state shared by every editor of a session: named
// registers, the clipboard bridge and the last search ("/ register).
type Registers struct {
	m map[rune]Register
	// Clip backs registers + and *; nil keeps them internal.
	Clip Clipboard
	// DefaultIsClip makes the unnamed register the clipboard (vim's
	// clipboard=unnamedplus): y, d and p talk to the system clipboard.
	DefaultIsClip bool

	lastClip string   // what we put on the clipboard last
	lastReg  Register // ... and the register it came from (keeps linewise and per-selection values)

	search   *regexp.Regexp
	searchFw bool
}

// NewRegisters returns an empty register set.
func NewRegisters() *Registers { return &Registers{m: map[rune]Register{}} }

func (rs *Registers) name(n rune) rune {
	switch {
	case n == 0:
		n = DefaultRegister
	case n == '*':
		n = '+'
	}
	if n == DefaultRegister && rs.DefaultIsClip {
		n = '+'
	}
	return n
}

// Get returns register n.
func (rs *Registers) Get(n rune) (Register, bool) {
	n = rs.name(n)
	if n == '+' && rs.Clip != nil {
		if text, err := rs.Clip.Get(); err == nil {
			if text == rs.lastClip {
				return rs.lastReg, len(rs.lastReg.Values) > 0
			}
			return Register{Values: []string{text}, Linewise: strings.HasSuffix(text, "\n")}, text != ""
		}
	}
	r, ok := rs.m[n]
	return r, ok && len(r.Values) > 0
}

// Set stores register n; the clipboard registers also go to the system
// clipboard.
func (rs *Registers) Set(n rune, r Register) {
	n = rs.name(n)
	rs.m[n] = r
	if n == '+' && rs.Clip != nil {
		text := strings.Join(r.Values, "\n")
		if r.Linewise && len(r.Values) > 1 {
			text = strings.Join(r.Values, "")
		}
		if rs.Clip.Set(text) == nil {
			rs.lastClip, rs.lastReg = text, r
		}
	}
}

// SetSearch makes re the last search, in the given direction.
func (rs *Registers) SetSearch(re *regexp.Regexp, forward bool) { rs.search, rs.searchFw = re, forward }

// Search returns the last search and its direction (nil when none).
func (rs *Registers) Search() (*regexp.Regexp, bool) { return rs.search, rs.searchFw }

// CompileSearch compiles a search pattern (Go regexp syntax, ^ and $ match
// at line boundaries) with smart case: case-insensitive unless the pattern
// has an upper-case letter.
func CompileSearch(pattern string) (*regexp.Regexp, error) {
	flags := "(?m)"
	if !strings.ContainsFunc(pattern, unicode.IsUpper) {
		flags = "(?mi)"
	}
	return regexp.Compile(flags + pattern)
}

// WordPattern is the search for the whole word w (* and #).
func WordPattern(w string) string { return `\b` + regexp.QuoteMeta(w) + `\b` }

// SearchFrom finds the next match of re after pos (forward) or the last one
// starting before pos, wrapping around the text. It returns the match as a
// half-open range and whether the search wrapped.
func SearchFrom(s Text, re *regexp.Regexp, pos int, forward bool) (start, end int, wrapped, ok bool) {
	ms := re.FindAllIndex(s.Bytes(), -1)
	if len(ms) == 0 {
		return 0, 0, false, false
	}
	if forward {
		for _, m := range ms {
			if m[0] > pos {
				return m[0], m[1], false, true
			}
		}
		return ms[0][0], ms[0][1], true, true
	}
	for i := len(ms) - 1; i >= 0; i-- {
		if ms[i][0] < pos {
			return ms[i][0], ms[i][1], false, true
		}
	}
	m := ms[len(ms)-1]
	return m[0], m[1], true, true
}
