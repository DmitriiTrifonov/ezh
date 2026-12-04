package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/lsp"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

func TestLSPDiagnosticsFlow(t *testing.T) {
	if os.Getenv("EZHLSP_SERVER_FAKE") == "1" {
		fakeServerLSP()
		return
	}
	t.Setenv("EZHLSP_SERVER_FAKE", "1")
	opt, _, _, cleanup := newTestSessionWith(t, "package main\n", func(opt *Options) {
		opt.Languages = map[string]config.Language{
			"go": {
				Extensions: []string{".go"}, RootMarkers: []string{"go.mod"},
				Command: []string{os.Args[0], "-test.run=TestLSPDiagnosticsFlow"}, LanguageID: "go",
			},
		}
	})
	defer cleanup()

	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	events := make(chan proto.DiagnosticsChanged, 8)
	cli.Handle(proto.MethodDiagnosticsChanged, func(raw json.RawMessage) {
		var ev proto.DiagnosticsChanged
		if json.Unmarshal(raw, &ev) == nil {
			select {
			case events <- ev:
			default:
			}
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := cli.Call(ctx, proto.MethodEventsSubscribe, proto.SubscribeParams{Events: []string{proto.MethodDiagnosticsChanged}}, nil); err != nil {
		t.Fatal(err)
	}
	// The first diagnostics may have arrived before the subscription; an edit
	// makes the fake server publish them again.
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "x"})
	deadline := time.After(5 * time.Second)
	changed := false
	for !changed {
		select {
		case ev := <-events:
			if !strings.HasSuffix(ev.Path, "main.go") || len(ev.Diagnostics) == 0 {
				t.Fatalf("event %+v", ev)
			}
			changed = ev.Diagnostics[0].Message == "changed" // the didOpen diagnostics may win the race
		case <-deadline:
			t.Fatal("no diagnostics.changed event")
		}
	}

	res := callT[proto.LSPDiagnosticsResult](t, cli, proto.MethodLSPDiagnostics, proto.LSPDiagnosticsParams{})
	if len(res.Diagnostics) != 1 {
		t.Fatalf("diagnostics %+v", res.Diagnostics)
	}
	if !strings.HasSuffix(res.Diagnostics[0].Path, "main.go") || res.Diagnostics[0].Line != 1 {
		t.Fatalf("diagnostic %+v", res.Diagnostics[0])
	}
	if len(res.Servers) != 1 || res.Servers[0].Language != "go" || !strings.Contains(res.Servers[0].Status, "fake-lsp") {
		t.Fatalf("servers %+v", res.Servers)
	}
}

func TestLSPCompletionFlow(t *testing.T) {
	if os.Getenv("EZHLSP_SERVER_FAKE") == "1" {
		fakeServerLSP()
		return
	}
	t.Setenv("EZHLSP_SERVER_FAKE", "1")
	opt, _, _, cleanup := newTestSessionWith(t, "package main\n", func(opt *Options) {
		opt.Languages = map[string]config.Language{
			"go": {
				Extensions: []string{".go"}, RootMarkers: []string{"go.mod"},
				Command: []string{os.Args[0], "-test.run=TestLSPCompletionFlow"}, LanguageID: "go",
			},
		}
	})
	defer cleanup()

	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := make(chan proto.Frame, 32)
	cli.Handle(proto.MethodUIFrame, func(raw json.RawMessage) {
		var f proto.Frame
		if json.Unmarshal(raw, &f) == nil {
			select {
			case frames <- f:
			default:
			}
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := cli.Call(ctx, proto.MethodUIAttach, proto.AttachParams{Width: 60, Height: 20}, nil); err != nil {
		t.Fatal(err)
	}
	waitFrame := func(needle string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case f := <-frames:
				if frameContains(f, needle) {
					return
				}
			case <-deadline:
				t.Fatalf("no frame containing %q", needle)
			}
		}
	}
	waitFrame("package main")
	for _, k := range []string{"A", "<CR>", "<C-Space>"} {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: k})
	}
	waitFrame("Completion")
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<Tab>"})
	deadline := time.Now().Add(3 * time.Second)
	for {
		read := callT[proto.BufferReadResult](t, cli, proto.MethodBufferRead, proto.BufferReadParams{})
		if strings.Contains(read.Text, "Println") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("completion was not inserted: %q", read.Text)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func fakeServerLSP() {
	r := bufio.NewReaderSize(os.Stdin, 64<<10)
	write := func(v any) {
		data, _ := json.Marshal(v)
		fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s", len(data), data)
	}
	reply := func(id json.RawMessage, result any) {
		write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	sendDiagnostics := func(uri, message string) {
		write(map[string]any{
			"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics",
			"params": map[string]any{
				"uri": uri,
				"diagnostics": []any{map[string]any{
					"range":    lsp.Range{Start: lsp.Position{Line: 0, Character: 0}, End: lsp.Position{Line: 0, Character: 7}},
					"severity": 1, "source": "fake", "message": message,
				}},
			},
		})
	}
	for {
		body, err := readTestFrame(r)
		if err != nil {
			return
		}
		var msg struct {
			ID     json.RawMessage `json:"id,omitempty"`
			Method string          `json:"method,omitempty"`
			Params json.RawMessage `json:"params,omitempty"`
		}
		if json.Unmarshal(body, &msg) != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			reply(msg.ID, map[string]any{
				"capabilities": map[string]any{},
				"serverInfo":   map[string]any{"name": "fake-lsp", "version": "1"},
			})
		case "textDocument/didOpen", "textDocument/didChange":
			var p struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			message := "boom"
			if msg.Method == "textDocument/didChange" {
				message = "changed"
			}
			sendDiagnostics(p.TextDocument.URI, message)
		case "textDocument/completion":
			reply(msg.ID, map[string]any{"isIncomplete": false, "items": []any{
				map[string]any{"label": "Println", "kind": 3, "insertText": "Println"},
			}})
		case "shutdown":
			reply(msg.ID, nil)
		case "exit":
			return
		}
	}
}

func readTestFrame(r *bufio.Reader) ([]byte, error) {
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
		if ok && strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			_, _ = fmt.Sscanf(strings.TrimSpace(value), "%d", &length)
		}
	}
	if length < 0 {
		return nil, fmt.Errorf("no Content-Length")
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	return body, nil
}
