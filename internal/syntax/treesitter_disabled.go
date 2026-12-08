//go:build notreesitter || !cgo

package syntax

// Parse is unavailable without CGO tree-sitter grammars.
func Parse(path string, text []byte) ([][]Span, bool) { return nil, false }

// newAsyncParser is unavailable without CGO tree-sitter grammars.
func newAsyncParser(path string, text []byte) (asyncParser, [][]Span, bool) {
	return nil, nil, false
}
