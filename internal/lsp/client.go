package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Options configure one language server process.
type Options struct {
	Name          string // language name, "go"
	LanguageID    string // LSP language id, "go"
	Root          string // workspace root
	Command       []string
	Dir           string
	Env           []string // extra environment entries
	Settings      map[string]any
	OnDiagnostics func(path string, diagnostics []Diagnostic)
	OnStatus      func(status string)
	OnLog         func(message string)
}

// Client is one initialized language server.
type Client struct {
	opt    Options
	rootID string

	cmd   *exec.Cmd
	stdin io.WriteCloser

	mu      sync.Mutex
	wmu     sync.Mutex
	nextID  int64
	pending map[int64]chan response
	docs    map[string]string
	closed  bool
	done    chan struct{}
	exited  chan struct{}

	serverName    string
	caps          serverCapabilities
	semTokenTypes []string
	stderr        tailBuffer
	closeOnce     sync.Once
}

type response struct {
	result json.RawMessage
	err    *rpcError
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type serverCapabilities struct {
	PositionEncoding           string          `json:"positionEncoding"`
	CompletionProvider         json.RawMessage `json:"completionProvider"`
	HoverProvider              json.RawMessage `json:"hoverProvider"`
	DefinitionProvider         json.RawMessage `json:"definitionProvider"`
	ReferencesProvider         json.RawMessage `json:"referencesProvider"`
	RenameProvider             json.RawMessage `json:"renameProvider"`
	CodeActionProvider         json.RawMessage `json:"codeActionProvider"`
	DocumentFormattingProvider json.RawMessage `json:"documentFormattingProvider"`
	SignatureHelpProvider      json.RawMessage `json:"signatureHelpProvider"`
	InlayHintProvider          json.RawMessage `json:"inlayHintProvider"`
	DocumentSymbolProvider     json.RawMessage `json:"documentSymbolProvider"`
	WorkspaceSymbolProvider    json.RawMessage `json:"workspaceSymbolProvider"`
	CallHierarchyProvider      json.RawMessage `json:"callHierarchyProvider"`
	SemanticTokensProvider     json.RawMessage `json:"semanticTokensProvider"`
}

func (c serverCapabilities) has(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "false" && s != "null"
}

// SignatureHelpSupported reports whether the server handles signature help.
func (c *Client) SignatureHelpSupported() bool { return c.caps.has(c.caps.SignatureHelpProvider) }

// InlayHintsSupported reports whether the server handles inlay hints.
func (c *Client) InlayHintsSupported() bool { return c.caps.has(c.caps.InlayHintProvider) }

// DocumentSymbolsSupported reports whether the server lists document symbols.
func (c *Client) DocumentSymbolsSupported() bool {
	return c.caps.has(c.caps.DocumentSymbolProvider)
}

// WorkspaceSymbolsSupported reports whether the server searches workspace symbols.
func (c *Client) WorkspaceSymbolsSupported() bool {
	return c.caps.has(c.caps.WorkspaceSymbolProvider)
}

// CallHierarchySupported reports whether the server supports call hierarchy.
func (c *Client) CallHierarchySupported() bool {
	return c.caps.has(c.caps.CallHierarchyProvider)
}

// SemanticTokensSupported reports whether the server provides semantic tokens.
func (c *Client) SemanticTokensSupported() bool { return len(c.semTokenTypes) > 0 }

// Start launches the server, performs initialize/initialized and returns a
// ready client. The process is killed on Close.
func Start(ctx context.Context, opt Options) (*Client, error) {
	if len(opt.Command) == 0 {
		return nil, errors.New("lsp: empty server command")
	}
	c := &Client{
		opt:     opt,
		rootID:  PathToURI(opt.Root),
		pending: make(map[int64]chan response),
		docs:    make(map[string]string),
		done:    make(chan struct{}),
		exited:  make(chan struct{}),
	}
	cmd := exec.Command(opt.Command[0], opt.Command[1:]...)
	cmd.Dir = opt.Dir
	cmd.Env = append(os.Environ(), opt.Env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return nil, err
	}
	cmd.Stderr = &c.stderr
	if err := cmd.Start(); err != nil {
		stdin.Close()
		return nil, err
	}
	c.cmd, c.stdin = cmd, stdin
	go c.readLoop(stdout)
	go func() {
		_ = cmd.Wait()
		close(c.exited)
		c.failAll(errors.New("language server exited"))
	}()

	initCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var result initializeResult
	if err := c.request(initCtx, "initialize", c.initializeParams(), &result); err != nil {
		c.Close()
		return nil, fmt.Errorf("initialize %s: %w%s", opt.Name, err, c.stderrSuffix())
	}
	c.caps = result.Capabilities
	if c.caps.has(c.caps.SemanticTokensProvider) {
		var opts struct {
			Legend struct {
				TokenTypes []string `json:"tokenTypes"`
			} `json:"legend"`
		}
		if json.Unmarshal(c.caps.SemanticTokensProvider, &opts) == nil {
			c.semTokenTypes = opts.Legend.TokenTypes
		}
	}
	if result.ServerInfo != nil && result.ServerInfo.Name != "" {
		c.serverName = result.ServerInfo.Name
	}
	if err := c.notify("initialized", struct{}{}); err != nil {
		c.Close()
		return nil, err
	}
	if c.opt.OnStatus != nil {
		name := c.serverName
		if name == "" {
			name = opt.Command[0]
		}
		c.opt.OnStatus(name + " ready")
	}
	return c, nil
}

// ServerName is the name the server reported, or the command.
func (c *Client) ServerName() string {
	if c.serverName != "" {
		return c.serverName
	}
	return c.opt.Command[0]
}

// Capabilities reports whether the server supports the features the editor
// asks for.
func (c *Client) Capabilities() (completion, hover, definition, references, rename, codeAction, format bool) {
	c.mu.Lock()
	caps := c.caps
	c.mu.Unlock()
	return caps.has(caps.CompletionProvider), caps.has(caps.HoverProvider),
		caps.has(caps.DefinitionProvider), caps.has(caps.ReferencesProvider),
		caps.has(caps.RenameProvider), caps.has(caps.CodeActionProvider),
		caps.has(caps.DocumentFormattingProvider)
}

type initializeResult struct {
	Capabilities serverCapabilities `json:"capabilities"`
	ServerInfo   *struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"serverInfo"`
}

func (c *Client) initializeParams() map[string]any {
	folders := []map[string]any{{"uri": c.rootID, "name": c.opt.Name}}
	settings := c.opt.Settings
	if settings == nil {
		settings = map[string]any{}
	}
	return map[string]any{
		"processId":             os.Getpid(),
		"clientInfo":            map[string]string{"name": "ezh", "version": "dev"},
		"rootUri":               c.rootID,
		"rootPath":              c.opt.Root,
		"workspaceFolders":      folders,
		"initializationOptions": settings,
		"capabilities": map[string]any{
			"workspace": map[string]any{
				"applyEdit":        true,
				"workspaceEdit":    map[string]any{"documentChanges": true},
				"configuration":    true,
				"workspaceFolders": true,
			},
			"textDocument": map[string]any{
				"synchronization": map[string]any{"dynamicRegistration": false, "didSave": true},
				"completion": map[string]any{
					"dynamicRegistration": false,
					"completionItem": map[string]any{
						"snippetSupport":       false,
						"documentationFormat":  []string{"plaintext", "markdown"},
						"insertReplaceSupport": true,
					},
				},
				"hover":      map[string]any{"contentFormat": []string{"plaintext", "markdown"}},
				"definition": map[string]any{"linkSupport": true},
				"references": map[string]any{},
				"rename":     map[string]any{"prepareSupport": true},
				"codeAction": map[string]any{
					"codeActionLiteralSupport": map[string]any{
						"codeActionKind": map[string]any{"valueSet": []string{"", "quickfix", "refactor", "source"}},
					},
					"isPreferredSupport": true,
				},
				"formatting":         map[string]any{},
				"publishDiagnostics": map[string]any{"relatedInformation": true, "versionSupport": true},
			},
			"window": map[string]any{"workDoneProgress": true},
		},
	}
}

func (c *Client) readLoop(r io.Reader) {
	defer c.failAll(errors.New("language server closed its output"))
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		body, err := readFrame(br)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				c.log("protocol: " + err.Error())
			}
			return
		}
		var msg rpcMessage
		if err := json.Unmarshal(body, &msg); err != nil {
			c.log("protocol: invalid JSON: " + err.Error())
			continue
		}
		if msg.Method != "" {
			c.handleServerMessage(&msg)
			continue
		}
		var id int64
		if err := json.Unmarshal(msg.ID, &id); err != nil {
			continue
		}
		c.mu.Lock()
		ch := c.pending[id]
		delete(c.pending, id)
		c.mu.Unlock()
		if ch != nil {
			ch <- response{result: msg.Result, err: msg.Error}
		}
	}
}

func readFrame(r *bufio.Reader) ([]byte, error) {
	length := -1
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || n < 0 || n > 64<<20 {
				return nil, fmt.Errorf("lsp: bad Content-Length %q", value)
			}
			length = n
		}
	}
	if length < 0 {
		return nil, errors.New("lsp: message without Content-Length")
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	return body, nil
}

func (c *Client) handleServerMessage(msg *rpcMessage) {
	switch msg.Method {
	case "textDocument/publishDiagnostics":
		var p struct {
			URI         string          `json:"uri"`
			Diagnostics []lspDiagnostic `json:"diagnostics"`
		}
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return
		}
		path := URIToPath(p.URI)
		if path == "" {
			return
		}
		out := make([]Diagnostic, 0, len(p.Diagnostics))
		for _, d := range p.Diagnostics {
			out = append(out, Diagnostic{
				Path: path, Range: d.Range, Severity: d.Severity,
				Code: d.code(), Source: d.Source, Message: d.Message,
			})
		}
		if c.opt.OnDiagnostics != nil {
			c.opt.OnDiagnostics(path, out)
		}
	case "window/showMessage":
		var p struct {
			Type    int    `json:"type"`
			Message string `json:"message"`
		}
		if json.Unmarshal(msg.Params, &p) == nil && p.Message != "" {
			c.log(p.Message)
		}
	case "window/logMessage":
		var p struct {
			Type    int    `json:"type"`
			Message string `json:"message"`
		}
		// Log messages are verbose (gopls logs every package load); keep
		// only errors and warnings, which explain a broken server.
		if json.Unmarshal(msg.Params, &p) == nil && p.Message != "" && p.Type <= 2 {
			c.log(p.Message)
		}
	case "workspace/configuration":
		var p struct {
			Items []struct {
				Section string `json:"section"`
			} `json:"items"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		out := make([]any, len(p.Items))
		for i := range out {
			out[i] = c.opt.Settings
		}
		c.reply(msg.ID, out)
	case "client/registerCapability", "client/unregisterCapability", "window/workDoneProgress/create":
		c.reply(msg.ID, nil)
	case "workspace/applyEdit":
		// Servers rarely ask; the editor applies edits from request results,
		// so report that this one was not applied instead of guessing.
		c.reply(msg.ID, map[string]any{"applied": false, "failureReason": "apply edits from the editor"})
	default:
		if len(msg.ID) > 0 {
			c.replyError(msg.ID, -32601, "method not supported: "+msg.Method)
		}
	}
}

type lspDiagnostic struct {
	Range    Range           `json:"range"`
	Severity int             `json:"severity"`
	Code     json.RawMessage `json:"code"`
	Source   string          `json:"source"`
	Message  string          `json:"message"`
}

func (d lspDiagnostic) code() string {
	if len(d.Code) == 0 || string(d.Code) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(d.Code, &s) == nil {
		return s
	}
	return string(d.Code)
}

func (c *Client) reply(id json.RawMessage, result any) {
	if len(id) == 0 {
		return
	}
	_ = c.write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (c *Client) replyError(id json.RawMessage, code int, message string) {
	if len(id) == 0 {
		return
	}
	_ = c.write(map[string]any{
		"jsonrpc": "2.0", "id": id,
		"error": map[string]any{"code": code, "message": message},
	})
}

func (c *Client) notify(method string, params any) error {
	return c.write(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (c *Client) request(ctx context.Context, method string, params any, out any) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errors.New("language server is closed")
	}
	c.nextID++
	id := c.nextID
	ch := make(chan response, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	if err := c.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return err
	}
	select {
	case resp := <-ch:
		if resp.err != nil {
			return resp.err
		}
		if out == nil || len(resp.result) == 0 || string(resp.result) == "null" {
			return nil
		}
		return json.Unmarshal(resp.result, out)
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	case <-c.done:
		return errors.New("language server closed")
	}
}

func (c *Client) write(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return errors.New("language server is closed")
	}
	if _, err := fmt.Fprintf(c.stdin, "Content-Length: %d\r\n\r\n", len(data)); err != nil {
		return err
	}
	_, err = c.stdin.Write(data)
	return err
}

func (c *Client) failAll(err error) {
	c.mu.Lock()
	wasOpen := !c.closed
	if wasOpen {
		c.closed = true
		close(c.done)
	}
	pending := c.pending
	c.pending = make(map[int64]chan response)
	c.mu.Unlock()
	for _, ch := range pending {
		select {
		case ch <- response{err: &rpcError{Message: err.Error()}}:
		default:
		}
	}
	if wasOpen && c.opt.OnStatus != nil {
		c.opt.OnStatus("server exited")
	}
}

// Close shuts the server down, waiting briefly for a clean exit.
func (c *Client) Close() {
	c.closeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		_ = c.request(ctx, "shutdown", nil, nil)
		cancel()
		_ = c.notify("exit", nil)
		c.failAll(errors.New("closed"))
		c.wmu.Lock()
		_ = c.stdin.Close()
		c.wmu.Unlock()
		if c.cmd != nil && c.cmd.Process != nil {
			select {
			case <-c.exited:
			case <-time.After(time.Second):
				_ = c.cmd.Process.Kill()
				<-c.exited
			}
		}
	})
}

// Alive reports whether the process still has its output open.
func (c *Client) Alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

// DidOpen tells the server about a newly opened document.
func (c *Client) DidOpen(path, text string, version int) error {
	c.mu.Lock()
	c.docs[path] = text
	c.mu.Unlock()
	return c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri": PathToURI(path), "languageId": c.opt.LanguageID,
			"version": version, "text": text,
		},
	})
}

// DidChange sends the smallest single edit between the previous text and
// text. The LSP range is computed on the old text, as the spec requires.
func (c *Client) DidChange(path, text string, version int) error {
	c.mu.Lock()
	old, ok := c.docs[path]
	c.docs[path] = text
	c.mu.Unlock()
	if !ok {
		return c.DidOpen(path, text, version)
	}
	start, end, replacement, changed := textDiff(old, text)
	if !changed {
		return nil
	}
	oldBytes := []byte(old)
	return c.notify("textDocument/didChange", map[string]any{
		"textDocument": map[string]any{"uri": PathToURI(path), "version": version},
		"contentChanges": []map[string]any{{
			"range": Range{
				Start: PositionForOffset(oldBytes, start),
				End:   PositionForOffset(oldBytes, end),
			},
			"text": replacement,
		}},
	})
}

func textDiff(old, new string) (start, end int, text string, changed bool) {
	if old == new {
		return 0, 0, "", false
	}
	p := 0
	for p < len(old) && p < len(new) && old[p] == new[p] {
		p++
	}
	for p > 0 && p < len(old) && !utf8.RuneStart(old[p]) {
		p--
	}
	for p > 0 && p < len(new) && !utf8.RuneStart(new[p]) {
		p--
	}
	s := 0
	for s < len(old)-p && s < len(new)-p && old[len(old)-1-s] == new[len(new)-1-s] {
		s++
	}
	for s > 0 && !utf8.RuneStart(old[len(old)-s]) {
		s--
	}
	return p, len(old) - s, new[p : len(new)-s], true
}

// DidSave tells the server the buffer was written.
func (c *Client) DidSave(path, text string) error {
	return c.notify("textDocument/didSave", map[string]any{
		"textDocument": map[string]any{"uri": PathToURI(path)},
		"text":         text,
	})
}

// DidClose tells the server a document was closed.
func (c *Client) DidClose(path string) error {
	c.mu.Lock()
	delete(c.docs, path)
	c.mu.Unlock()
	return c.notify("textDocument/didClose", map[string]any{
		"textDocument": map[string]any{"uri": PathToURI(path)},
	})
}

func (c *Client) log(message string) {
	if c.opt.OnLog != nil {
		c.opt.OnLog(message)
	}
}

func (c *Client) stderrSuffix() string {
	s := strings.TrimSpace(c.stderr.String())
	if s == "" {
		return ""
	}
	if len(s) > 400 {
		s = s[len(s)-400:]
	}
	return ": " + s
}

// tailBuffer keeps the last few kilobytes of server stderr for error
// messages without growing without bound.
type tailBuffer struct {
	mu sync.Mutex
	b  []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 8192 {
		t.b = append(t.b[:0], t.b[len(t.b)-8192:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(bytes.TrimSpace(t.b))
}
