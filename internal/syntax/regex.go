// Package syntax provides highlighting and text objects: regex rules now,
// tree-sitter in M3 (docs/ARCHITECTURE.md, section 5).
//
// The regex highlighter works line by line, so constructs spanning lines
// (block comments, raw strings) are only recognized on the line where they
// start and end. That is the price of M0 simplicity; tree-sitter fixes it.
package syntax

import (
	"path/filepath"
	"regexp"
	"strings"
)

// Kind is what a highlighted span is.
type Kind uint8

const (
	Plain Kind = iota
	Comment
	String
	Number
	Keyword
	Type
	Constant
	Function
	kinds
)

// Span is a highlighted byte range of a line.
type Span struct {
	Start, End int
	Kind       Kind
}

// Lang is a set of rules for one language.
type Lang struct {
	Name  string
	re    *regexp.Regexp
	kinds []Kind // kind of each capture group
	cache map[string][]Span
}

type rule struct {
	kind Kind
	re   string
}

func words(ws string) string { return `\b(?:` + strings.Join(strings.Fields(ws), "|") + `)\b` }

func newLang(name string, rules ...rule) *Lang {
	var parts []string
	l := &Lang{Name: name, cache: map[string][]Span{}}
	for _, r := range rules {
		parts = append(parts, "("+r.re+")")
		l.kinds = append(l.kinds, r.kind)
	}
	l.re = regexp.MustCompile(strings.Join(parts, "|"))
	return l
}

const (
	dqString = `"(?:\\.|[^"\\])*"?`
	sqString = `'(?:\\.|[^'\\])*'?`
	number   = `\b(?:0[xXbBoO][0-9a-fA-F_]+|\d[\d_]*(?:\.\d+)?(?:[eE][+-]?\d+)?)\b`
	call     = `\b[A-Za-z_]\w*(?:\()`
)

var langs = map[string]*Lang{}

func register(l *Lang, exts ...string) {
	for _, e := range exts {
		langs[e] = l
	}
}

func init() {
	register(newLang("go",
		rule{Comment, `//.*|/\*.*?(?:\*/|$)`},
		rule{String, dqString + "|`[^`]*`?|" + sqString},
		rule{Keyword, words(`break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var`)},
		rule{Type, words(`any bool byte comparable complex64 complex128 error float32 float64 int int8 int16 int32 int64 rune string uint uint8 uint16 uint32 uint64 uintptr`)},
		rule{Constant, words(`true false nil iota`)},
		rule{Number, number},
		rule{Function, call},
	), ".go")
	register(newLang("c-like",
		rule{Comment, `//.*|/\*.*?(?:\*/|$)`},
		rule{String, dqString + "|" + sqString + "|`[^`]*`?"},
		rule{Keyword, words(`break case catch class const continue default delete do else enum export extends finally fn for function if impl import in interface let loop match mod new pub return static struct switch this throw trait try type typeof use var void while yield async await`)},
		rule{Constant, words(`true false null nil undefined None Some Ok Err self`)},
		rule{Number, number},
		rule{Function, call},
	), ".c", ".h", ".cc", ".cpp", ".hpp", ".rs", ".js", ".mjs", ".ts", ".tsx", ".jsx", ".java", ".kt", ".swift", ".zig", ".proto")
	register(newLang("script",
		rule{Comment, `#.*`},
		rule{String, dqString + "|" + sqString},
		rule{Keyword, words(`if then else elif fi for while do done case esac in function return local export def class import from as with try except finally raise lambda pass yield and or not is end`)},
		rule{Constant, words(`true false True False None nil`)},
		rule{Number, number},
		rule{Function, call},
	), ".sh", ".bash", ".zsh", ".py", ".rb", ".pl", ".mk", "Makefile", ".yaml", ".yml", ".toml", ".conf", ".ini", "Dockerfile")
	register(newLang("lua",
		rule{Comment, `--.*`},
		rule{String, dqString + "|" + sqString},
		rule{Keyword, words(`and break do else elseif end for function goto if in local not or repeat return then until while`)},
		rule{Constant, words(`true false nil`)},
		rule{Number, number},
		rule{Function, call},
	), ".lua")
	register(newLang("markdown",
		rule{Keyword, `^#{1,6} .*`},
		rule{String, "`[^`]*`?"},
		rule{Function, `\[[^\]]*\]\([^)]*\)`},
	), ".md", ".markdown")
	register(newLang("json",
		rule{Function, dqString + `\s*:`},
		rule{String, dqString},
		rule{Constant, words(`true false null`)},
		rule{Number, `-?` + number},
	), ".json")
}

// ForPath picks the language for a file name, or nil for plain text.
func ForPath(path string) *Lang {
	base := filepath.Base(path)
	if l, ok := langs[base]; ok {
		return l
	}
	return langs[strings.ToLower(filepath.Ext(base))]
}

const cacheLimit = 8192

// Line returns the highlighted spans of one line, in order. The result is
// cached by line content and must not be modified.
func (l *Lang) Line(line []byte) []Span {
	if l == nil {
		return nil
	}
	if sp, ok := l.cache[string(line)]; ok { // no allocation for the lookup
		return sp
	}
	var spans []Span
	for _, m := range l.re.FindAllSubmatchIndex(line, -1) {
		for g := range l.kinds {
			if s, e := m[2+2*g], m[3+2*g]; s >= 0 {
				k := l.kinds[g]
				if k == Function {
					e-- // the call rule matches the "(" too
				}
				spans = append(spans, Span{s, e, k})
				break
			}
		}
	}
	if len(l.cache) >= cacheLimit {
		clear(l.cache)
	}
	l.cache[string(line)] = spans
	return spans
}
