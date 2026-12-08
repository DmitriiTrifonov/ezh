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

// Parse parses text with the grammar for path and returns highlighted spans
// per line. It is safe to call from a background goroutine: the grammar is
// shared and cached, while the parser, tree and cursor live for one call.
func Parse(path string, text []byte) ([][]Span, bool) {
	name := GrammarForPath(path)
	if name == "" {
		return nil, false
	}
	grammar, err := loadDynamicGrammar(name)
	if err != nil {
		return nil, false
	}
	parser := tree_sitter.NewParser()
	defer parser.Close()
	if err := parser.SetLanguage(grammar.language); err != nil {
		return nil, false
	}
	tree := parser.Parse(text, nil)
	if tree == nil {
		return nil, false
	}
	defer tree.Close()
	cursor := tree_sitter.NewQueryCursor()
	defer cursor.Close()
	return highlightTree(grammar, cursor, tree, text), true
}

func highlightTree(grammar *dynamicGrammar, cursor *tree_sitter.QueryCursor, tree *tree_sitter.Tree, text []byte) [][]Span {
	sourceLines := bytes.Split(text, []byte{'\n'})
	lines := make([][]Span, len(sourceLines))
	captures := cursor.Captures(grammar.query, tree.RootNode(), text)
	names := grammar.query.CaptureNames()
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
	return lines
}

// tsAsync owns one tree-sitter parser and its previous tree. The session's
// syntax worker calls Rebuild; Close may come from the core, so the mutex
// serializes them.
type tsAsync struct {
	mu      sync.Mutex
	grammar *dynamicGrammar
	parser  *tree_sitter.Parser
	tree    *tree_sitter.Tree
	last    []byte
	closed  bool
}

func newAsyncParser(path string, text []byte) (asyncParser, [][]Span, bool) {
	name := GrammarForPath(path)
	if name == "" {
		return nil, nil, false
	}
	grammar, err := loadDynamicGrammar(name)
	if err != nil {
		return nil, nil, false
	}
	parser := tree_sitter.NewParser()
	if err := parser.SetLanguage(grammar.language); err != nil {
		parser.Close()
		return nil, nil, false
	}
	tree := parser.Parse(text, nil)
	if tree == nil {
		parser.Close()
		return nil, nil, false
	}
	p := &tsAsync{grammar: grammar, parser: parser, tree: tree, last: append([]byte(nil), text...)}
	cursor := tree_sitter.NewQueryCursor()
	defer cursor.Close()
	return p, highlightTree(grammar, cursor, tree, text), true
}

func (p *tsAsync) Rebuild(text []byte) ([][]Span, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, errors.New("tree-sitter: parser closed")
	}
	edit := diffEdit(p.last, text)
	p.tree.Edit(&edit)
	tree := p.parser.Parse(text, p.tree)
	if tree == nil {
		return nil, errors.New("tree-sitter: parser returned no tree")
	}
	p.tree.Close()
	p.tree = tree
	p.last = append(p.last[:0], text...)
	cursor := tree_sitter.NewQueryCursor()
	defer cursor.Close()
	return highlightTree(p.grammar, cursor, tree, text), nil
}

func (p *tsAsync) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.closed = true
	if p.tree != nil {
		p.tree.Close()
		p.tree = nil
	}
	if p.parser != nil {
		p.parser.Close()
		p.parser = nil
	}
}

// diffEdit is the smallest edit that turns old into new, with the byte and
// point positions tree-sitter needs to adjust its tree.
func diffEdit(old, new []byte) tree_sitter.InputEdit {
	prefix := 0
	for prefix < len(old) && prefix < len(new) && old[prefix] == new[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(old)-prefix && suffix < len(new)-prefix && old[len(old)-1-suffix] == new[len(new)-1-suffix] {
		suffix++
	}
	oldEnd, newEnd := len(old)-suffix, len(new)-suffix
	startRow, startCol := bytePoint(old, prefix)
	oldRow, oldCol := bytePoint(old, oldEnd)
	newRow, newCol := bytePoint(new, newEnd)
	return tree_sitter.InputEdit{
		StartByte:      uint(prefix),
		OldEndByte:     uint(oldEnd),
		NewEndByte:     uint(newEnd),
		StartPosition:  tree_sitter.Point{Row: uint(startRow), Column: uint(startCol)},
		OldEndPosition: tree_sitter.Point{Row: uint(oldRow), Column: uint(oldCol)},
		NewEndPosition: tree_sitter.Point{Row: uint(newRow), Column: uint(newCol)},
	}
}

// bytePoint converts a byte offset to a tree-sitter point (byte columns).
func bytePoint(text []byte, off int) (row, col int) {
	for i := 0; i < off && i < len(text); i++ {
		if text[i] == '\n' {
			row++
			col = 0
		} else {
			col++
		}
	}
	return row, col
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
