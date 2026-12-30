// Package lsp is the Language Server Protocol client: one process per
// language and workspace root, standard Content-Length framing over stdio,
// full/incremental document sync and the requests the editor uses
// (docs/ARCHITECTURE.md, section 8).
package lsp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// Position is an LSP position: a 0-based line and a UTF-16 code-unit column.
type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

// Range is a half-open span between two positions.
type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

// Location is a range in a file, with a decoded filesystem path.
type Location struct {
	Path  string `json:"path"`
	Range Range  `json:"range"`
}

// Diagnostic is one problem reported by a server, normalized to a path.
type Diagnostic struct {
	Path     string `json:"path"`
	Range    Range  `json:"range"`
	Severity int    `json:"severity"` // 1 error, 2 warning, 3 information, 4 hint
	Code     string `json:"code,omitempty"`
	Source   string `json:"source,omitempty"`
	Message  string `json:"message"`
}

// TextEdit replaces a range with Text.
type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}

// CompletionItem is one suggestion. Start and End are byte offsets in the
// document the request was made against; the editor replaces that range.
type CompletionItem struct {
	Label         string `json:"label"`
	Detail        string `json:"detail,omitempty"`
	Documentation string `json:"documentation,omitempty"`
	Text          string `json:"text"`
	Start         int    `json:"start"`
	End           int    `json:"end"`
	Kind          int    `json:"kind,omitempty"`
}

// Hover is the text under the cursor.
type Hover struct {
	Text  string
	Range *Range
}

// Signature is one call signature for signature help. Parameters are the
// parameter labels in order.
type Signature struct {
	Label      string   `json:"label"`
	Parameters []string `json:"parameters,omitempty"`
}

// SignatureHelp is the active call signature at the cursor.
type SignatureHelp struct {
	Signatures []Signature `json:"signatures"`
	Active     int         `json:"active"`
	Parameter  int         `json:"parameter"`
}

// InlayHint is an inline annotation such as a type or a parameter name.
type InlayHint struct {
	Offset       int    `json:"offset"`
	Label        string `json:"label"`
	Kind         int    `json:"kind"`
	PaddingLeft  bool   `json:"paddingLeft"`
	PaddingRight bool   `json:"paddingRight"`
}

// Symbol is one named declaration from documentSymbol or workspace/symbol.
type Symbol struct {
	Name      string `json:"name"`
	Kind      int    `json:"kind"`
	Path      string `json:"path"`
	Range     Range  `json:"range"`
	FullRange *Range `json:"-"` // enclosing declaration range when distinct from SelectionRange
	Container string `json:"containerName,omitempty"`
}

// CallItem is one function or method in a call hierarchy.
type CallItem struct {
	Name           string
	Kind           int
	Path           string
	Range          Range
	SelectionRange Range
	Data           json.RawMessage
}

// SemanticToken is one highlighted range. Start and Length are UTF-16 code
// units on Line; Kind is an editor syntax kind (0 plain .. 7 function).
type SemanticToken struct {
	Line   int
	Start  int
	Length int
	Kind   int
}

// SemanticKind maps an LSP semantic token type to the editor's syntax kind.
func SemanticKind(name string) int {
	switch name {
	case "comment":
		return 1
	case "string":
		return 2
	case "number":
		return 3
	case "keyword", "modifier", "operator":
		return 4
	case "type", "class", "struct", "interface", "enum", "namespace", "typeParameter", "enumMember":
		return 5
	case "constant", "boolean", "regexp":
		return 6
	case "function", "method", "macro", "decorator":
		return 7
	}
	return 0
}

// CodeAction is a fix offered by a server. Raw is sent back for resolve.
type CodeAction struct {
	Title string
	Kind  string
	Raw   []byte
}

// Command is a server command to execute.
type Command struct {
	Title     string `json:"title"`
	Command   string `json:"command"`
	Arguments any    `json:"arguments,omitempty"`
}

// WorkspaceEdit groups text edits by file path.
type WorkspaceEdit struct {
	Changes map[string][]TextEdit
}

// offsetForLine returns the offset of the first byte of line.
func offsetForLine(text []byte, line int) int {
	if line <= 0 {
		return 0
	}
	off := 0
	for ; line > 0; line-- {
		i := bytes.IndexByte(text[off:], '\n')
		if i < 0 {
			return len(text)
		}
		off += i + 1
	}
	return off
}

// PositionForOffset converts a byte offset to an LSP position.
func PositionForOffset(text []byte, off int) Position {
	off = min(max(off, 0), len(text))
	line := bytes.Count(text[:off], []byte{'\n'})
	start := bytes.LastIndexByte(text[:off], '\n') + 1
	char := 0
	for i := start; i < off; {
		r, n := utf8.DecodeRune(text[i:])
		if r > 0xFFFF {
			char += 2
		} else {
			char++
		}
		i += n
	}
	return Position{Line: line, Character: char}
}

// OffsetForPosition converts an LSP position to a byte offset, clamping past
// the end of the line and splitting a surrogate pair at its start.
func OffsetForPosition(text []byte, p Position) int {
	start := offsetForLine(text, p.Line)
	end := len(text)
	if i := bytes.IndexByte(text[start:], '\n'); i >= 0 {
		end = start + i
	}
	if p.Character <= 0 {
		return start
	}
	char := 0
	for i := start; i < end; {
		r, n := utf8.DecodeRune(text[i:])
		width := 1
		if r > 0xFFFF {
			width = 2
		}
		if char+width > p.Character {
			return i
		}
		char += width
		i += n
	}
	return end
}

// LineRange converts a 0-based line and byte columns to an LSP range.
func LineRange(text []byte, line, startCol, endCol int) Range {
	start := offsetForLine(text, line)
	end := len(text)
	if i := bytes.IndexByte(text[start:], '\n'); i >= 0 {
		end = start + i
	}
	return Range{
		Start: PositionForOffset(text, min(start+startCol, end)),
		End:   PositionForOffset(text, min(start+endCol, end)),
	}
}

// ApplyEdits applies LSP text edits to text. Edits are sorted; overlapping
// edits are rejected instead of silently corrupting the document.
func ApplyEdits(text []byte, edits []TextEdit) ([]byte, error) {
	type span struct {
		start, end int
		text       string
	}
	spans := make([]span, 0, len(edits))
	for _, e := range edits {
		start := OffsetForPosition(text, e.Range.Start)
		end := OffsetForPosition(text, e.Range.End)
		if start > end {
			return nil, fmt.Errorf("lsp: reversed edit range %d..%d", start, end)
		}
		spans = append(spans, span{start: start, end: end, text: e.NewText})
	}
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	var out bytes.Buffer
	out.Grow(len(text) + 64)
	pos := 0
	for _, s := range spans {
		if s.start < pos {
			return nil, fmt.Errorf("lsp: overlapping edits at byte %d", s.start)
		}
		out.Write(text[pos:s.start])
		out.WriteString(s.text)
		pos = s.end
	}
	out.Write(text[pos:])
	return out.Bytes(), nil
}

// WordStart returns the byte offset where the identifier ending at off
// starts. It is the fallback replacement range for completion items without
// an explicit text edit.
func WordStart(text []byte, off int) int {
	off = min(max(off, 0), len(text))
	start := off
	for start > 0 {
		r, n := utf8.DecodeLastRune(text[:start])
		if !isWordRune(r) {
			break
		}
		start -= n
	}
	return start
}

func isWordRune(r rune) bool {
	return r == '_' || r >= 0x80 || r == '$' ||
		r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

// PlainSnippet makes an LSP snippet safe to insert as literal text: it drops
// stops and keeps the default text of choices.
func PlainSnippet(s string) string {
	if !strings.Contains(s, "$") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '$' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		j := i + 1
		if s[j] == '{' {
			depth, k := 1, j+1
			for ; k < len(s) && depth > 0; k++ {
				switch s[k] {
				case '{':
					depth++
				case '}':
					depth--
				}
			}
			body := s[j+1 : max(j+1, k-1)]
			if colon := strings.IndexByte(body, ':'); colon >= 0 {
				b.WriteString(body[colon+1:])
			}
			i = k - 1
			continue
		}
		k := j
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k == j {
			b.WriteByte('$')
			continue
		}
		i = k - 1
	}
	return b.String()
}

// PathToURI converts an absolute path to a file URI.
func PathToURI(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}).String()
}

// URIToPath converts a file URI to an absolute path.
func URIToPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	p := u.Path
	if p == "" {
		p = u.Opaque
	}
	return filepath.FromSlash(p)
}
