package agent

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
	"github.com/gorilla/websocket"
)

// IDEOptions configure the Claude Code IDE WebSocket bridge.
type IDEOptions struct {
	Core    *rpc.Client
	Reviews ReviewHost
	Dir     string
	LockDir string
	PID     int
	Version string
}

// IDEServer is a localhost-only, authenticated Claude Code MCP endpoint.
type IDEServer struct {
	core    *rpc.Client
	reviews ReviewHost
	dir     string
	version string
	token   string
	port    int
	lock    string
	http    *http.Server
	ln      net.Listener

	mu      sync.Mutex
	clients map[*ideClient]struct{}
	nextID  atomic.Uint64
	closed  chan struct{}
	once    sync.Once
}

type ideClient struct {
	server *IDEServer
	conn   *websocket.Conn
	id     string
	ctx    context.Context
	cancel context.CancelFunc
	write  sync.Mutex
}

type ideMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type ideError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type ideTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// StartIDE starts the WebSocket server and writes Claude's discovery lock file.
func StartIDE(opt IDEOptions) (*IDEServer, error) {
	if opt.Core == nil || opt.Reviews == nil {
		return nil, errors.New("claude IDE: core and review host are required")
	}
	if opt.PID == 0 {
		opt.PID = os.Getpid()
	}
	if opt.Version == "" {
		opt.Version = "dev"
	}
	if opt.LockDir == "" {
		if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
			opt.LockDir = filepath.Join(dir, "ide")
		} else {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, err
			}
			opt.LockDir = filepath.Join(home, ".claude", "ide")
		}
	}
	tokenBytes := make([]byte, 16)
	if _, err := rand.Read(tokenBytes); err != nil {
		return nil, err
	}
	s := &IDEServer{
		core: opt.Core, reviews: opt.Reviews, dir: opt.Dir, version: opt.Version,
		token: hex.EncodeToString(tokenBytes), clients: make(map[*ideClient]struct{}), closed: make(chan struct{}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s.ln, s.port = ln, ln.Addr().(*net.TCPAddr).Port
	if err := s.writeLock(opt.LockDir, opt.PID); err != nil {
		ln.Close()
		return nil, err
	}
	upgrader := websocket.Upgrader{
		Subprotocols: []string{"mcp"},
		CheckOrigin:  func(*http.Request) bool { return true },
	}
	s.http = &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		given := r.Header.Get("x-claude-code-ide-authorization")
		if len(given) != len(s.token) || subtle.ConstantTimeCompare([]byte(given), []byte(s.token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		s.addClient(conn)
	})}
	s.core.Handle(proto.MethodSelectionChanged, func(params json.RawMessage) {
		s.broadcast(proto.MethodSelectionChanged, params)
	})
	go func() { _ = s.http.Serve(ln) }()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.core.Call(ctx, proto.MethodEventsSubscribe, proto.SubscribeParams{Events: []string{proto.MethodSelectionChanged}}, nil); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *IDEServer) writeLock(dir string, pid int) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	body, err := json.Marshal(struct {
		PID              int      `json:"pid"`
		WorkspaceFolders []string `json:"workspaceFolders"`
		IDEName          string   `json:"ideName"`
		Transport        string   `json:"transport"`
		AuthToken        string   `json:"authToken"`
	}{pid, []string{s.dir}, "ezh", "ws", s.token})
	if err != nil {
		return err
	}
	path := filepath.Join(dir, fmt.Sprintf("%d.lock", s.port))
	tmp, err := os.CreateTemp(dir, ".ezh-lock-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	s.lock = path
	return nil
}

// Port is Claude's CLAUDE_CODE_SSE_PORT value.
func (s *IDEServer) Port() int { return s.port }

// LockPath is the discovery file removed by Close.
func (s *IDEServer) LockPath() string { return s.lock }

func (s *IDEServer) addClient(conn *websocket.Conn) {
	ctx, cancel := context.WithCancel(context.Background())
	c := &ideClient{server: s, conn: conn, id: fmt.Sprintf("ws-%d", s.nextID.Add(1)), ctx: ctx, cancel: cancel}
	s.mu.Lock()
	select {
	case <-s.closed:
		s.mu.Unlock()
		cancel()
		conn.Close()
		return
	default:
	}
	s.clients[c] = struct{}{}
	s.mu.Unlock()
	go c.read()
}

func (c *ideClient) read() {
	defer func() {
		c.cancel()
		c.server.reviews.CloseReviewsForOwner(c.id)
		c.server.mu.Lock()
		delete(c.server.clients, c)
		c.server.mu.Unlock()
		c.conn.Close()
	}()
	for {
		var msg ideMessage
		if err := c.conn.ReadJSON(&msg); err != nil {
			return
		}
		if msg.JSONRPC != rpc.Version {
			c.replyError(msg.ID, -32600, "Invalid Request", "jsonrpc must be 2.0")
			continue
		}
		if len(msg.ID) == 0 {
			continue
		}
		go c.handle(msg)
	}
}

func (c *ideClient) handle(msg ideMessage) {
	switch msg.Method {
	case "initialize":
		c.reply(msg.ID, map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{"logging": map[string]any{}, "prompts": map[string]any{"listChanged": true}, "tools": map[string]any{"listChanged": true}},
			"serverInfo":      map[string]any{"name": "ezh", "version": c.server.version},
		})
	case "ping":
		c.reply(msg.ID, map[string]any{})
	case "prompts/list":
		c.reply(msg.ID, map[string]any{"prompts": []any{}})
	case "tools/list":
		c.reply(msg.ID, map[string]any{"tools": ideTools()})
	case "tools/call":
		c.callTool(msg)
	default:
		c.replyError(msg.ID, -32601, "Method not found", msg.Method)
	}
}

func (c *ideClient) callTool(msg ideMessage) {
	var in struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(msg.Params, &in); err != nil || in.Name == "" {
		c.replyError(msg.ID, -32602, "Invalid params", "tool name is required")
		return
	}
	args := in.Arguments
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	result, err := c.invoke(in.Name, args)
	if err != nil {
		c.replyError(msg.ID, err.Code, err.Message, err.Data)
		return
	}
	c.reply(msg.ID, result)
}

func (c *ideClient) invoke(name string, args json.RawMessage) (any, *ideError) {
	text := func(v any) (any, *ideError) {
		body, err := json.Marshal(v)
		if err != nil {
			return nil, &ideError{Code: -32603, Message: "encode tool result", Data: err.Error()}
		}
		return map[string]any{"content": []map[string]any{{"type": "text", "text": string(body)}}}, nil
	}
	raw := func(s string) (any, *ideError) {
		return map[string]any{"content": []map[string]any{{"type": "text", "text": s}}}, nil
	}
	coreCall := func(method string, params, out any) *ideError {
		if err := c.server.core.Call(c.ctx, method, params, out); err != nil {
			return &ideError{Code: -32603, Message: "ezh Core API", Data: err.Error()}
		}
		return nil
	}

	switch name {
	case "getCurrentSelection", "getLatestSelection":
		var selection proto.SelectionResult
		if err := coreCall(proto.MethodEditorSelection, struct{}{}, &selection); err != nil {
			return nil, err
		}
		if selection.FilePath == "" {
			return text(map[string]any{"success": false, "message": "No active editor found"})
		}
		return text(struct {
			Success bool `json:"success"`
			proto.SelectionResult
		}{true, selection})
	case "getOpenEditors":
		var list proto.BufferListResult
		if err := coreCall(proto.MethodBufferList, struct{}{}, &list); err != nil {
			return nil, err
		}
		tabs := make([]map[string]any, 0, len(list.Buffers))
		for _, b := range list.Buffers {
			if b.Path == "" {
				continue
			}
			tabs = append(tabs, map[string]any{
				"uri": (&url.URL{Scheme: "file", Path: b.Path}).String(), "isActive": true,
				"label": filepath.Base(b.Path), "languageId": languageID(b.Path), "isDirty": b.Dirty,
				"isPinned": false, "isPreview": false, "isUntitled": false,
			})
		}
		return text(map[string]any{"tabs": tabs})
	case "getWorkspaceFolders":
		return text(map[string]any{
			"success": true, "rootPath": c.server.dir,
			"folders": []map[string]any{{"name": filepath.Base(c.server.dir), "path": c.server.dir, "uri": (&url.URL{Scheme: "file", Path: c.server.dir}).String()}},
		})
	case "getDiagnostics":
		var in struct {
			URI string `json:"uri"`
		}
		_ = json.Unmarshal(args, &in)
		path := ""
		if in.URI != "" {
			if u, err := url.Parse(in.URI); err == nil && u.Scheme == "file" {
				path = filepath.FromSlash(u.Path)
			}
		}
		var result proto.LSPDiagnosticsResult
		if err := coreCall(proto.MethodLSPDiagnostics, proto.LSPDiagnosticsParams{Path: path}, &result); err != nil {
			return nil, err
		}
		byURI := make(map[string][]map[string]any)
		for _, d := range result.Diagnostics {
			uri := (&url.URL{Scheme: "file", Path: d.Path}).String()
			byURI[uri] = append(byURI[uri], map[string]any{
				"range": map[string]any{
					"start": map[string]int{"line": d.Line - 1, "character": d.Col - 1},
					"end":   map[string]int{"line": d.EndLine - 1, "character": d.EndCol - 1},
				},
				"severity": d.Severity,
				"message":  d.Message,
				"source":   d.Source,
				"code":     d.Code,
			})
		}
		return text(byURI)
	case "checkDocumentDirty":
		var in proto.BufferReadParams
		if err := json.Unmarshal(args, &in); err != nil || in.Path == "" {
			return nil, &ideError{Code: -32602, Message: "Invalid params", Data: "filePath is required"}
		}
		var read proto.BufferReadResult
		if err := coreCall(proto.MethodBufferRead, in, &read); err != nil {
			return nil, err
		}
		return text(map[string]any{"success": true, "filePath": in.Path, "isDirty": read.Buffer.Dirty, "isUntitled": read.Buffer.Path == ""})
	case "saveDocument":
		var in proto.BufferSaveParams
		if err := json.Unmarshal(args, &in); err != nil || in.Path == "" {
			return nil, &ideError{Code: -32602, Message: "Invalid params", Data: "filePath is required"}
		}
		var saved proto.BufferSaveResult
		if err := coreCall(proto.MethodBufferSave, in, &saved); err != nil {
			return nil, err
		}
		return text(map[string]any{"success": true, "filePath": in.Path, "saved": true, "message": "Document saved successfully"})
	case "openFile":
		var in struct {
			FilePath string `json:"filePath"`
		}
		if err := json.Unmarshal(args, &in); err != nil || in.FilePath == "" {
			return nil, &ideError{Code: -32602, Message: "Invalid params", Data: "filePath is required"}
		}
		var read proto.BufferReadResult
		if err := coreCall(proto.MethodBufferRead, proto.BufferReadParams{Path: in.FilePath}, &read); err != nil {
			return nil, err
		}
		if err := coreCall(proto.MethodUIReveal, proto.RevealParams{Path: in.FilePath, Line: 1, Col: 1}, nil); err != nil {
			return nil, err
		}
		return raw("Opened file: " + in.FilePath)
	case "openDiff":
		var in struct {
			OldFilePath    string `json:"old_file_path"`
			NewFilePath    string `json:"new_file_path"`
			NewFileContent string `json:"new_file_contents"`
			TabName        string `json:"tab_name"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return nil, &ideError{Code: -32602, Message: "Invalid params", Data: err.Error()}
		}
		decision, err := c.server.reviews.OpenReview(DiffRequest{
			OldFilePath: in.OldFilePath, NewFilePath: in.NewFilePath,
			NewFileContent: in.NewFileContent, TabName: in.TabName, Owner: c.id,
		})
		if err != nil {
			return nil, &ideError{Code: -32603, Message: "openDiff", Data: err.Error()}
		}
		select {
		case result := <-decision:
			return raw(result)
		case <-c.ctx.Done():
			return nil, &ideError{Code: -32603, Message: "openDiff", Data: "client disconnected"}
		}
	case "close_tab":
		var in struct {
			TabName string `json:"tab_name"`
		}
		_ = json.Unmarshal(args, &in)
		c.server.reviews.CloseReview(in.TabName)
		return raw("TAB_CLOSED")
	case "closeAllDiffTabs":
		return raw(fmt.Sprintf("CLOSED_%d_DIFF_TABS", c.server.reviews.CloseAllReviews()))
	default:
		return nil, &ideError{Code: -32601, Message: "Tool not found", Data: name}
	}
}

func languageID(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return "go"
	case ".js", ".jsx":
		return "javascript"
	case ".ts", ".tsx":
		return "typescript"
	case ".rs":
		return "rust"
	case ".py":
		return "python"
	case ".md":
		return "markdown"
	default:
		return "plaintext"
	}
}

func ideTools() []ideTool {
	object := func(properties map[string]any, required ...string) map[string]any {
		if properties == nil {
			properties = map[string]any{}
		}
		schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
		if len(required) > 0 {
			schema["required"] = required
		}
		return schema
	}
	path := map[string]any{"type": "string"}
	return []ideTool{
		{Name: "openFile", Description: "Open a file in the editor", InputSchema: object(map[string]any{"filePath": path}, "filePath")},
		{Name: "openDiff", Description: "Open a blocking proposed-change diff", InputSchema: object(map[string]any{"old_file_path": path, "new_file_path": path, "new_file_contents": map[string]any{"type": "string"}, "tab_name": map[string]any{"type": "string"}}, "old_file_path", "new_file_path", "new_file_contents", "tab_name")},
		{Name: "getCurrentSelection", Description: "Get the current editor selection", InputSchema: object(nil)},
		{Name: "getLatestSelection", Description: "Get the latest editor selection", InputSchema: object(nil)},
		{Name: "getOpenEditors", Description: "List open editor files", InputSchema: object(nil)},
		{Name: "getWorkspaceFolders", Description: "Get the workspace root", InputSchema: object(nil)},
		{Name: "getDiagnostics", Description: "Get language diagnostics", InputSchema: object(map[string]any{"uri": map[string]any{"type": "string"}})},
		{Name: "checkDocumentDirty", Description: "Check whether a document has unsaved changes", InputSchema: object(map[string]any{"filePath": path}, "filePath")},
		{Name: "saveDocument", Description: "Save an open document", InputSchema: object(map[string]any{"filePath": path}, "filePath")},
		{Name: "close_tab", Description: "Close a diff tab", InputSchema: object(map[string]any{"tab_name": map[string]any{"type": "string"}}, "tab_name")},
		{Name: "closeAllDiffTabs", Description: "Reject and close all diff tabs", InputSchema: object(nil)},
	}
}

func (c *ideClient) reply(id json.RawMessage, result any) {
	c.writeMessage(map[string]any{"jsonrpc": rpc.Version, "id": id, "result": result})
}

func (c *ideClient) replyError(id json.RawMessage, code int, message string, data any) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	c.writeMessage(map[string]any{"jsonrpc": rpc.Version, "id": id, "error": ideError{Code: code, Message: message, Data: data}})
}

func (c *ideClient) writeMessage(v any) {
	c.write.Lock()
	defer c.write.Unlock()
	_ = c.conn.WriteJSON(v)
}

func (s *IDEServer) broadcast(method string, params any) {
	s.mu.Lock()
	clients := make([]*ideClient, 0, len(s.clients))
	for c := range s.clients {
		clients = append(clients, c)
	}
	s.mu.Unlock()
	for _, c := range clients {
		c.writeMessage(map[string]any{"jsonrpc": rpc.Version, "method": method, "params": params})
	}
}

// Close rejects pending client calls, stops the listener and removes only the
// lock file that still contains this server's token.
func (s *IDEServer) Close() error {
	var err error
	s.once.Do(func() {
		close(s.closed)
		s.mu.Lock()
		for c := range s.clients {
			c.cancel()
			c.conn.Close()
		}
		s.mu.Unlock()
		err = s.http.Close()
		if body, readErr := os.ReadFile(s.lock); readErr == nil {
			var lock struct {
				AuthToken string `json:"authToken"`
			}
			if json.Unmarshal(body, &lock) == nil && lock.AuthToken == s.token {
				_ = os.Remove(s.lock)
			}
		}
	})
	return err
}
