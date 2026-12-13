package syntax

import (
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// Document owns the highlighting state of one buffer. Spans are produced by
// the background parser and installed with Apply (or synchronously by Update
// for tests); Line only reads immutable spans.
type Document struct {
	path    string
	lang    *Lang
	tree    bool
	async   asyncParser
	version uint64
	pending uint64
	lines   [][]Span
	cache   []highlightedLine
}

// asyncParser is the tree-sitter parser a session worker drives in the
// background. The core never touches it.
type asyncParser interface {
	Rebuild(text []byte) ([][]Span, error)
	Close()
}

type highlightedLine struct {
	text  string
	spans []Span
}

// NewDocument creates a highlighter for path. A missing or invalid dynamic
// grammar leaves the regular-expression backend active. The initial parse is
// synchronous; later versions are parsed in the background by the session.
func NewDocument(path string, version uint64, text []byte) *Document {
	d := &Document{path: path, lang: ForPath(path), version: version}
	if parser, lines, ok := newAsyncParser(path, text); ok {
		d.tree = true
		d.async = parser
		d.lines = lines
		d.cache = make([]highlightedLine, len(lines))
	}
	return d
}

// Update reparses text synchronously when the version changed.
func (d *Document) Update(version uint64, text []byte) {
	if d == nil || d.version == version {
		return
	}
	if !d.tree {
		d.version = version
		return
	}
	lines, ok := Parse(d.path, text)
	if !ok {
		return
	}
	d.version = version
	d.pending = 0
	d.lines = lines
	d.cache = make([]highlightedLine, len(lines))
}

// RequestUpdate marks that version needs a background parse. It reports
// whether the session should queue a SyntaxRequest for the document.
func (d *Document) RequestUpdate(version uint64) bool {
	if d == nil || !d.tree || version == d.version || version == d.pending {
		return false
	}
	d.pending = version
	return true
}

// Apply installs spans produced in the background for version. A response for
// a version that is no longer pending is dropped.
func (d *Document) Apply(version uint64, lines [][]Span) {
	if d == nil || !d.tree || version != d.pending {
		return
	}
	d.version = version
	d.pending = 0
	d.lines = lines
	d.cache = make([]highlightedLine, len(lines))
}

// Line returns highlighted byte ranges of row. The returned slice is immutable.
func (d *Document) Line(row int, line []byte) []Span {
	if d == nil {
		return nil
	}
	if !d.tree {
		return d.lang.Line(line)
	}
	if row < 0 || row >= len(d.lines) {
		return nil
	}
	cached := &d.cache[row]
	if cached.text == string(line) { // no allocation for the comparison
		return cached.spans
	}
	cached.text = string(line)
	cached.spans = d.lines[row]
	return cached.spans
}

// UsingTreeSitter reports whether the document has a working syntax tree.
func (d *Document) UsingTreeSitter() bool { return d != nil && d.tree }

// Rebuild parses text incrementally with the document's own parser. It runs on
// the session's syntax worker, never on the core goroutine.
func (d *Document) Rebuild(text []byte) ([][]Span, bool) {
	if d == nil || d.async == nil {
		return nil, false
	}
	lines, err := d.async.Rebuild(text)
	if err != nil {
		return nil, false
	}
	return lines, true
}

// Close releases highlighting resources.
func (d *Document) Close() {
	if d != nil && d.async != nil {
		d.async.Close()
	}
}

var grammarPaths = struct {
	sync.RWMutex
	dir string
}{}

// SetGrammarDir sets the directory containing dynamic grammars and queries.
func SetGrammarDir(dir string) {
	grammarPaths.Lock()
	grammarPaths.dir = dir
	grammarPaths.Unlock()
}

func grammarDir() string {
	grammarPaths.RLock()
	dir := grammarPaths.dir
	grammarPaths.RUnlock()
	return dir
}

// GrammarLibrary returns the dynamic library path for a grammar.
func GrammarLibrary(dir, name string) string {
	ext := ".so"
	if runtime.GOOS == "darwin" {
		ext = ".dylib"
	}
	return filepath.Join(dir, name+ext)
}

// GrammarQuery returns the highlight query path for a grammar.
func GrammarQuery(dir, name string) string {
	return filepath.Join(dir, name+".scm")
}

// GrammarForPath maps a file name to a dynamically loadable grammar.
func GrammarForPath(path string) string {
	base := filepath.Base(path)
	if base == "Makefile" || base == "Dockerfile" {
		return ""
	}
	switch strings.ToLower(filepath.Ext(base)) {
	case ".go":
		return "go"
	case ".rs":
		return "rust"
	case ".py":
		return "python"
	case ".js", ".mjs", ".jsx":
		return "javascript"
	case ".ts":
		return "typescript"
	case ".tsx":
		return "tsx"
	case ".json":
		return "json"
	case ".c", ".h":
		return "c"
	case ".cc", ".cpp", ".hpp":
		return "cpp"
	case ".lua":
		return "lua"
	case ".ld", ".lds", ".ldscript", ".linkerscript", ".x":
		return "linkerscript"
	}
	return ""
}
