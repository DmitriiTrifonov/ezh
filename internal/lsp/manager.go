package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/DmitriiTrifonov/ezh/internal/config"
)

// ManagerOptions configure the language servers of one session.
type ManagerOptions struct {
	Languages     map[string]config.Language
	InstallDir    string // $EZH_HOME/lsp
	Dir           string // working directory for server processes
	Context       context.Context
	OnDiagnostics func(path string, diagnostics []Diagnostic)
	OnStatus      func(language, status string)
	OnLog         func(language, message string)
}

// Manager owns one language server per language × workspace root and keeps
// the open documents synchronized with it.
type Manager struct {
	opt ManagerOptions

	mu      sync.Mutex
	clients map[string]*Client
	docs    map[string]docState
	failed  map[string]string

	diagMu sync.Mutex
	diags  map[string][]Diagnostic

	statusMu sync.Mutex
	status   map[string]string
}

type docState struct {
	language string
	root     string
	version  uint64
}

// Document is one buffer as the manager learns about it.
type Document struct {
	Path    string
	Text    string
	Version uint64
}

// NewManager creates a manager. Servers start lazily on the first document.
func NewManager(opt ManagerOptions) *Manager {
	return &Manager{
		opt:     opt,
		clients: make(map[string]*Client),
		docs:    make(map[string]docState),
		failed:  make(map[string]string),
		diags:   make(map[string][]Diagnostic),
		status:  make(map[string]string),
	}
}

// SetContext makes in-flight server starts stop when the session stops.
func (m *Manager) SetContext(ctx context.Context) {
	m.mu.Lock()
	m.opt.Context = ctx
	m.mu.Unlock()
}

func key(language, root string) string { return language + "\x00" + root }

// Update synchronizes one open document with its server, starting it when
// needed. It is safe to call from the session's LSP worker goroutine.
func (m *Manager) Update(path, text string, version uint64) {
	if path == "" {
		return
	}
	language, lang, ok := m.language(path)
	if !ok || len(lang.Command) == 0 {
		m.Close(path)
		return
	}
	root := workspaceRoot(filepath.Dir(path), lang.RootMarkers)
	k := key(language, root)

	m.mu.Lock()
	if old, ok := m.docs[path]; ok && (old.language != language || old.root != root) {
		if c := m.clients[key(old.language, old.root)]; c != nil {
			_ = c.DidClose(path)
		}
	}
	if c := m.clients[k]; c != nil && !c.Alive() {
		delete(m.clients, k)
	}
	c := m.clients[k]
	restarted := c == nil
	if c == nil {
		if reason, bad := m.failed[k]; bad {
			if _, err := m.command(lang); err != nil {
				m.mu.Unlock()
				m.setStatus(language, reason)
				return
			}
		}
		command, err := m.command(lang)
		if err != nil {
			m.failed[k] = err.Error()
			m.mu.Unlock()
			m.setStatus(language, err.Error())
			return
		}
		startCtx := m.opt.Context
		if startCtx == nil {
			startCtx = context.Background()
		}
		c, err = Start(startCtx, Options{
			Name: language, LanguageID: lang.LanguageID, Root: root,
			Command: command, Dir: m.opt.Dir, Settings: lang.Settings,
			OnDiagnostics: m.diagnostics,
			OnStatus:      func(s string) { m.setStatus(language, s) },
			OnLog: func(s string) {
				if m.opt.OnLog != nil {
					m.opt.OnLog(language, s)
				}
			},
		})
		if err != nil {
			m.failed[k] = err.Error()
			m.mu.Unlock()
			m.setStatus(language, err.Error())
			return
		}
		delete(m.failed, k)
		m.clients[k] = c
	}
	state, seen := m.docs[path]
	m.docs[path] = docState{language: language, root: root, version: version}
	m.mu.Unlock()
	m.setStatus(language, c.ServerName()+" ready")

	var err error
	if restarted || !seen || state.language != language || state.root != root {
		err = c.DidOpen(path, text, int(version))
	} else if state.version != version {
		err = c.DidChange(path, text, int(version))
	}
	if err != nil && m.opt.OnLog != nil {
		m.opt.OnLog(language, err.Error())
	}
}

// Save tells the server a document was written.
func (m *Manager) Save(path, text string) {
	m.mu.Lock()
	state, ok := m.docs[path]
	var c *Client
	if ok {
		c = m.clients[key(state.language, state.root)]
	}
	m.mu.Unlock()
	if c != nil {
		_ = c.DidSave(path, text)
	}
}

// Close sends didClose and forgets the document and its diagnostics.
func (m *Manager) Close(path string) {
	m.mu.Lock()
	state, ok := m.docs[path]
	delete(m.docs, path)
	var c *Client
	if ok {
		c = m.clients[key(state.language, state.root)]
	}
	m.mu.Unlock()
	if c != nil {
		_ = c.DidClose(path)
	}
	m.diagMu.Lock()
	delete(m.diags, path)
	m.diagMu.Unlock()
}

// CloseAll stops every language server.
func (m *Manager) CloseAll() {
	m.mu.Lock()
	clients := m.clients
	m.clients = make(map[string]*Client)
	m.docs = make(map[string]docState)
	m.mu.Unlock()
	for _, c := range clients {
		c.Close()
	}
}

// Diagnostics returns the last diagnostics for path.
func (m *Manager) Diagnostics(path string) []Diagnostic {
	m.diagMu.Lock()
	defer m.diagMu.Unlock()
	out := make([]Diagnostic, len(m.diags[path]))
	copy(out, m.diags[path])
	return out
}

// AllDiagnostics returns every diagnostic grouped by path, sorted by file
// and position.
func (m *Manager) AllDiagnostics() map[string][]Diagnostic {
	m.diagMu.Lock()
	out := make(map[string][]Diagnostic, len(m.diags))
	for path, list := range m.diags {
		cp := make([]Diagnostic, len(list))
		copy(cp, list)
		out[path] = cp
	}
	m.diagMu.Unlock()
	for _, list := range out {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Range.Start.Line != list[j].Range.Start.Line {
				return list[i].Range.Start.Line < list[j].Range.Start.Line
			}
			return list[i].Range.Start.Character < list[j].Range.Start.Character
		})
	}
	return out
}

// Status returns the last status of every language.
func (m *Manager) Status() map[string]string {
	m.statusMu.Lock()
	defer m.statusMu.Unlock()
	out := make(map[string]string, len(m.status))
	for k, v := range m.status {
		out[k] = v
	}
	return out
}

// StatusFor returns the last status of one language without copying the map.
func (m *Manager) StatusFor(language string) string {
	m.statusMu.Lock()
	defer m.statusMu.Unlock()
	return m.status[language]
}

// LanguageForPath reports the configured language name and id for path.
func (m *Manager) LanguageForPath(path string) (name, id string, ok bool) {
	name, lang, ok := m.language(path)
	if !ok {
		return "", "", false
	}
	return name, lang.LanguageID, true
}

// Completion asks for suggestions at off.
func (m *Manager) Completion(ctx context.Context, path, text string, off int) ([]CompletionItem, error) {
	c, err := m.client(path)
	if err != nil {
		return nil, err
	}
	return c.Completion(ctx, path, []byte(text), off)
}

// Hover asks for documentation at off.
func (m *Manager) Hover(ctx context.Context, path, text string, off int) (*Hover, error) {
	c, err := m.client(path)
	if err != nil {
		return nil, err
	}
	return c.Hover(ctx, path, []byte(text), off)
}

// SignatureHelp asks for the call signature at off.
func (m *Manager) SignatureHelp(ctx context.Context, path, text string, off int) (*SignatureHelp, error) {
	c, err := m.client(path)
	if err != nil {
		return nil, err
	}
	return c.SignatureHelp(ctx, path, []byte(text), off)
}

// InlayHints asks for inline hints in [start, end).
func (m *Manager) InlayHints(ctx context.Context, path, text string, start, end int) ([]InlayHint, error) {
	c, err := m.client(path)
	if err != nil {
		return nil, err
	}
	return c.InlayHints(ctx, path, []byte(text), start, end)
}

// DocumentSymbols lists declarations in one file.
func (m *Manager) DocumentSymbols(ctx context.Context, path string) ([]Symbol, error) {
	c, err := m.client(path)
	if err != nil {
		return nil, err
	}
	return c.DocumentSymbols(ctx, path)
}

// WorkspaceSymbols searches declarations across the workspace.
func (m *Manager) WorkspaceSymbols(ctx context.Context, path, query string) ([]Symbol, error) {
	c, err := m.client(path)
	if err != nil {
		return nil, err
	}
	return c.WorkspaceSymbols(ctx, query)
}

// Callers prepares the call hierarchy at off and returns incoming or outgoing
// calls for the first item.
func (m *Manager) Callers(ctx context.Context, path, text string, off int, outgoing bool) ([]CallItem, error) {
	c, err := m.client(path)
	if err != nil {
		return nil, err
	}
	items, err := c.PrepareCall(ctx, path, []byte(text), off)
	if err != nil || len(items) == 0 {
		return nil, err
	}
	if outgoing {
		return c.OutgoingCalls(ctx, items[0])
	}
	return c.IncomingCalls(ctx, items[0])
}

// SemanticTokens asks for the file's semantic tokens.
func (m *Manager) SemanticTokens(ctx context.Context, path string) ([]SemanticToken, error) {
	c, err := m.client(path)
	if err != nil {
		return nil, err
	}
	return c.SemanticTokens(ctx, path)
}

// Definition resolves the symbol at off.
func (m *Manager) Definition(ctx context.Context, path, text string, off int) ([]Location, error) {
	c, err := m.client(path)
	if err != nil {
		return nil, err
	}
	return c.Definition(ctx, path, []byte(text), off)
}

// References lists uses of the symbol at off.
func (m *Manager) References(ctx context.Context, path, text string, off int) ([]Location, error) {
	c, err := m.client(path)
	if err != nil {
		return nil, err
	}
	return c.References(ctx, path, []byte(text), off)
}

// Rename asks for edits renaming the symbol at off.
func (m *Manager) Rename(ctx context.Context, path, text string, off int, newName string) (WorkspaceEdit, error) {
	c, err := m.client(path)
	if err != nil {
		return WorkspaceEdit{}, err
	}
	return c.Rename(ctx, path, []byte(text), off, newName)
}

// CodeActions asks for fixes at off.
func (m *Manager) CodeActions(ctx context.Context, path, text string, off int, diagnostics []Diagnostic) ([]CodeAction, error) {
	c, err := m.client(path)
	if err != nil {
		return nil, err
	}
	start := WordStart([]byte(text), off)
	end := off
	for _, d := range diagnostics {
		lo := OffsetForPosition([]byte(text), d.Range.Start)
		hi := OffsetForPosition([]byte(text), d.Range.End)
		if lo <= off && off <= hi && hi > lo {
			start, end = lo, hi
			break
		}
	}
	return c.CodeActions(ctx, path, []byte(text), start, end, diagnostics)
}

// Format asks for whole-document formatting edits.
func (m *Manager) Format(ctx context.Context, path, text string, tabSize int) ([]TextEdit, error) {
	c, err := m.client(path)
	if err != nil {
		return nil, err
	}
	if tabSize < 1 {
		tabSize = 4
	}
	return c.Format(ctx, path, []byte(text), tabSize)
}

// ExecuteCommand runs a code action's command.
func (m *Manager) ExecuteCommand(ctx context.Context, path, command string, arguments any) error {
	c, err := m.client(path)
	if err != nil {
		return err
	}
	return c.ExecuteCommand(ctx, command, arguments)
}

// ApplyAction applies the edit and/or command of a raw code action.
func (m *Manager) ApplyAction(ctx context.Context, path string, action CodeAction) (WorkspaceEdit, error) {
	c, err := m.client(path)
	if err != nil {
		return WorkspaceEdit{}, err
	}
	raw := action.Raw
	var parsed struct {
		Edit    json.RawMessage `json:"edit"`
		Command *Command        `json:"command"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return WorkspaceEdit{}, err
	}
	if len(parsed.Edit) == 0 || string(parsed.Edit) == "null" {
		resolved, err := c.ResolveCodeAction(ctx, action)
		if err != nil {
			return WorkspaceEdit{}, err
		}
		if err := json.Unmarshal(resolved, &parsed); err != nil {
			return WorkspaceEdit{}, err
		}
	}
	if parsed.Command != nil {
		if err := c.ExecuteCommand(ctx, parsed.Command.Command, parsed.Command.Arguments); err != nil {
			return WorkspaceEdit{}, err
		}
	}
	return parseWorkspaceEdit(parsed.Edit), nil
}

func (m *Manager) client(path string) (*Client, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.docs[path]
	if !ok {
		return nil, errors.New("file is not open in a language server")
	}
	c := m.clients[key(state.language, state.root)]
	if c == nil {
		return nil, fmt.Errorf("language server for %s is not running", state.language)
	}
	return c, nil
}

func (m *Manager) language(path string) (string, config.Language, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	bestName, bestLen := "", 0
	for name, lang := range m.opt.Languages {
		for _, candidate := range lang.Extensions {
			if strings.EqualFold(candidate, ext) && len(candidate) > bestLen {
				bestName, bestLen = name, len(candidate)
			}
		}
	}
	if bestName == "" {
		return "", config.Language{}, false
	}
	return bestName, m.opt.Languages[bestName], true
}

func (m *Manager) command(lang config.Language) ([]string, error) {
	if len(lang.Command) == 0 {
		return nil, errors.New("no command configured")
	}
	cmd := append([]string(nil), lang.Command...)
	exe := cmd[0]
	if filepath.IsAbs(exe) {
		if _, err := os.Stat(exe); err != nil {
			return nil, fmt.Errorf("%s", exe)
		}
		return cmd, nil
	}
	if strings.ContainsRune(exe, filepath.Separator) {
		if _, err := os.Stat(exe); err != nil {
			return nil, fmt.Errorf("%s: %w", exe, err)
		}
		return cmd, nil
	}
	candidates := []string{}
	if m.opt.InstallDir != "" {
		candidates = append(candidates,
			filepath.Join(m.opt.InstallDir, "bin", exe),
			filepath.Join(m.opt.InstallDir, exe))
	}
	for _, candidate := range candidates {
		if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() {
			cmd[0] = candidate
			return cmd, nil
		}
	}
	found, err := exec.LookPath(exe)
	if err != nil {
		return nil, fmt.Errorf("%s not found in PATH; install it or set languages.<name>.command in config.toml", exe)
	}
	cmd[0] = found
	return cmd, nil
}

func (m *Manager) diagnostics(path string, list []Diagnostic) {
	m.diagMu.Lock()
	if len(list) == 0 {
		delete(m.diags, path)
	} else {
		m.diags[path] = list
	}
	m.diagMu.Unlock()
	if m.opt.OnDiagnostics != nil {
		m.opt.OnDiagnostics(path, list)
	}
}

func (m *Manager) setStatus(language, status string) {
	m.statusMu.Lock()
	if m.status[language] == status {
		m.statusMu.Unlock()
		return
	}
	m.status[language] = status
	m.statusMu.Unlock()
	if m.opt.OnStatus != nil {
		m.opt.OnStatus(language, status)
	}
}

// workspaceRoot walks up from dir to the nearest directory containing one of
// markers. It returns dir when no marker is found.
func workspaceRoot(dir string, markers []string) string {
	dir = filepath.Clean(dir)
	for current := dir; ; current = filepath.Dir(current) {
		for _, marker := range markers {
			if _, err := os.Stat(filepath.Join(current, marker)); err == nil {
				return current
			}
		}
		parent := filepath.Dir(current)
		if parent == current {
			return dir
		}
	}
}
