package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

func documentPosition(path string, p Position) map[string]any {
	return map[string]any{
		"textDocument": map[string]any{"uri": PathToURI(path)},
		"position":     p,
	}
}

// Completion asks for suggestions at off.
func (c *Client) Completion(ctx context.Context, path string, text []byte, off int) ([]CompletionItem, error) {
	params := documentPosition(path, PositionForOffset(text, off))
	params["context"] = map[string]any{"triggerKind": 1}
	var raw json.RawMessage
	if err := c.request(ctx, "textDocument/completion", params, &raw); err != nil {
		return nil, err
	}
	var items []completionItem
	list := strings.TrimSpace(string(raw))
	if strings.HasPrefix(list, "{") {
		var wrapper struct {
			Items []completionItem `json:"items"`
		}
		if err := json.Unmarshal(raw, &wrapper); err != nil {
			return nil, err
		}
		items = wrapper.Items
	} else if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	if len(items) > 300 {
		items = items[:300]
	}
	out := make([]CompletionItem, 0, len(items))
	wordStart := WordStart(text, off)
	for _, item := range items {
		ci := CompletionItem{
			Label: item.Label, Detail: item.Detail, Documentation: textDocumentation(item.Documentation),
			Kind: item.Kind, Start: wordStart, End: off, Text: item.insertText(),
		}
		if item.InsertTextFormat == 2 {
			ci.Text = PlainSnippet(ci.Text)
		}
		if start, end, replacement, ok := item.textRange(text, off, wordStart); ok {
			ci.Start, ci.End, ci.Text = start, end, replacement
		}
		if ci.Text == "" {
			ci.Text = item.Label
		}
		out = append(out, ci)
	}
	return out, nil
}

type completionItem struct {
	Label            string          `json:"label"`
	Kind             int             `json:"kind"`
	Detail           string          `json:"detail"`
	Documentation    json.RawMessage `json:"documentation"`
	InsertText       string          `json:"insertText"`
	InsertTextFormat int             `json:"insertTextFormat"`
	TextEdit         json.RawMessage `json:"textEdit"`
}

func (i completionItem) insertText() string {
	if i.InsertText != "" {
		return i.InsertText
	}
	return i.Label
}

func (i completionItem) textRange(text []byte, off, wordStart int) (start, end int, replacement string, ok bool) {
	if len(i.TextEdit) == 0 || string(i.TextEdit) == "null" {
		return 0, 0, "", false
	}
	var edit struct {
		Range   *Range `json:"range"`
		Insert  *Range `json:"insert"`
		Replace *Range `json:"replace"`
		NewText string `json:"newText"`
	}
	if err := json.Unmarshal(i.TextEdit, &edit); err != nil {
		return 0, 0, "", false
	}
	r := edit.Range
	if r == nil && edit.Replace != nil {
		r = edit.Replace
	}
	if r == nil {
		r = edit.Insert
	}
	if r == nil {
		return 0, 0, "", false
	}
	return OffsetForPosition(text, r.Start), OffsetForPosition(text, r.End), edit.NewText, true
}

// Hover asks for the documentation at off.
func (c *Client) Hover(ctx context.Context, path string, text []byte, off int) (*Hover, error) {
	var raw json.RawMessage
	if err := c.request(ctx, "textDocument/hover", documentPosition(path, PositionForOffset(text, off)), &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var h struct {
		Contents json.RawMessage `json:"contents"`
		Range    *Range          `json:"range"`
	}
	if err := json.Unmarshal(raw, &h); err != nil {
		return nil, err
	}
	return &Hover{Text: markupText(h.Contents), Range: h.Range}, nil
}

// SignatureHelp asks for the call signature at off.
func (c *Client) SignatureHelp(ctx context.Context, path string, text []byte, off int) (*SignatureHelp, error) {
	if !c.SignatureHelpSupported() {
		return nil, nil
	}
	params := documentPosition(path, PositionForOffset(text, off))
	params["context"] = map[string]any{"triggerKind": 1}
	var raw json.RawMessage
	if err := c.request(ctx, "textDocument/signatureHelp", params, &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var h struct {
		Signatures []struct {
			Label      string `json:"label"`
			Parameters []struct {
				Label json.RawMessage `json:"label"`
			} `json:"parameters"`
		} `json:"signatures"`
		ActiveSignature int `json:"activeSignature"`
		ActiveParameter int `json:"activeParameter"`
	}
	if err := json.Unmarshal(raw, &h); err != nil {
		return nil, err
	}
	if len(h.Signatures) == 0 {
		return nil, nil
	}
	out := &SignatureHelp{Signatures: make([]Signature, 0, len(h.Signatures)), Active: h.ActiveSignature, Parameter: h.ActiveParameter}
	for _, sig := range h.Signatures {
		s := Signature{Label: sig.Label}
		if len(sig.Parameters) > 0 {
			s.Parameters = make([]string, 0, len(sig.Parameters))
			for _, p := range sig.Parameters {
				s.Parameters = append(s.Parameters, labelText(p.Label, sig.Label))
			}
		}
		out.Signatures = append(out.Signatures, s)
	}
	if out.Active < 0 || out.Active >= len(out.Signatures) {
		out.Active = 0
	}
	if out.Parameter < 0 || out.Parameter >= len(out.Signatures[out.Active].Parameters) {
		out.Parameter = 0
	}
	return out, nil
}

// labelText decodes a parameter label: either a string or a [start, end] byte
// range into the signature label.
func labelText(raw json.RawMessage, sig string) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var span [2]int
	if json.Unmarshal(raw, &span) == nil && span[0] >= 0 && span[1] <= len(sig) && span[0] <= span[1] {
		return sig[span[0]:span[1]]
	}
	return ""
}

// InlayHints asks for inline hints in [start, end).
func (c *Client) InlayHints(ctx context.Context, path string, text []byte, start, end int) ([]InlayHint, error) {
	if !c.InlayHintsSupported() {
		return nil, nil
	}
	params := map[string]any{
		"textDocument": map[string]any{"uri": PathToURI(path)},
		"range":        Range{Start: PositionForOffset(text, start), End: PositionForOffset(text, end)},
	}
	var raw json.RawMessage
	if err := c.request(ctx, "textDocument/inlayHint", params, &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var items []struct {
		Position     Position        `json:"position"`
		Label        json.RawMessage `json:"label"`
		Kind         int             `json:"kind"`
		PaddingLeft  bool            `json:"paddingLeft"`
		PaddingRight bool            `json:"paddingRight"`
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	out := make([]InlayHint, 0, len(items))
	for _, item := range items {
		label := hintLabel(item.Label)
		if label == "" {
			continue
		}
		out = append(out, InlayHint{
			Offset:       OffsetForPosition(text, item.Position),
			Label:        label,
			Kind:         item.Kind,
			PaddingLeft:  item.PaddingLeft,
			PaddingRight: item.PaddingRight,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Offset < out[j].Offset })
	return out, nil
}

// hintLabel decodes an inlay-hint label: a plain string or a list of parts.
func hintLabel(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Value string `json:"value"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Value)
		}
		return b.String()
	}
	return ""
}

type symbolJSON struct {
	Name           string       `json:"name"`
	Kind           int          `json:"kind"`
	Range          *Range       `json:"range"`
	SelectionRange *Range       `json:"selectionRange"`
	Children       []symbolJSON `json:"children"`
	ContainerName  string       `json:"containerName"`
	Location       *struct {
		URI   string `json:"uri"`
		Range Range  `json:"range"`
	} `json:"location"`
}

// DocumentSymbols lists the declarations of one file.
func (c *Client) DocumentSymbols(ctx context.Context, path string) ([]Symbol, error) {
	if !c.DocumentSymbolsSupported() {
		return nil, nil
	}
	params := map[string]any{"textDocument": map[string]any{"uri": PathToURI(path)}}
	var raw json.RawMessage
	if err := c.request(ctx, "textDocument/documentSymbol", params, &raw); err != nil {
		return nil, err
	}
	return parseSymbols(raw, path), nil
}

// WorkspaceSymbols searches declarations across the workspace.
func (c *Client) WorkspaceSymbols(ctx context.Context, query string) ([]Symbol, error) {
	if !c.WorkspaceSymbolsSupported() {
		return nil, nil
	}
	var raw json.RawMessage
	if err := c.request(ctx, "workspace/symbol", map[string]any{"query": query}, &raw); err != nil {
		return nil, err
	}
	return parseSymbols(raw, ""), nil
}

// parseSymbols flattens DocumentSymbol (hierarchical) and SymbolInformation
// (flat with a location) responses into one list.
func parseSymbols(raw json.RawMessage, defaultPath string) []Symbol {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var items []symbolJSON
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}
	var out []Symbol
	var walk func(item symbolJSON, container string)
	walk = func(item symbolJSON, container string) {
		path := defaultPath
		full := item.Range
		r := item.SelectionRange
		if r == nil {
			r = item.Range
		}
		if item.Location != nil {
			path = URIToPath(item.Location.URI)
			r = &item.Location.Range
			full = &item.Location.Range
		}
		if path != "" && r != nil {
			name := item.ContainerName
			if name == "" {
				name = container
			}
			out = append(out, Symbol{Name: item.Name, Kind: item.Kind, Path: path, Range: *r, FullRange: full, Container: name})
		}
		for _, child := range item.Children {
			walk(child, item.Name)
		}
	}
	for _, item := range items {
		walk(item, "")
	}
	return out
}

type callItemJSON struct {
	Name           string          `json:"name"`
	Kind           int             `json:"kind"`
	URI            string          `json:"uri"`
	Range          Range           `json:"range"`
	SelectionRange Range           `json:"selectionRange"`
	Data           json.RawMessage `json:"data,omitempty"`
}

func (j callItemJSON) item() CallItem {
	return CallItem{
		Name: j.Name, Kind: j.Kind, Path: URIToPath(j.URI),
		Range: j.Range, SelectionRange: j.SelectionRange, Data: j.Data,
	}
}

func (i CallItem) wire() map[string]any {
	return map[string]any{
		"name": i.Name, "kind": i.Kind, "uri": PathToURI(i.Path),
		"range": i.Range, "selectionRange": i.SelectionRange, "data": i.Data,
	}
}

// PrepareCall resolves the callable at off.
func (c *Client) PrepareCall(ctx context.Context, path string, text []byte, off int) ([]CallItem, error) {
	if !c.CallHierarchySupported() {
		return nil, nil
	}
	var raw json.RawMessage
	if err := c.request(ctx, "textDocument/prepareCallHierarchy", documentPosition(path, PositionForOffset(text, off)), &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var items []callItemJSON
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	out := make([]CallItem, 0, len(items))
	for _, item := range items {
		out = append(out, item.item())
	}
	return out, nil
}

// IncomingCalls lists the callers of item.
func (c *Client) IncomingCalls(ctx context.Context, item CallItem) ([]CallItem, error) {
	var raw json.RawMessage
	if err := c.request(ctx, "callHierarchy/incomingCalls", map[string]any{"item": item.wire()}, &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var calls []struct {
		From callItemJSON `json:"from"`
	}
	if err := json.Unmarshal(raw, &calls); err != nil {
		return nil, err
	}
	out := make([]CallItem, 0, len(calls))
	for _, call := range calls {
		out = append(out, call.From.item())
	}
	return out, nil
}

// OutgoingCalls lists what item calls.
func (c *Client) OutgoingCalls(ctx context.Context, item CallItem) ([]CallItem, error) {
	var raw json.RawMessage
	if err := c.request(ctx, "callHierarchy/outgoingCalls", map[string]any{"item": item.wire()}, &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var calls []struct {
		To callItemJSON `json:"to"`
	}
	if err := json.Unmarshal(raw, &calls); err != nil {
		return nil, err
	}
	out := make([]CallItem, 0, len(calls))
	for _, call := range calls {
		out = append(out, call.To.item())
	}
	return out, nil
}

// SemanticTokens asks for the file's semantic tokens.
func (c *Client) SemanticTokens(ctx context.Context, path string) ([]SemanticToken, error) {
	if !c.SemanticTokensSupported() {
		return nil, nil
	}
	params := map[string]any{"textDocument": map[string]any{"uri": PathToURI(path)}}
	var raw json.RawMessage
	if err := c.request(ctx, "textDocument/semanticTokens/full", params, &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var result struct {
		Data []int `json:"data"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	data := result.Data
	out := make([]SemanticToken, 0, len(data)/5)
	line, start := 0, 0
	for i := 0; i+4 < len(data); i += 5 {
		dl, ds, length, typ := data[i], data[i+1], data[i+2], data[i+3]
		if dl > 0 {
			line += dl
			start = ds
		} else {
			start += ds
		}
		if length <= 0 || typ < 0 || typ >= len(c.semTokenTypes) {
			continue
		}
		out = append(out, SemanticToken{Line: line, Start: start, Length: length, Kind: SemanticKind(c.semTokenTypes[typ])})
	}
	return out, nil
}

// Definition resolves the symbol at off to one or more locations.
func (c *Client) Definition(ctx context.Context, path string, text []byte, off int) ([]Location, error) {
	var raw json.RawMessage
	if err := c.request(ctx, "textDocument/definition", documentPosition(path, PositionForOffset(text, off)), &raw); err != nil {
		return nil, err
	}
	return parseLocations(raw), nil
}

// References lists uses of the symbol at off.
func (c *Client) References(ctx context.Context, path string, text []byte, off int) ([]Location, error) {
	params := documentPosition(path, PositionForOffset(text, off))
	params["context"] = map[string]any{"includeDeclaration": true}
	var raw json.RawMessage
	if err := c.request(ctx, "textDocument/references", params, &raw); err != nil {
		return nil, err
	}
	return parseLocations(raw), nil
}

// Rename asks for the edits renaming the symbol at off to newName.
func (c *Client) Rename(ctx context.Context, path string, text []byte, off int, newName string) (WorkspaceEdit, error) {
	params := documentPosition(path, PositionForOffset(text, off))
	params["newName"] = newName
	var raw json.RawMessage
	if err := c.request(ctx, "textDocument/rename", params, &raw); err != nil {
		return WorkspaceEdit{}, err
	}
	return parseWorkspaceEdit(raw), nil
}

// CodeActions asks for fixes for the given range and diagnostics.
func (c *Client) CodeActions(ctx context.Context, path string, text []byte, start, end int, diagnostics []Diagnostic) ([]CodeAction, error) {
	params := map[string]any{
		"textDocument": map[string]any{"uri": PathToURI(path)},
		"range":        Range{Start: PositionForOffset(text, start), End: PositionForOffset(text, end)},
		"context":      map[string]any{"diagnostics": wireDiagnostics(diagnostics, path)},
	}
	var raw json.RawMessage
	if err := c.request(ctx, "textDocument/codeAction", params, &raw); err != nil {
		return nil, err
	}
	var items []json.RawMessage
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return nil, nil
	}
	if strings.HasPrefix(s, "{") {
		items = []json.RawMessage{raw}
	} else if json.Unmarshal(raw, &items) != nil {
		return nil, nil
	}
	out := make([]CodeAction, 0, len(items))
	for _, item := range items {
		var a struct {
			Title string `json:"title"`
			Kind  string `json:"kind"`
		}
		if json.Unmarshal(item, &a) != nil || a.Title == "" {
			continue
		}
		out = append(out, CodeAction{Title: a.Title, Kind: a.Kind, Raw: item})
	}
	return out, nil
}

// ResolveCodeAction fills in the edit of an unresolved action.
func (c *Client) ResolveCodeAction(ctx context.Context, action CodeAction) (json.RawMessage, error) {
	var raw json.RawMessage
	if err := c.request(ctx, "codeAction/resolve", json.RawMessage(action.Raw), &raw); err != nil {
		return nil, err
	}
	if len(raw) > 0 && string(raw) != "null" {
		return raw, nil
	}
	return action.Raw, nil
}

// Format asks for whole-document formatting edits.
func (c *Client) Format(ctx context.Context, path string, text []byte, tabSize int) ([]TextEdit, error) {
	params := map[string]any{
		"textDocument": map[string]any{"uri": PathToURI(path)},
		"options":      map[string]any{"tabSize": tabSize, "insertSpaces": true},
	}
	var edits []TextEdit
	if err := c.request(ctx, "textDocument/formatting", params, &edits); err != nil {
		return nil, err
	}
	return edits, nil
}

// ExecuteCommand runs a workspace command returned by a code action.
func (c *Client) ExecuteCommand(ctx context.Context, command string, arguments any) error {
	params := map[string]any{"command": command}
	if arguments != nil {
		params["arguments"] = arguments
	}
	return c.request(ctx, "workspace/executeCommand", params, nil)
}

// ApplyWorkspaceEdit applies the text edits of a workspace edit to the
// current texts. Files that are not in texts are returned for the caller to
// update on disk (or ignore).
func (e WorkspaceEdit) Apply(texts map[string][]byte) (map[string][]byte, error) {
	out := make(map[string][]byte, len(e.Changes))
	for path, edits := range e.Changes {
		text, ok := texts[path]
		if !ok {
			continue
		}
		updated, err := ApplyEdits(text, edits)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		out[path] = updated
	}
	return out, nil
}

func parseLocations(raw json.RawMessage) []Location {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return nil
	}
	var items []json.RawMessage
	if strings.HasPrefix(s, "{") {
		items = []json.RawMessage{raw}
	} else if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	out := make([]Location, 0, len(items))
	for _, item := range items {
		var loc struct {
			URI                  string `json:"uri"`
			Range                Range  `json:"range"`
			TargetURI            string `json:"targetUri"`
			TargetSelectionRange Range  `json:"targetSelectionRange"`
		}
		if json.Unmarshal(item, &loc) != nil {
			continue
		}
		path := URIToPath(loc.URI)
		if loc.TargetURI != "" {
			path = URIToPath(loc.TargetURI)
			loc.Range = loc.TargetSelectionRange
		}
		if path == "" {
			continue
		}
		out = append(out, Location{Path: path, Range: loc.Range})
	}
	return out
}

func parseWorkspaceEdit(raw json.RawMessage) WorkspaceEdit {
	edit := WorkspaceEdit{Changes: make(map[string][]TextEdit)}
	if len(raw) == 0 || string(raw) == "null" {
		return edit
	}
	var w struct {
		Changes         map[string][]TextEdit `json:"changes"`
		DocumentChanges []struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			Edits []TextEdit `json:"edits"`
		} `json:"documentChanges"`
	}
	if json.Unmarshal(raw, &w) != nil {
		return edit
	}
	for path, edits := range w.Changes {
		if p := URIToPath(path); p != "" {
			edit.Changes[p] = append(edit.Changes[p], edits...)
		}
	}
	for _, dc := range w.DocumentChanges {
		if p := URIToPath(dc.TextDocument.URI); p != "" {
			edit.Changes[p] = append(edit.Changes[p], dc.Edits...)
		}
	}
	return edit
}

func wireDiagnostics(diagnostics []Diagnostic, path string) []map[string]any {
	out := make([]map[string]any, 0, len(diagnostics))
	for _, d := range diagnostics {
		if d.Path != path {
			continue
		}
		item := map[string]any{
			"range": d.Range, "severity": d.Severity, "message": d.Message,
		}
		if d.Source != "" {
			item["source"] = d.Source
		}
		if d.Code != "" {
			item["code"] = d.Code
		}
		out = append(out, item)
	}
	return out
}

func textDocumentation(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var markup struct {
		Value string `json:"value"`
	}
	if json.Unmarshal(raw, &markup) == nil {
		return markup.Value
	}
	return ""
}

func markupText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) == nil {
		var parts []string
		for _, item := range items {
			var str string
			if json.Unmarshal(item, &str) == nil {
				parts = append(parts, str)
				continue
			}
			var marked struct {
				Value string `json:"value"`
			}
			if json.Unmarshal(item, &marked) == nil && marked.Value != "" {
				parts = append(parts, marked.Value)
			}
		}
		return strings.Join(parts, "\n")
	}
	var markup struct {
		Value string `json:"value"`
	}
	if json.Unmarshal(raw, &markup) == nil {
		return markup.Value
	}
	return ""
}
