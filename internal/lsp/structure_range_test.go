package lsp

import (
	"encoding/json"
	"testing"
)

func TestParseSymbolsPreservesFullRange(t *testing.T) {
	raw := json.RawMessage(`[{
		"name": "Serve",
		"kind": 12,
		"range": {"start": {"line": 10, "character": 0}, "end": {"line": 42, "character": 1}},
		"selectionRange": {"start": {"line": 10, "character": 5}, "end": {"line": 10, "character": 10}}
	}]`)
	syms := parseSymbols(raw, "/tmp/demo.go")
	if len(syms) != 1 {
		t.Fatalf("len(syms) = %d, want 1", len(syms))
	}
	if syms[0].Range.Start.Line != 10 || syms[0].Range.Start.Character != 5 || syms[0].Range.End.Line != 10 {
		t.Fatalf("Range (selectionRange) = %+v, want 10:5-10:10", syms[0].Range)
	}
	if syms[0].FullRange == nil || syms[0].FullRange.End.Line != 42 {
		t.Fatalf("FullRange = %+v, want end line 42", syms[0].FullRange)
	}
}
