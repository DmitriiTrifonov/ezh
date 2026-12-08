package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPositionConversion(t *testing.T) {
	text := []byte("aé😀\nsecond\n")
	cases := []struct {
		off  int
		want Position
	}{
		{0, Position{0, 0}},
		{1, Position{0, 1}},
		{3, Position{0, 2}},
		{7, Position{0, 4}},
		{8, Position{1, 0}},
		{14, Position{1, 6}},
	}
	for _, c := range cases {
		if got := PositionForOffset(text, c.off); got != c.want {
			t.Errorf("PositionForOffset(%d) = %+v, want %+v", c.off, got, c.want)
		}
		if got := OffsetForPosition(text, c.want); got != c.off {
			t.Errorf("OffsetForPosition(%+v) = %d, want %d", c.want, got, c.off)
		}
	}
	// A position inside a surrogate pair moves to the start of the rune.
	if got := OffsetForPosition(text, Position{0, 3}); got != 3 {
		t.Errorf("middle of surrogate = %d, want 3", got)
	}
	if got := OffsetForPosition(text, Position{99, 0}); got != len(text) {
		t.Errorf("past the end = %d, want %d", got, len(text))
	}
}

func TestApplyEdits(t *testing.T) {
	text := []byte("one\ntwo\nthree\n")
	edits := []TextEdit{
		{Range: LineRange(text, 2, 0, 5), NewText: "THREE"},
		{Range: LineRange(text, 1, 0, 3), NewText: "TWO"},
		{Range: LineRange(text, 0, 0, 0), NewText: "> "},
	}
	got, err := ApplyEdits(text, edits)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "> one\nTWO\nTHREE\n" {
		t.Fatalf("got %q", got)
	}
	overlap := []TextEdit{
		{Range: LineRange(text, 0, 0, 2), NewText: "x"},
		{Range: LineRange(text, 0, 1, 3), NewText: "y"},
	}
	if _, err := ApplyEdits(text, overlap); err == nil {
		t.Fatal("overlapping edits were accepted")
	}
}

func TestPlainSnippet(t *testing.T) {
	cases := map[string]string{
		"fmt.Println":               "fmt.Println",
		"for ${1:i} := 0; $0; $1++": "for i := 0; ; ++",
		"${1|one,two|}":             "",
		"$2":                        "",
		"no stops":                  "no stops",
	}
	for in, want := range cases {
		if got := PlainSnippet(in); got != want {
			t.Errorf("PlainSnippet(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPathURI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a b", "файл.go")
	uri := PathToURI(path)
	if !strings.HasPrefix(uri, "file://") {
		t.Fatalf("uri %q", uri)
	}
	if got := URIToPath(uri); got != path {
		t.Fatalf("round trip %q, want %q", got, path)
	}
}

func TestTextDiff(t *testing.T) {
	start, end, text, changed := textDiff("one\ntwo\n", "one\nTWO!\n")
	if !changed || start != 4 || end != 7 || text != "TWO!" {
		t.Fatalf("diff = %d..%d %q, changed=%v", start, end, text, changed)
	}
	if _, _, _, changed := textDiff("same", "same"); changed {
		t.Fatal("equal text reported a change")
	}
}

func TestClientFakeServer(t *testing.T) {
	if os.Getenv("EZHLSP_FAKE") == "1" {
		fakeServer()
		return
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte("func main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diags := make(chan []Diagnostic, 4)
	status := make(chan string, 8)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Start(ctx, Options{
		Name: "go", LanguageID: "go", Root: dir,
		Command: []string{os.Args[0], "-test.run=TestClientFakeServer"},
		Env:     []string{"EZHLSP_FAKE=1"},
		OnDiagnostics: func(path string, list []Diagnostic) {
			select {
			case diags <- list:
			default:
			}
		},
		OnStatus: func(s string) { status <- s },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.ServerName() != "fake-lsp" {
		t.Fatalf("server name %q", c.ServerName())
	}
	if err := c.DidOpen(path, "func main() {}\n", 1); err != nil {
		t.Fatal(err)
	}
	select {
	case list := <-diags:
		if len(list) != 1 || list[0].Message != "boom" || list[0].Path != path {
			t.Fatalf("diagnostics %+v", list)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no diagnostics")
	}
	items, err := c.Completion(ctx, path, []byte("func main() {}\n"), 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Label != "Println" || items[0].Start != 5 || items[0].End != 5 {
		t.Fatalf("completion %+v", items)
	}
	hover, err := c.Hover(ctx, path, []byte("func main() {}\n"), 5)
	if err != nil || hover == nil || hover.Text != "func main()" {
		t.Fatalf("hover %+v, %v", hover, err)
	}
	sig, err := c.SignatureHelp(ctx, path, []byte("func main() {}\n"), 5)
	if err != nil || sig == nil || len(sig.Signatures) != 1 {
		t.Fatalf("signature help %+v, %v", sig, err)
	}
	if sig.Signatures[0].Label != "Println(a ...any) (n int, err error)" || len(sig.Signatures[0].Parameters) != 1 || sig.Signatures[0].Parameters[0] != "a ...any" {
		t.Fatalf("signature %+v", sig.Signatures[0])
	}
	hints, err := c.InlayHints(ctx, path, []byte("func main() {}\n"), 0, 14)
	if err != nil || len(hints) != 1 || hints[0].Label != ": int" || hints[0].Offset != 5 || !hints[0].PaddingLeft {
		t.Fatalf("inlay hints %+v, %v", hints, err)
	}
	syms, err := c.DocumentSymbols(ctx, path)
	if err != nil || len(syms) != 2 || syms[0].Name != "main" || syms[1].Name != "helper" || syms[1].Container != "main" {
		t.Fatalf("document symbols %+v, %v", syms, err)
	}
	wsyms, err := c.WorkspaceSymbols(ctx, "Println")
	if err != nil || len(wsyms) != 1 || wsyms[0].Name != "Println" || wsyms[0].Path != path || wsyms[0].Container != "fmt" {
		t.Fatalf("workspace symbols %+v, %v", wsyms, err)
	}
	calls, err := c.PrepareCall(ctx, path, []byte("func main() {}\n"), 5)
	if err != nil || len(calls) != 1 || calls[0].Name != "main" || calls[0].Data == nil {
		t.Fatalf("prepare call %+v, %v", calls, err)
	}
	incoming, err := c.IncomingCalls(ctx, calls[0])
	if err != nil || len(incoming) != 1 || incoming[0].Name != "caller" {
		t.Fatalf("incoming calls %+v, %v", incoming, err)
	}
	outgoing, err := c.OutgoingCalls(ctx, calls[0])
	if err != nil || len(outgoing) != 1 || outgoing[0].Name != "callee" {
		t.Fatalf("outgoing calls %+v, %v", outgoing, err)
	}
	sem, err := c.SemanticTokens(ctx, path)
	if err != nil || len(sem) != 2 || sem[0].Kind != 4 || sem[1].Kind != 7 || sem[1].Start != 5 {
		t.Fatalf("semantic tokens %+v, %v", sem, err)
	}
	locations, err := c.Definition(ctx, path, []byte("func main() {}\n"), 5)
	if err != nil || len(locations) != 1 || locations[0].Path != path {
		t.Fatalf("definition %+v, %v", locations, err)
	}
	refs, err := c.References(ctx, path, []byte("func main() {}\n"), 5)
	if err != nil || len(refs) != 2 {
		t.Fatalf("references %+v, %v", refs, err)
	}
	rename, err := c.Rename(ctx, path, []byte("func main() {}\n"), 5, "run")
	if err != nil {
		t.Fatal(err)
	}
	if edits := rename.Changes[path]; len(edits) != 1 || edits[0].NewText != "run" {
		t.Fatalf("rename %+v", rename)
	}
	actions, err := c.CodeActions(ctx, path, []byte("func main() {}\n"), 5, 10, nil)
	if err != nil || len(actions) != 1 || actions[0].Title != "Fix it" {
		t.Fatalf("code actions %+v, %v", actions, err)
	}
	formatted, err := c.Format(ctx, path, []byte("func main() {}\n"), 4)
	if err != nil || len(formatted) != 1 || formatted[0].NewText != "func main() {}\n" {
		t.Fatalf("format %+v, %v", formatted, err)
	}
}

func fakeServer() {
	r := bufio.NewReaderSize(os.Stdin, 64<<10)
	write := func(v any) {
		data, _ := json.Marshal(v)
		fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s", len(data), data)
	}
	reply := func(id json.RawMessage, result any) {
		write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	var path string
	for {
		body, err := readFrame(r)
		if err != nil {
			return
		}
		var msg rpcMessage
		if json.Unmarshal(body, &msg) != nil {
			continue
		}
		isRequest := len(msg.ID) > 0 && string(msg.ID) != "null"
		switch msg.Method {
		case "initialize":
			reply(msg.ID, map[string]any{
				"capabilities": map[string]any{
					"completionProvider": map[string]any{},
					"hoverProvider":      true, "definitionProvider": true,
					"referencesProvider": true, "renameProvider": true,
					"codeActionProvider": true, "documentFormattingProvider": true,
					"signatureHelpProvider":  map[string]any{},
					"inlayHintProvider":      map[string]any{},
					"documentSymbolProvider": true, "workspaceSymbolProvider": true,
					"callHierarchyProvider": true,
					"semanticTokensProvider": map[string]any{
						"legend": map[string]any{"tokenTypes": []string{"keyword", "function", "variable"}},
						"full":   true,
					},
				},
				"serverInfo": map[string]any{"name": "fake-lsp", "version": "1"},
			})
		case "initialized":
		case "textDocument/didOpen":
			var p struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			path = URIToPath(p.TextDocument.URI)
			write(map[string]any{
				"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics",
				"params": map[string]any{
					"uri": p.TextDocument.URI,
					"diagnostics": []any{map[string]any{
						"range":    Range{Start: Position{0, 0}, End: Position{0, 4}},
						"severity": 1, "source": "fake", "message": "boom",
					}},
				},
			})
		case "textDocument/completion":
			reply(msg.ID, map[string]any{"isIncomplete": false, "items": []any{
				map[string]any{"label": "Println", "kind": 3, "detail": "func", "insertText": "Println"},
			}})
		case "textDocument/hover":
			reply(msg.ID, map[string]any{"contents": map[string]any{"kind": "plaintext", "value": "func main()"}})
		case "textDocument/signatureHelp":
			reply(msg.ID, map[string]any{
				"signatures": []any{map[string]any{
					"label": "Println(a ...any) (n int, err error)",
					"parameters": []any{
						map[string]any{"label": "a ...any"},
					},
				}},
				"activeSignature": 0,
				"activeParameter": 0,
			})
		case "textDocument/inlayHint":
			reply(msg.ID, []any{
				map[string]any{"position": Position{0, 5}, "label": ": int", "paddingLeft": true},
			})
		case "textDocument/documentSymbol":
			reply(msg.ID, []any{
				map[string]any{
					"name": "main", "kind": 12,
					"range":          Range{Start: Position{0, 0}, End: Position{0, 14}},
					"selectionRange": Range{Start: Position{0, 5}, End: Position{0, 9}},
					"children": []any{
						map[string]any{
							"name": "helper", "kind": 12,
							"range":          Range{Start: Position{0, 14}, End: Position{0, 14}},
							"selectionRange": Range{Start: Position{0, 14}, End: Position{0, 14}},
						},
					},
				},
			})
		case "workspace/symbol":
			reply(msg.ID, []any{
				map[string]any{
					"name": "Println", "kind": 12, "containerName": "fmt",
					"location": map[string]any{"uri": PathToURI(path), "range": Range{Start: Position{0, 5}, End: Position{0, 9}}},
				},
			})
		case "textDocument/prepareCallHierarchy":
			reply(msg.ID, []any{map[string]any{
				"name": "main", "kind": 12, "uri": PathToURI(path),
				"range":          Range{Start: Position{0, 0}, End: Position{0, 14}},
				"selectionRange": Range{Start: Position{0, 5}, End: Position{0, 9}},
				"data":           map[string]any{"id": 1},
			}})
		case "callHierarchy/incomingCalls":
			reply(msg.ID, []any{map[string]any{
				"from": map[string]any{
					"name": "caller", "kind": 12, "uri": PathToURI(path),
					"range":          Range{Start: Position{1, 0}, End: Position{1, 10}},
					"selectionRange": Range{Start: Position{1, 0}, End: Position{1, 6}},
				},
				"fromRanges": []any{Range{Start: Position{1, 0}, End: Position{1, 6}}},
			}})
		case "callHierarchy/outgoingCalls":
			reply(msg.ID, []any{map[string]any{
				"to": map[string]any{
					"name": "callee", "kind": 12, "uri": PathToURI(path),
					"range":          Range{Start: Position{1, 0}, End: Position{1, 10}},
					"selectionRange": Range{Start: Position{1, 0}, End: Position{1, 6}},
				},
			}})
		case "textDocument/semanticTokens/full":
			// "func main() {}": func is a keyword, main a function.
			reply(msg.ID, map[string]any{"data": []int{
				0, 0, 4, 0, 0,
				0, 5, 4, 1, 0,
			}})
		case "textDocument/definition":
			reply(msg.ID, map[string]any{"uri": PathToURI(path), "range": Range{Start: Position{1, 0}, End: Position{1, 4}}})
		case "textDocument/references":
			reply(msg.ID, []any{
				map[string]any{"uri": PathToURI(path), "range": Range{Start: Position{1, 0}, End: Position{1, 4}}},
				map[string]any{"uri": PathToURI(path), "range": Range{Start: Position{0, 0}, End: Position{0, 4}}},
			})
		case "textDocument/rename":
			reply(msg.ID, map[string]any{"changes": map[string]any{
				PathToURI(path): []any{map[string]any{
					"range": Range{Start: Position{0, 5}, End: Position{0, 9}}, "newText": "run",
				}},
			}})
		case "textDocument/codeAction":
			reply(msg.ID, []any{map[string]any{"title": "Fix it", "kind": "quickfix", "edit": map[string]any{
				"changes": map[string]any{PathToURI(path): []any{map[string]any{
					"range": Range{Start: Position{0, 0}, End: Position{0, 4}}, "newText": "func",
				}}},
			}}})
		case "textDocument/formatting":
			reply(msg.ID, []any{map[string]any{
				"range": Range{Start: Position{0, 0}, End: Position{0, 0}}, "newText": "func main() {}\n",
			}})
		case "shutdown":
			reply(msg.ID, nil)
		case "exit":
			return
		default:
			if isRequest {
				reply(msg.ID, nil)
			}
		}
	}
}
