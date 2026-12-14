package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/agent"
	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/gorilla/websocket"
)

type wsTestResponse struct {
	result json.RawMessage
	err    *struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
}

type wsTestClient struct {
	t          *testing.T
	conn       *websocket.Conn
	mu         sync.Mutex
	next       int
	pending    map[int]chan wsTestResponse
	selections chan proto.SelectionResult
	readErr    chan error
}

func dialIDE(t *testing.T, port int, token string) *wsTestClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	header := http.Header{"x-claude-code-ide-authorization": []string{token}}
	dialer := websocket.Dialer{Subprotocols: []string{"mcp"}}
	conn, _, err := dialer.DialContext(ctx, fmt.Sprintf("ws://127.0.0.1:%d/", port), header)
	if err != nil {
		t.Fatal(err)
	}
	if got := conn.Subprotocol(); got != "mcp" {
		conn.Close()
		t.Fatalf("WebSocket subprotocol %q", got)
	}
	c := &wsTestClient{
		t: t, conn: conn, pending: make(map[int]chan wsTestResponse),
		selections: make(chan proto.SelectionResult, 16), readErr: make(chan error, 1),
	}
	go c.read()
	t.Cleanup(func() { _ = conn.Close() })
	return c
}

func (c *wsTestClient) read() {
	for {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if err := c.conn.ReadJSON(&msg); err != nil {
			select {
			case c.readErr <- err:
			default:
			}
			return
		}
		if msg.Method == proto.MethodSelectionChanged {
			var selection proto.SelectionResult
			if json.Unmarshal(msg.Params, &selection) == nil {
				select {
				case c.selections <- selection:
				default:
				}
			}
			continue
		}
		var id int
		if json.Unmarshal(msg.ID, &id) != nil {
			continue
		}
		response := wsTestResponse{result: msg.Result}
		if len(msg.Error) != 0 && string(msg.Error) != "null" {
			if err := json.Unmarshal(msg.Error, &response.err); err != nil {
				response.result = nil
			}
		}
		c.mu.Lock()
		ch := c.pending[id]
		delete(c.pending, id)
		c.mu.Unlock()
		if ch != nil {
			ch <- response
		}
	}
}

func (c *wsTestClient) request(method string, params any) (int, <-chan wsTestResponse) {
	c.t.Helper()
	c.mu.Lock()
	c.next++
	id := c.next
	ch := make(chan wsTestResponse, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	if err := c.conn.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		c.t.Fatalf("write %s: %v", method, err)
	}
	return id, ch
}

func (c *wsTestClient) await(ch <-chan wsTestResponse) json.RawMessage {
	c.t.Helper()
	select {
	case response := <-ch:
		if response.err != nil {
			c.t.Fatalf("IDE error %d %s: %s", response.err.Code, response.err.Message, response.err.Data)
		}
		return response.result
	case err := <-c.readErr:
		c.t.Fatalf("IDE connection: %v", err)
	case <-time.After(3 * time.Second):
		c.t.Fatal("IDE response timed out")
	}
	return nil
}

func (c *wsTestClient) call(method string, params any) json.RawMessage {
	c.t.Helper()
	_, ch := c.request(method, params)
	return c.await(ch)
}

func (c *wsTestClient) tool(name string, args any) string {
	c.t.Helper()
	_, ch := c.request("tools/call", map[string]any{"name": name, "arguments": args})
	return wsToolText(c.t, c.await(ch))
}

func wsToolText(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var result struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || len(result.Content) != 1 {
		t.Fatalf("tool result %s: %v", raw, err)
	}
	return result.Content[0].Text
}

func TestClaudeIDEEndToEnd(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	claudeDir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	paths, err := config.Resolve(config.OSEnv)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "main.go")
	if err := os.WriteFile(path, []byte("αβ\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opt := Options{
		Paths: paths, Name: "test", Path: path, Editor: config.Default().Editor,
		Agents: config.Agents{ClaudeIDE: true},
	}
	s, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = s.Serve(context.Background()); close(done) }()
	defer func() {
		s.Stop()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("session did not stop")
		}
	}()

	lockDir := filepath.Join(claudeDir, "ide")
	var lockPath string
	deadline := time.Now().Add(3 * time.Second)
	for lockPath == "" {
		entries, _ := os.ReadDir(lockDir)
		if len(entries) == 1 && strings.HasSuffix(entries[0].Name(), ".lock") {
			lockPath = filepath.Join(lockDir, entries[0].Name())
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Claude IDE lock file was not created")
		}
		time.Sleep(10 * time.Millisecond)
	}
	lockBody, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	var lock struct {
		PID       int    `json:"pid"`
		AuthToken string `json:"authToken"`
	}
	if err := json.Unmarshal(lockBody, &lock); err != nil || lock.PID != os.Getpid() || lock.AuthToken == "" {
		t.Fatalf("lock %s: %v", lockBody, err)
	}
	var port int
	if _, err := fmt.Sscanf(filepath.Base(lockPath), "%d.lock", &port); err != nil {
		t.Fatal(err)
	}

	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", port), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("x-claude-code-ide-authorization", "wrong")
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized status %d", resp.StatusCode)
	}

	ws := dialIDE(t, port, lock.AuthToken)
	var initialized struct {
		ServerInfo struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(ws.call("initialize", map[string]any{}), &initialized); err != nil || initialized.ServerInfo.Name != "ezh" {
		t.Fatalf("initialize: %+v, %v", initialized, err)
	}
	var tools struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(ws.call("tools/list", map[string]any{}), &tools); err != nil || len(tools.Tools) != len(agentToolsForTest()) {
		t.Fatalf("tools: %+v, %v", tools, err)
	}

	cli := dialSession(t, paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	for _, key := range []string{"v", "l"} {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: key})
	}
	callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
	var selection struct {
		Success bool `json:"success"`
		proto.SelectionResult
	}
	if err := json.Unmarshal([]byte(ws.tool("getCurrentSelection", map[string]any{})), &selection); err != nil {
		t.Fatal(err)
	}
	if !selection.Success || selection.Text != "αβ" || selection.Selection.End.Character != 4 {
		t.Fatalf("selection: %+v", selection)
	}
	select {
	case event := <-ws.selections:
		if event.Text != "αβ" || event.Selection.End.Character != 4 {
			t.Fatalf("selection event: %+v", event)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("selection_changed was not delivered")
	}
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<Esc>"})
	callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})

	changed := make(chan proto.BufferChanged, 2)
	saved := make(chan proto.BufferSaved, 2)
	cli.Handle(proto.MethodBufferChanged, func(data json.RawMessage) {
		var event proto.BufferChanged
		if json.Unmarshal(data, &event) == nil {
			changed <- event
		}
	})
	cli.Handle(proto.MethodBufferSaved, func(data json.RawMessage) {
		var event proto.BufferSaved
		if json.Unmarshal(data, &event) == nil {
			saved <- event
		}
	})
	callT[bool](t, cli, proto.MethodEventsSubscribe, proto.SubscribeParams{Events: []string{proto.MethodBufferChanged, proto.MethodBufferSaved}})

	_, accepted := ws.request("tools/call", map[string]any{"name": "openDiff", "arguments": map[string]any{
		"old_file_path": path, "new_file_path": path, "new_file_contents": "αβ\nnew\n", "tab_name": "accept",
	}})
	waitForReview(t, s, "accept")
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "y"})
	callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
	if got := wsToolText(t, ws.await(accepted)); got != agent.FileSaved {
		t.Fatalf("accepted diff: %q", got)
	}
	if body, err := os.ReadFile(path); err != nil || string(body) != "αβ\nnew\n" {
		t.Fatalf("accepted file %q: %v", body, err)
	}
	select {
	case event := <-changed:
		if event.Author != "agent:claude" || event.Buffer.Dirty {
			t.Fatalf("buffer.changed: %+v", event)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("accepted diff did not publish buffer.changed")
	}
	select {
	case event := <-saved:
		if event.Bytes == 0 || event.Buffer.Dirty {
			t.Fatalf("buffer.saved: %+v", event)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("accepted diff did not publish buffer.saved")
	}

	_, rejected := ws.request("tools/call", map[string]any{"name": "openDiff", "arguments": map[string]any{
		"old_file_path": path, "new_file_path": path, "new_file_contents": "rejected\n", "tab_name": "reject",
	}})
	waitForReview(t, s, "reject")
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "n"})
	callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
	if got := wsToolText(t, ws.await(rejected)); got != agent.DiffRejected {
		t.Fatalf("rejected diff: %q", got)
	}
	if body, _ := os.ReadFile(path); string(body) != "αβ\nnew\n" {
		t.Fatalf("rejected diff wrote %q", body)
	}

	_, closed := ws.request("tools/call", map[string]any{"name": "openDiff", "arguments": map[string]any{
		"old_file_path": path, "new_file_path": path, "new_file_contents": "closed\n", "tab_name": "close-me",
	}})
	waitForReview(t, s, "close-me")
	if got := ws.tool("close_tab", map[string]any{"tab_name": "close-me"}); got != "TAB_CLOSED" {
		t.Fatalf("close_tab: %q", got)
	}
	if got := wsToolText(t, ws.await(closed)); got != agent.DiffRejected {
		t.Fatalf("closed diff: %q", got)
	}

	_, pending := ws.request("tools/call", map[string]any{"name": "openDiff", "arguments": map[string]any{
		"old_file_path": path, "new_file_path": path, "new_file_contents": "pending\n", "tab_name": "pending",
	}})
	waitForReview(t, s, "pending")
	s.Stop()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("session with a pending openDiff did not stop")
	}
	select {
	case response := <-pending:
		if response.err == nil {
			t.Fatal("pending openDiff unexpectedly succeeded during shutdown")
		}
	case <-ws.readErr:
	case <-time.After(3 * time.Second):
		t.Fatal("pending openDiff was not released during shutdown")
	}
	if _, err := os.Stat(lockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lock file remains after shutdown: %v", err)
	}
}

func agentToolsForTest() []string {
	return []string{
		"openFile", "openDiff", "getCurrentSelection", "getLatestSelection", "getOpenEditors",
		"getWorkspaceFolders", "getDiagnostics", "checkDocumentDirty", "saveDocument", "close_tab", "closeAllDiffTabs",
	}
}

func waitForReview(t *testing.T, s *Session, id string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		value, ok := s.call(func(c *core.Core) any {
			active, visible := c.ActiveReview()
			return visible && active == id
		})
		if ok && value.(bool) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("review %q did not open", id)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestReviewDisconnectOnlyClosesItsOwner(t *testing.T) {
	opt, s, _, cleanup := newTestSession(t, "a\n")
	defer cleanup()
	decision, err := s.OpenReview(agent.DiffRequest{
		OldFilePath: opt.Path, NewFilePath: opt.Path, NewFileContent: "b\n", TabName: "tab", Owner: "one",
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := s.CloseReviewsForOwner("other"); n != 0 {
		t.Fatalf("closed another owner's reviews: %d", n)
	}
	select {
	case result := <-decision:
		t.Fatalf("review closed early: %q", result)
	default:
	}
	if n := s.CloseReviewsForOwner("one"); n != 1 {
		t.Fatalf("closed %d reviews", n)
	}
	if result := <-decision; result != agent.DiffRejected {
		t.Fatalf("decision %q", result)
	}
}

func TestOpenReviewUnopenedAndNewFile(t *testing.T) {
	opt, s, _, cleanup := newTestSession(t, "main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	// 1. Unopened existing file on disk.
	dir := filepath.Dir(opt.Path)
	otherPath := filepath.Join(dir, "other.go")
	if err := os.WriteFile(otherPath, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	decision, err := s.OpenReview(agent.DiffRequest{
		OldFilePath: otherPath, NewFilePath: otherPath, NewFileContent: "new\n", TabName: "other",
	})
	if err != nil {
		t.Fatalf("OpenReview unopened file: %v", err)
	}
	waitForReview(t, s, "other")
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "y"})
	if got := <-decision; got != agent.FileSaved {
		t.Fatalf("unopened file decision = %q, want %q", got, agent.FileSaved)
	}
	if got, err := os.ReadFile(otherPath); err != nil || string(got) != "new\n" {
		t.Fatalf("unopened file content = %q, err=%v", got, err)
	}

	// 2. Non-existent file in a new subdirectory: reject does not create it on disk.
	newPath := filepath.Join(dir, "nested", "brand_new.go")
	decision, err = s.OpenReview(agent.DiffRequest{
		OldFilePath: newPath, NewFilePath: newPath, NewFileContent: "package nested\n", TabName: "new-rej",
	})
	if err != nil {
		t.Fatalf("OpenReview new file (reject): %v", err)
	}
	waitForReview(t, s, "new-rej")
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "n"})
	if got := <-decision; got != agent.DiffRejected {
		t.Fatalf("new file reject decision = %q, want %q", got, agent.DiffRejected)
	}
	if _, err := os.Stat(newPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected new file was written to disk: err=%v", err)
	}

	// 3. Non-existent file in a new subdirectory: accept creates directories and saves it.
	decision, err = s.OpenReview(agent.DiffRequest{
		OldFilePath: newPath, NewFilePath: newPath, NewFileContent: "package nested\n", TabName: "new-acc",
	})
	if err != nil {
		t.Fatalf("OpenReview new file (accept): %v", err)
	}
	waitForReview(t, s, "new-acc")
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "y"})
	if got := <-decision; got != agent.FileSaved {
		t.Fatalf("new file accept decision = %q, want %q", got, agent.FileSaved)
	}
	if got, err := os.ReadFile(newPath); err != nil || string(got) != "package nested\n" {
		t.Fatalf("accepted new file content = %q, err=%v", got, err)
	}
}
