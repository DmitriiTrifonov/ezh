package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/DmitriiTrifonov/ezh/internal/buffer"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/lsp"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
)

// lspQueue coalesces document updates between the core goroutine and the
// language-server worker. The core never waits for a server: it only puts the
// latest text of a changed buffer into the map.
type lspQueue struct {
	mu     sync.Mutex
	docs   map[string]lsp.Document
	saves  map[string]lsp.Document
	closes map[string]bool
	wake   chan struct{}
}

func newLSPQueue() *lspQueue {
	return &lspQueue{
		docs:   make(map[string]lsp.Document),
		saves:  make(map[string]lsp.Document),
		closes: make(map[string]bool),
		wake:   make(chan struct{}, 1),
	}
}

func (q *lspQueue) put(doc lsp.Document) {
	q.mu.Lock()
	delete(q.closes, doc.Path)
	q.docs[doc.Path] = doc
	q.mu.Unlock()
	q.signal()
}

func (q *lspQueue) save(doc lsp.Document) {
	q.mu.Lock()
	delete(q.closes, doc.Path)
	q.docs[doc.Path] = doc
	q.saves[doc.Path] = doc
	q.mu.Unlock()
	q.signal()
}

func (q *lspQueue) close(path string) {
	q.mu.Lock()
	delete(q.docs, path)
	delete(q.saves, path)
	q.closes[path] = true
	q.mu.Unlock()
	q.signal()
}

func (q *lspQueue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *lspQueue) drain() ([]lsp.Document, []lsp.Document, []string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	docs := make([]lsp.Document, 0, len(q.docs))
	for _, doc := range q.docs {
		docs = append(docs, doc)
	}
	saves := make([]lsp.Document, 0, len(q.saves))
	for _, doc := range q.saves {
		saves = append(saves, doc)
	}
	closes := make([]string, 0, len(q.closes))
	for path := range q.closes {
		closes = append(closes, path)
	}
	q.docs = make(map[string]lsp.Document)
	q.saves = make(map[string]lsp.Document)
	q.closes = make(map[string]bool)
	return docs, saves, closes
}

// collectLSP runs on the core goroutine after every core call. It copies only
// buffers whose version changed and closes documents whose tabs went away.
func (s *Session) collectLSP(c *core.Core) {
	seen := make(map[string]bool)
	for _, b := range c.BufferVersions() {
		seen[b.Path] = true
		if version, ok := s.lspVersions[b.Path]; ok && version == b.Version {
			continue
		}
		_, text, err := c.BufferTextPath(b.Path)
		if err != nil {
			continue
		}
		s.lspVersions[b.Path] = b.Version
		if previous, ok := s.pluginVersions[b.Path]; !ok || previous != b.Version {
			s.pluginVersions[b.Path] = b.Version
			s.pluginChanged(b.Path, b.Version)
		}
		s.lspQueue.put(lsp.Document{Path: b.Path, Text: text, Version: b.Version})
	}
	for path := range s.lspVersions {
		if !seen[path] {
			delete(s.lspVersions, path)
			s.lspQueue.close(path)
		}
	}
	for path := range s.pluginVersions {
		if !seen[path] {
			delete(s.pluginVersions, path)
		}
	}
}

// collectSavedLSP forwards :w and buffer.save to the language servers.
func (s *Session) collectSavedLSP(c *core.Core) {
	for _, path := range c.TakeSavedPaths() {
		info, text, err := c.BufferTextPath(path)
		if err != nil {
			continue
		}
		s.lspQueue.save(lsp.Document{Path: path, Text: text, Version: info.Version})
		s.pluginSaved(path, info.Version)
	}
}

func (s *Session) serveLSP() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.quit:
			return
		case req := <-s.lspReqs:
			s.handleLSPRequest(req)
		case <-s.lspQueue.wake:
			docs, saves, closes := s.lspQueue.drain()
			for _, path := range closes {
				s.lsp.Close(path)
			}
			for _, doc := range docs {
				s.lsp.Update(doc.Path, doc.Text, doc.Version)
			}
			for _, doc := range saves {
				s.lsp.Save(doc.Path, doc.Text)
			}
		}
	}
}

func (s *Session) lspDiagnostics(path string, diagnostics []lsp.Diagnostic) {
	converted := make([]core.Diagnostic, len(diagnostics))
	for i, d := range diagnostics {
		converted[i] = core.Diagnostic{
			Path: path, Line: d.Range.Start.Line, Col: d.Range.Start.Character,
			EndLine: d.Range.End.Line, EndCol: d.Range.End.Character,
			Severity: d.Severity, Source: d.Source, Code: d.Code, Message: d.Message,
		}
	}
	if !s.run(func(c *core.Core) {
		c.SetDiagnostics(path, converted)
		s.updateLSPStatus(c)
	}) {
		return
	}
	s.broadcast(proto.MethodDiagnosticsChanged, proto.DiagnosticsChanged{
		Path: path, Diagnostics: wireDiagnostics(path, converted),
	})
}
func (s *Session) lspStatus(language, status string) {
	s.run(func(c *core.Core) {
		c.SetLSPStatusFor(language, status)
		s.updateLSPStatus(c)
	})
}

func (s *Session) lspLog(language, message string) {
	if strings.TrimSpace(message) == "" {
		return
	}
	fmt.Fprintf(os.Stderr, "ezh: lsp %s: %s\n", language, message)
}

// updateLSPStatus builds the one-line status shown for the active buffer.
// It runs on the core goroutine.
func (s *Session) updateLSPStatus(c *core.Core) {
	path := c.Doc().Path
	language, _, ok := s.lsp.LanguageForPath(path)
	if !ok {
		if s.lspStatusLang != "" {
			s.lspStatusLang, s.lspStatusText, s.lspStatusDiags = "", "", 0
			c.SetLSPStatus("")
		}
		return
	}
	status := s.lsp.StatusFor(language)
	if status == "" {
		status = "starting"
	}
	diags := c.DiagnosticCount(path)
	if language == s.lspStatusLang && status == s.lspStatusText && diags == s.lspStatusDiags {
		return
	}
	s.lspStatusLang, s.lspStatusText, s.lspStatusDiags = language, status, diags
	label := language + ": " + status
	if diags > 0 {
		label += fmt.Sprintf(" · %d problems", diags)
	}
	c.SetLSPStatus(label)
}

func (s *Session) handleLSPRequest(req core.LSPRequest) {
	ctx, cancel := context.WithTimeout(s.ctx, 20*time.Second)
	defer cancel()
	if req.Kind != core.LSPApplyAction {
		s.lsp.Update(req.Path, req.Text, req.Version)
	}
	switch req.Kind {
	case core.LSPComplete:
		items, err := s.lsp.Completion(ctx, req.Path, req.Text, req.Offset)
		if err != nil {
			s.lspFailed(err)
			return
		}
		converted := make([]core.CompletionItem, len(items))
		for i, item := range items {
			converted[i] = core.CompletionItem{
				Label: item.Label, Detail: item.Detail, Documentation: item.Documentation,
				Text: item.Text, Start: item.Start, End: item.End, Kind: item.Kind,
			}
		}
		s.run(func(c *core.Core) {
			c.ShowCompletion(req.Generation, req.Version, req.Offset, converted)
		})
	case core.LSPHover:
		hover, err := s.lsp.Hover(ctx, req.Path, req.Text, req.Offset)
		if err != nil {
			s.lspFailed(err)
			return
		}
		text := ""
		if hover != nil {
			text = hover.Text
		}
		s.run(func(c *core.Core) { c.ShowHover(text) })
	case core.LSPSignature:
		help, err := s.lsp.SignatureHelp(ctx, req.Path, req.Text, req.Offset)
		if err != nil {
			s.lspFailed(err)
			return
		}
		var sigs []core.Signature
		active, param := 0, 0
		if help != nil {
			sigs = make([]core.Signature, len(help.Signatures))
			for i, sig := range help.Signatures {
				sigs[i] = core.Signature{Label: sig.Label, Parameters: sig.Parameters}
			}
			active, param = help.Active, help.Parameter
		}
		s.run(func(c *core.Core) {
			c.ShowSignature(req.Generation, req.Version, req.Offset, sigs, active, param)
		})
	case core.LSPDefinition:
		locations, err := s.lsp.Definition(ctx, req.Path, req.Text, req.Offset)
		if err != nil {
			s.lspFailed(err)
			return
		}
		choices := s.locationChoices(locations)
		s.run(func(c *core.Core) { c.ShowLocations("Definition", choices) })
	case core.LSPReferences:
		locations, err := s.lsp.References(ctx, req.Path, req.Text, req.Offset)
		if err != nil {
			s.lspFailed(err)
			return
		}
		choices := s.locationChoices(locations)
		s.run(func(c *core.Core) { c.ShowLocations("References", choices) })
	case core.LSPRename:
		edit, err := s.lsp.Rename(ctx, req.Path, req.Text, req.Offset, req.NewName)
		if err != nil {
			s.lspFailed(err)
			return
		}
		files, edits, err := s.applyWorkspaceEdit(edit, req.Path, req.Version)
		if err != nil {
			s.lspFailed(err)
			return
		}
		s.run(func(c *core.Core) { c.ShowRenameApplied(files, edits) })
	case core.LSPCodeAction:
		actions, err := s.lsp.CodeActions(ctx, req.Path, req.Text, req.Offset, s.lsp.Diagnostics(req.Path))
		if err != nil {
			s.lspFailed(err)
			return
		}
		s.setActions(req.Path, actions)
		choices := make([]core.CodeActionChoice, len(actions))
		for i, action := range actions {
			choices[i] = core.CodeActionChoice{Title: action.Title, Kind: action.Kind, ID: i}
		}
		s.run(func(c *core.Core) { c.ShowCodeActions(choices) })
	case core.LSPApplyAction:
		action, ok := s.action(req.Path, req.ActionIndex)
		if !ok {
			s.lspFailed(errors.New("code action is no longer available"))
			return
		}
		edit, err := s.lsp.ApplyAction(ctx, req.Path, action)
		if err != nil {
			s.lspFailed(err)
			return
		}
		files, edits, err := s.applyWorkspaceEdit(edit, req.Path, req.Version)
		if err != nil {
			s.lspFailed(err)
			return
		}
		s.run(func(c *core.Core) { c.ShowCodeActionApplied(files, edits) })
	case core.LSPFormat:
		tabWidth := 4
		s.call(func(c *core.Core) any { tabWidth = c.TabWidth(); return nil })
		edits, err := s.lsp.Format(ctx, req.Path, req.Text, tabWidth)
		if err != nil {
			s.lspFailed(err)
			return
		}
		bufferEdits, err := textEditsToBuffer([]byte(req.Text), edits)
		if err != nil {
			s.lspFailed(err)
			return
		}
		var applyErr error
		s.run(func(c *core.Core) {
			if len(bufferEdits) > 0 {
				applyErr = c.ApplyLSPEdits(req.Path, req.Version, bufferEdits)
			}
		})
		if applyErr != nil {
			s.lspFailed(applyErr)
			return
		}
		if len(bufferEdits) > 0 {
			s.run(func(c *core.Core) {
				c.Info(fmt.Sprintf("formatted %s (%d edits)", filepath.Base(req.Path), len(bufferEdits)))
			})
		} else {
			s.run(func(c *core.Core) { c.Info("already formatted") })
		}
	case core.LSPInlayHints:
		// Inlay hints are optional: a server that does not support them, or a
		// file without a configured language, must not spam the status line.
		hints, err := s.lsp.InlayHints(ctx, req.Path, req.Text, 0, len(req.Text))
		if err != nil {
			return
		}
		converted := make([]core.InlayHint, len(hints))
		for i, h := range hints {
			converted[i] = core.InlayHint{
				Offset: h.Offset, Label: h.Label, Kind: h.Kind,
				PaddingLeft: h.PaddingLeft, PaddingRight: h.PaddingRight,
			}
		}
		s.run(func(c *core.Core) { c.ShowInlayHints(req.Path, req.Version, converted) })
	case core.LSPDocumentSemantics:
		// Semantic tokens are optional too; an unsupported server stays quiet.
		tokens, err := s.lsp.SemanticTokens(ctx, req.Path)
		if err != nil {
			return
		}
		converted := make([]core.SemanticToken, len(tokens))
		for i, t := range tokens {
			converted[i] = core.SemanticToken{Line: t.Line, Start: t.Start, Length: t.Length, Kind: t.Kind}
		}
		s.run(func(c *core.Core) { c.ShowSemanticTokens(req.Path, req.Version, converted) })
	case core.LSPDocumentSymbols:
		symbols, err := s.lsp.DocumentSymbols(ctx, req.Path)
		if err != nil {
			s.lspFailed(err)
			return
		}
		choices := s.symbolChoices(symbols)
		s.run(func(c *core.Core) { c.ShowSymbols("Symbols", choices) })
	case core.LSPStructureSymbols:
		// Optional background refresh: a server without documentSymbol
		// support stays quiet instead of failing the status line.
		symbols, err := s.lsp.DocumentSymbols(ctx, req.Path)
		if err != nil {
			return
		}
		text := []byte(req.Text)
		if len(text) == 0 {
			if data, readErr := os.ReadFile(req.Path); readErr == nil {
				text = data
			}
		}
		converted := make([]core.OutlineSymbol, 0, len(symbols))
		for _, sym := range symbols {
			full := sym.Range
			if sym.FullRange != nil {
				full = *sym.FullRange
			}
			line, col := sym.Range.Start.Line, sym.Range.Start.Character
			endLine, endCol := full.End.Line, full.End.Character
			if len(text) > 0 {
				l1, c1 := positionLineCol(text, sym.Range.Start)
				l2, c2 := positionLineCol(text, full.End)
				line, col = l1-1, c1-1
				endLine, endCol = l2-1, c2-1
			}
			converted = append(converted, core.OutlineSymbol{
				Name: sym.Name, Kind: symbolKindName(sym.Kind), Path: sym.Path,
				Line: line, Col: col,
				EndLine: endLine, EndCol: endCol,
				Container: sym.Container,
			})
		}
		s.run(func(c *core.Core) { c.ShowStructureSymbols(req.Path, req.Version, converted) })
	case core.LSPWorkspaceSymbols:
		symbols, err := s.lsp.WorkspaceSymbols(ctx, req.Path, req.Query)
		if err != nil {
			s.lspFailed(err)
			return
		}
		choices := s.symbolChoices(symbols)
		s.run(func(c *core.Core) { c.ShowSymbols("Workspace Symbols", choices) })
	case core.LSPCallers:
		outgoing := req.Query == "out"
		calls, err := s.lsp.Callers(ctx, req.Path, req.Text, req.Offset, outgoing)
		if err != nil {
			s.lspFailed(err)
			return
		}
		choices := s.callChoices(calls)
		title := "Callers"
		if outgoing {
			title = "Calls"
		}
		s.run(func(c *core.Core) { c.ShowLocations(title, choices) })
	}
}

// callChoices converts call-hierarchy items to palette entries.
func (s *Session) callChoices(items []lsp.CallItem) []core.LocationChoice {
	files := make(map[string][]byte)
	out := make([]core.LocationChoice, 0, len(items))
	for _, item := range items {
		text, ok := files[item.Path]
		if !ok {
			text, _ = os.ReadFile(item.Path)
			files[item.Path] = text
		}
		line, col := item.SelectionRange.Start.Line+1, item.SelectionRange.Start.Character+1
		if text != nil {
			line, col = positionLineCol(text, item.SelectionRange.Start)
		}
		out = append(out, core.LocationChoice{
			Path: item.Path, Line: line, Col: col,
			Label: fmt.Sprintf("%s  %s:%d  %s", item.Name, filepath.Base(item.Path), line, symbolKindName(item.Kind)),
		})
	}
	return out
}

// symbolChoices converts LSP symbols to palette entries, reading each file at
// most once to translate UTF-16 columns.
func (s *Session) symbolChoices(symbols []lsp.Symbol) []core.SymbolChoice {
	files := make(map[string][]byte)
	out := make([]core.SymbolChoice, 0, len(symbols))
	for _, sym := range symbols {
		text, ok := files[sym.Path]
		if !ok {
			text, _ = os.ReadFile(sym.Path)
			files[sym.Path] = text
		}
		line, col := sym.Range.Start.Line+1, sym.Range.Start.Character+1
		if text != nil {
			line, col = positionLineCol(text, sym.Range.Start)
		}
		out = append(out, core.SymbolChoice{
			Name: sym.Name, Kind: symbolKindName(sym.Kind), Path: sym.Path,
			Line: line, Col: col, Container: sym.Container,
		})
	}
	return out
}

// symbolKindName maps the LSP SymbolKind numbers to short labels.
func symbolKindName(kind int) string {
	switch kind {
	case 1:
		return "file"
	case 2:
		return "module"
	case 3:
		return "namespace"
	case 4:
		return "package"
	case 5:
		return "class"
	case 6:
		return "method"
	case 7:
		return "property"
	case 8:
		return "field"
	case 9:
		return "constructor"
	case 10:
		return "enum"
	case 11:
		return "interface"
	case 12:
		return "function"
	case 13:
		return "variable"
	case 14:
		return "constant"
	case 15:
		return "string"
	case 16:
		return "number"
	case 17:
		return "boolean"
	case 18:
		return "array"
	case 19:
		return "object"
	case 20:
		return "key"
	case 21:
		return "null"
	case 22:
		return "enum member"
	case 23:
		return "struct"
	case 24:
		return "event"
	case 25:
		return "operator"
	case 26:
		return "type parameter"
	}
	return "symbol"
}

func (s *Session) lspFailed(err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		err = errors.New("language server timed out")
	}
	s.run(func(c *core.Core) { c.Warn("lsp: " + err.Error()) })
}

func (s *Session) setActions(path string, actions []lsp.CodeAction) {
	s.lspActionsMu.Lock()
	s.lspActions = actions
	s.lspActionPath = path
	s.lspActionsMu.Unlock()
}

func (s *Session) action(path string, index int) (lsp.CodeAction, bool) {
	s.lspActionsMu.Lock()
	defer s.lspActionsMu.Unlock()
	if path != "" && s.lspActionPath != "" && path != s.lspActionPath {
		return lsp.CodeAction{}, false
	}
	if index < 0 || index >= len(s.lspActions) {
		return lsp.CodeAction{}, false
	}
	return s.lspActions[index], true
}

// locationChoices converts LSP locations to 1-based line and byte columns
// that core.RevealPath understands.
func (s *Session) locationChoices(locations []lsp.Location) []core.LocationChoice {
	out := make([]core.LocationChoice, 0, len(locations))
	for _, loc := range locations {
		line, col := loc.Range.Start.Line+1, loc.Range.Start.Character+1
		text, err := os.ReadFile(loc.Path)
		if err == nil {
			line, col = positionLineCol(text, loc.Range.Start)
		}
		out = append(out, core.LocationChoice{
			Path: loc.Path, Line: line, Col: col,
			Label: fmt.Sprintf("%s:%d:%d", filepath.Base(loc.Path), line, col),
		})
	}
	return out
}

func positionLineCol(text []byte, p lsp.Position) (line, col int) {
	start := offsetForLine(text, p.Line)
	end := len(text)
	if i := bytes.IndexByte(text[start:], '\n'); i >= 0 {
		end = start + i
	}
	off := lsp.OffsetForPosition(text, p)
	line = p.Line + 1
	col = utf8.RuneCount(text[start:min(off, end)]) + 1
	return line, col
}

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

// applyWorkspaceEdit applies every file edit of a rename or code action. Open
// buffers go through the core as one undo step; closed files are updated on
// disk with the same atomic replace :w uses.
func (s *Session) applyWorkspaceEdit(edit lsp.WorkspaceEdit, activePath string, activeVersion uint64) (files, edits int, err error) {
	paths := make([]string, 0, len(edit.Changes))
	for path := range edit.Changes {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		fileEdits := edit.Changes[path]
		if len(fileEdits) == 0 {
			continue
		}
		var (
			text    []byte
			version uint64
			open    bool
		)
		info, content, rerr := s.bufferText(path)
		if rerr == nil {
			text, version, open = []byte(content), info.Version, true
		} else {
			data, derr := os.ReadFile(path)
			if derr != nil {
				return files, edits, derr
			}
			text = data
		}
		if open && path == activePath && activeVersion != 0 && version != activeVersion {
			return files, edits, fmt.Errorf("%w: the buffer changed during the request", buffer.ErrStale)
		}
		updated, aerr := lsp.ApplyEdits(text, fileEdits)
		if aerr != nil {
			return files, edits, aerr
		}
		if open {
			diff := singleEdit(text, updated)
			var applyErr error
			s.run(func(c *core.Core) {
				applyErr = c.ApplyLSPEdits(path, version, []buffer.Edit{diff})
			})
			if applyErr != nil {
				return files, edits, applyErr
			}
		} else if aerr := writeFileAtomic(path, updated); aerr != nil {
			return files, edits, aerr
		}
		files++
		edits += len(fileEdits)
	}
	return files, edits, nil
}

func (s *Session) bufferText(path string) (core.BufferInfo, string, error) {
	var (
		info core.BufferInfo
		text string
		err  error
	)
	if !s.run(func(c *core.Core) {
		info, text, err = c.BufferTextPath(path)
	}) {
		return core.BufferInfo{}, "", errors.New("session is stopping")
	}
	return info, text, err
}

func textEditsToBuffer(text []byte, edits []lsp.TextEdit) ([]buffer.Edit, error) {
	out := make([]buffer.Edit, 0, len(edits))
	for _, e := range edits {
		start := lsp.OffsetForPosition(text, e.Range.Start)
		end := lsp.OffsetForPosition(text, e.Range.End)
		if start > end {
			return nil, fmt.Errorf("lsp: reversed edit %d..%d", start, end)
		}
		out = append(out, buffer.Edit{Start: start, End: end, Text: []byte(e.NewText)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	for i := 1; i < len(out); i++ {
		if out[i].Start < out[i-1].End {
			return nil, fmt.Errorf("lsp: overlapping edits")
		}
	}
	return out, nil
}

func singleEdit(old, new []byte) buffer.Edit {
	if bytes.Equal(old, new) {
		return buffer.Edit{}
	}
	p := 0
	for p < len(old) && p < len(new) && old[p] == new[p] {
		p++
	}
	for p > 0 && p < len(old) && !utf8.RuneStart(old[p]) {
		p--
	}
	s := 0
	for s < len(old)-p && s < len(new)-p && old[len(old)-1-s] == new[len(new)-1-s] {
		s++
	}
	for s > 0 && !utf8.RuneStart(old[len(old)-s]) {
		s--
	}
	return buffer.Edit{Start: p, End: len(old) - s, Text: bytes.Clone(new[p : len(new)-s])}
}

func writeFileAtomic(path string, data []byte) error {
	target := path
	if t, err := filepath.EvalSymlinks(target); err == nil {
		target = t
	}
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(target); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".ezh-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), target)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

func wireDiagnostics(path string, diagnostics []core.Diagnostic) []proto.LSPDiagnostic {
	out := make([]proto.LSPDiagnostic, len(diagnostics))
	for i, d := range diagnostics {
		out[i] = proto.LSPDiagnostic{
			Path: path, Line: d.Line + 1, Col: d.Col + 1,
			EndLine: d.EndLine + 1, EndCol: d.EndCol + 1,
			Severity: d.Severity, Source: d.Source, Code: d.Code, Message: d.Message,
		}
	}
	return out
}

// registerLSP installs the Core API methods agents use to read diagnostics
// and ask the same language servers the editor uses.
func (s *Session) registerLSP(m *rpc.Mux) {
	m.Handle(proto.MethodLSPDiagnostics, func(_ context.Context, data json.RawMessage) (any, *rpc.Error) {
		var in proto.LSPDiagnosticsParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		path := s.resolvePath(in.Path)
		result := proto.LSPDiagnosticsResult{
			Diagnostics: []proto.LSPDiagnostic{},
			Servers:     []proto.LSPServerInfo{},
		}
		if path != "" {
			for _, d := range s.lsp.Diagnostics(path) {
				converted := wireDiagnostics(path, []core.Diagnostic{{
					Line: d.Range.Start.Line, Col: d.Range.Start.Character,
					EndLine: d.Range.End.Line, EndCol: d.Range.End.Character,
					Severity: d.Severity, Source: d.Source, Code: d.Code, Message: d.Message,
				}})
				result.Diagnostics = append(result.Diagnostics, converted...)
			}
		} else {
			for file, list := range s.lsp.AllDiagnostics() {
				result.Diagnostics = append(result.Diagnostics, wireLSPDiagnostics(file, list)...)
			}
			sort.SliceStable(result.Diagnostics, func(i, j int) bool {
				if result.Diagnostics[i].Path != result.Diagnostics[j].Path {
					return result.Diagnostics[i].Path < result.Diagnostics[j].Path
				}
				return result.Diagnostics[i].Line < result.Diagnostics[j].Line
			})
		}
		for language, status := range s.lsp.Status() {
			result.Servers = append(result.Servers, proto.LSPServerInfo{Language: language, Status: status})
		}
		sort.SliceStable(result.Servers, func(i, j int) bool { return result.Servers[i].Language < result.Servers[j].Language })
		return result, nil
	})

	m.Handle(proto.MethodLSPHover, func(ctx context.Context, data json.RawMessage) (any, *rpc.Error) {
		_, path, text, off, rerr := s.lspPosition(data)
		if rerr != nil {
			return nil, rerr
		}
		hover, err := s.lsp.Hover(ctx, path, text, off)
		if err != nil {
			return nil, rpc.InvalidParams(err)
		}
		out := proto.LSPHoverResult{}
		if hover != nil {
			out.Text = hover.Text
		}
		return out, nil
	})

	m.Handle(proto.MethodLSPDefinition, func(ctx context.Context, data json.RawMessage) (any, *rpc.Error) {
		_, path, text, off, rerr := s.lspPosition(data)
		if rerr != nil {
			return nil, rerr
		}
		locations, err := s.lsp.Definition(ctx, path, text, off)
		if err != nil {
			return nil, rpc.InvalidParams(err)
		}
		return s.wireLocations(locations), nil
	})

	m.Handle(proto.MethodLSPReferences, func(ctx context.Context, data json.RawMessage) (any, *rpc.Error) {
		_, path, text, off, rerr := s.lspPosition(data)
		if rerr != nil {
			return nil, rerr
		}
		locations, err := s.lsp.References(ctx, path, text, off)
		if err != nil {
			return nil, rpc.InvalidParams(err)
		}
		return s.wireLocations(locations), nil
	})

	m.Handle(proto.MethodLSPRename, func(ctx context.Context, data json.RawMessage) (any, *rpc.Error) {
		var in proto.LSPRenameParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		path := s.resolvePath(in.Path)
		info, text, err := s.bufferText(path)
		if err != nil {
			return nil, rpc.InvalidParams(err)
		}
		s.lsp.Update(path, text, info.Version)
		off := offsetAtLineCol([]byte(text), in.Line, in.Col)
		edit, err := s.lsp.Rename(ctx, path, text, off, in.NewName)
		if err != nil {
			return nil, rpc.InvalidParams(err)
		}
		files, edits, err := s.applyWorkspaceEdit(edit, path, info.Version)
		if err != nil {
			return nil, rpc.InvalidParams(err)
		}
		return proto.LSPRenameResult{Files: files, Edits: edits}, nil
	})

	m.Handle(proto.MethodLSPCodeActions, func(ctx context.Context, data json.RawMessage) (any, *rpc.Error) {
		var in proto.LSPCodeActionsParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		path := s.resolvePath(in.Path)
		info, text, err := s.bufferText(path)
		if err != nil {
			return nil, rpc.InvalidParams(err)
		}
		s.lsp.Update(path, text, info.Version)
		off := offsetAtLineCol([]byte(text), in.Line, in.Col)
		actions, err := s.lsp.CodeActions(ctx, path, text, off, s.lsp.Diagnostics(path))
		if err != nil {
			return nil, rpc.InvalidParams(err)
		}
		s.setActions(path, actions)
		out := proto.LSPCodeActionsResult{Actions: make([]proto.LSPCodeAction, len(actions))}
		for i, action := range actions {
			out.Actions[i] = proto.LSPCodeAction{ID: i, Title: action.Title, Kind: action.Kind}
		}
		return out, nil
	})

	m.Handle(proto.MethodLSPApplyCodeAction, func(ctx context.Context, data json.RawMessage) (any, *rpc.Error) {
		var in proto.LSPApplyCodeActionParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		path := s.resolvePath(in.Path)
		action, ok := s.action(path, in.ID)
		if !ok {
			return nil, rpc.InvalidParams(errors.New("unknown code action"))
		}
		info, _, err := s.bufferText(path)
		if err != nil {
			return nil, rpc.InvalidParams(err)
		}
		edit, err := s.lsp.ApplyAction(ctx, path, action)
		if err != nil {
			return nil, rpc.InvalidParams(err)
		}
		files, edits, err := s.applyWorkspaceEdit(edit, path, info.Version)
		if err != nil {
			return nil, rpc.InvalidParams(err)
		}
		return proto.LSPRenameResult{Files: files, Edits: edits}, nil
	})
}

func (s *Session) lspPosition(data json.RawMessage) (proto.LSPPositionParams, string, string, int, *rpc.Error) {
	var in proto.LSPPositionParams
	if err := json.Unmarshal(data, &in); err != nil {
		return in, "", "", 0, rpc.InvalidParams(err)
	}
	path := s.resolvePath(in.Path)
	if path == "" {
		return in, "", "", 0, rpc.InvalidParams(errors.New("no active buffer"))
	}
	info, text, err := s.bufferText(path)
	if err != nil {
		return in, "", "", 0, rpc.InvalidParams(err)
	}
	s.lsp.Update(path, text, info.Version)
	off := offsetAtLineCol([]byte(text), in.Line, in.Col)
	return in, path, text, off, nil
}

func (s *Session) wireLocations(locations []lsp.Location) proto.LSPLocationsResult {
	out := proto.LSPLocationsResult{Locations: make([]proto.LSPLocation, 0, len(locations))}
	for _, loc := range locations {
		line, col, endLine, endCol := loc.Range.Start.Line+1, loc.Range.Start.Character+1, loc.Range.End.Line+1, loc.Range.End.Character+1
		if data, err := os.ReadFile(loc.Path); err == nil {
			line, col = positionLineCol(data, loc.Range.Start)
			endLine, endCol = positionLineCol(data, loc.Range.End)
		}
		out.Locations = append(out.Locations, proto.LSPLocation{
			Path: loc.Path, Line: line, Col: col, EndLine: endLine, EndCol: endCol,
		})
	}
	return out
}

func (s *Session) resolvePath(path string) string {
	if path == "" {
		if v, ok := s.call(func(c *core.Core) any { return c.Doc().Path }); ok {
			if p, _ := v.(string); p != "" {
				return p
			}
		}
		return ""
	}
	if !filepath.IsAbs(path) {
		if abs, err := filepath.Abs(path); err == nil {
			return abs
		}
	}
	return path
}

func offsetAtLineCol(text []byte, line, col int) int {
	line = max(line, 1) - 1
	start := offsetForLine(text, line)
	end := len(text)
	if i := bytes.IndexByte(text[start:], '\n'); i >= 0 {
		end = start + i
	}
	off := start
	for col = max(col, 1) - 1; col > 0 && off < end; col-- {
		_, n := utf8.DecodeRune(text[off:])
		off += n
	}
	return off
}

func wireLSPDiagnostics(path string, diagnostics []lsp.Diagnostic) []proto.LSPDiagnostic {
	out := make([]proto.LSPDiagnostic, len(diagnostics))
	for i, d := range diagnostics {
		out[i] = proto.LSPDiagnostic{
			Path: path, Line: d.Range.Start.Line + 1, Col: d.Range.Start.Character + 1,
			EndLine: d.Range.End.Line + 1, EndCol: d.Range.End.Character + 1,
			Severity: d.Severity, Source: d.Source, Code: d.Code, Message: d.Message,
		}
	}
	return out
}
