//go:build cgo && !notreesitter

package syntax

/*
#cgo linux LDFLAGS: -ldl
#include <dlfcn.h>
#include <stdlib.h>

static const void *ezh_call_language(void *symbol) {
	const void *(*function)(void) = (const void *(*)(void))symbol;
	return function();
}
*/
import "C"

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"unsafe"

	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

type dynamicGrammar struct {
	language *tree_sitter.Language
	query    *tree_sitter.Query
}

var dynamicGrammars = struct {
	sync.Mutex
	byPath map[string]*dynamicGrammar
}{byPath: make(map[string]*dynamicGrammar)}

func loadDynamicGrammar(name string) (*dynamicGrammar, error) {
	dir := grammarDir()
	if dir == "" {
		return nil, errors.New("tree-sitter: no grammar directory")
	}
	libraryPath := GrammarLibrary(dir, name)
	queryPath := GrammarQuery(dir, name)
	dynamicGrammars.Lock()
	defer dynamicGrammars.Unlock()
	if grammar := dynamicGrammars.byPath[libraryPath]; grammar != nil {
		return grammar, nil
	}
	handle, language, err := openDynamicLanguage(libraryPath, "tree_sitter_"+name)
	if err != nil {
		return nil, err
	}
	queryText, err := os.ReadFile(queryPath)
	if err != nil {
		C.dlclose(handle)
		return nil, fmt.Errorf("tree-sitter: %w", err)
	}
	query, queryErr := tree_sitter.NewQuery(language, string(queryText))
	if queryErr != nil {
		C.dlclose(handle)
		return nil, fmt.Errorf("tree-sitter %s: %v", name, queryErr)
	}
	grammar := &dynamicGrammar{language: language, query: query}
	dynamicGrammars.byPath[libraryPath] = grammar
	return grammar, nil
}

func openDynamicLanguage(path, symbol string) (unsafe.Pointer, *tree_sitter.Language, error) {
	cpath := C.CString(path)
	handle := C.dlopen(cpath, C.RTLD_NOW|C.RTLD_LOCAL)
	C.free(unsafe.Pointer(cpath))
	if handle == nil {
		return nil, nil, fmt.Errorf("tree-sitter: load %s: %s", path, dynamicError())
	}
	csymbol := C.CString(symbol)
	ptr := C.dlsym(handle, csymbol)
	C.free(unsafe.Pointer(csymbol))
	if ptr == nil {
		C.dlclose(handle)
		return nil, nil, fmt.Errorf("tree-sitter: %s does not export %s", path, symbol)
	}
	language := C.ezh_call_language(ptr)
	if language == nil {
		C.dlclose(handle)
		return nil, nil, fmt.Errorf("tree-sitter: %s returned no language", symbol)
	}
	return handle, tree_sitter.NewLanguage(unsafe.Pointer(language)), nil
}

func dynamicError() string {
	if err := C.dlerror(); err != nil {
		return C.GoString(err)
	}
	return "unknown dynamic loader error"
}

type treeSitterDocument struct {
	grammar *dynamicGrammar
	parser  *tree_sitter.Parser
	cursor  *tree_sitter.QueryCursor
	tree    *tree_sitter.Tree
	lines   [][]Span
	cache   []highlightedLine
}

type highlightedLine struct {
	text  string
	spans []Span
}

func openTreeDocument(grammarName string, text []byte) treeDocument {
	grammar, err := loadDynamicGrammar(grammarName)
	if err != nil {
		return nil
	}
	parser := tree_sitter.NewParser()
	if err := parser.SetLanguage(grammar.language); err != nil {
		parser.Close()
		return nil
	}
	d := &treeSitterDocument{grammar: grammar, parser: parser, cursor: tree_sitter.NewQueryCursor()}
	if err := d.Update(text); err != nil {
		d.Close()
		return nil
	}
	return d
}

func (d *treeSitterDocument) Update(text []byte) error {
	tree := d.parser.Parse(text, nil)
	if tree == nil {
		return errors.New("tree-sitter: parser returned no tree")
	}
	lines, err := d.highlight(tree, text)
	if err != nil {
		tree.Close()
		return err
	}
	if d.tree != nil {
		d.tree.Close()
	}
	d.tree = tree
	d.lines = lines
	d.cache = make([]highlightedLine, len(lines))
	return nil
}

func (d *treeSitterDocument) highlight(tree *tree_sitter.Tree, text []byte) ([][]Span, error) {
	sourceLines := bytes.Split(text, []byte{'\n'})
	lines := make([][]Span, len(sourceLines))
	captures := d.cursor.Captures(d.grammar.query, tree.RootNode(), text)
	names := d.grammar.query.CaptureNames()
	for {
		match, index := captures.Next()
		if match == nil {
			break
		}
		if index < uint(len(match.Captures)) {
			capture := match.Captures[index]
			if int(capture.Index) < len(names) {
				if kind, ok := captureKind(names[capture.Index]); ok {
					addCapture(lines, sourceLines, &capture.Node, kind)
				}
			}
		}
		match.Remove()
	}
	for row := range lines {
		lines[row] = mergeSpans(lines[row])
	}
	return lines, nil
}

func captureKind(name string) (Kind, bool) {
	base, _, _ := strings.Cut(name, ".")
	switch base {
	case "comment":
		return Comment, true
	case "string", "character", "escape":
		return String, true
	case "number", "float":
		return Number, true
	case "keyword", "include", "conditional", "repeat", "exception", "operator":
		return Keyword, true
	case "type", "namespace":
		return Type, true
	case "constant", "boolean":
		return Constant, true
	case "function", "method", "constructor":
		return Function, true
	}
	return Plain, false
}

func addCapture(lines [][]Span, sourceLines [][]byte, node *tree_sitter.Node, kind Kind) {
	start, end := node.StartPosition(), node.EndPosition()
	for row := int(start.Row); row <= int(end.Row) && row < len(sourceLines); row++ {
		if row < 0 {
			continue
		}
		from, to := 0, len(sourceLines[row])
		if row == int(start.Row) {
			from = min(int(start.Column), to)
		}
		if row == int(end.Row) {
			to = min(int(end.Column), to)
		}
		if from < to {
			lines[row] = append(lines[row], Span{Start: from, End: to, Kind: kind})
		}
	}
}

func mergeSpans(spans []Span) []Span {
	sort.SliceStable(spans, func(i, j int) bool {
		if spans[i].Start != spans[j].Start {
			return spans[i].Start < spans[j].Start
		}
		return spans[i].End > spans[j].End
	})
	out := spans[:0]
	end := 0
	for _, span := range spans {
		if span.Start < end {
			continue
		}
		out = append(out, span)
		end = span.End
	}
	return out
}

func (d *treeSitterDocument) Line(row int, line []byte) []Span {
	if row < 0 || row >= len(d.lines) {
		return nil
	}
	cached := &d.cache[row]
	if cached.text == string(line) {
		return cached.spans
	}
	cached.text = string(line)
	cached.spans = d.lines[row]
	return cached.spans
}

func (d *treeSitterDocument) Close() {
	if d.tree != nil {
		d.tree.Close()
		d.tree = nil
	}
	if d.cursor != nil {
		d.cursor.Close()
		d.cursor = nil
	}
	if d.parser != nil {
		d.parser.Close()
		d.parser = nil
	}
}
