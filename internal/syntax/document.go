package syntax

import (
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

type treeDocument interface {
	Update(text []byte) error
	Line(row int, line []byte) []Span
	Close()
}

// Document owns the highlighting state of one buffer. Parsing happens in
// Update, never in Line, so rendering only reads immutable spans.
type Document struct {
	lang    *Lang
	tree    treeDocument
	version uint64
}

// NewDocument creates a highlighter for path. A missing or invalid dynamic
// grammar leaves the regular-expression backend active.
func NewDocument(path string, version uint64, text []byte) *Document {
	d := &Document{lang: ForPath(path), version: version}
	if grammar := GrammarForPath(path); grammar != "" {
		d.tree = openTreeDocument(grammar, text)
	}
	return d
}

// Update reparses text when the buffer version changed.
func (d *Document) Update(version uint64, text []byte) {
	if d == nil || d.version == version {
		return
	}
	d.version = version
	if d.tree != nil {
		if err := d.tree.Update(text); err == nil {
			return
		}
		d.tree.Close()
		d.tree = nil
	}
}

// Line returns highlighted byte ranges of row. The returned slice is immutable.
func (d *Document) Line(row int, line []byte) []Span {
	if d == nil {
		return nil
	}
	if d.tree != nil {
		return d.tree.Line(row, line)
	}
	return d.lang.Line(line)
}

// UsingTreeSitter reports whether the document has a working syntax tree.
func (d *Document) UsingTreeSitter() bool { return d != nil && d.tree != nil }

// Close releases parser resources. Loaded grammars remain shared by documents.
func (d *Document) Close() {
	if d != nil && d.tree != nil {
		d.tree.Close()
		d.tree = nil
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
	}
	return ""
}
