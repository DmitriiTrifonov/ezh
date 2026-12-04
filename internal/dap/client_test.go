package dap

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestClientLaunchAndEvents(t *testing.T) {
	clientSide, adapterSide := net.Pipe()
	c := newClient(Options{Name: "test"}, clientSide, clientSide, clientSide)
	defer c.Close()
	go c.readLoop()
	adapter := bufio.NewReadWriter(bufio.NewReader(adapterSide), bufio.NewWriter(adapterSide))
	defer adapterSide.Close()

	done := make(chan error, 1)
	go func() {
		launch := readMessage(t, adapter)
		if launch["command"] != "launch" {
			done <- io.ErrUnexpectedEOF
			return
		}
		writeMessage(t, adapter, map[string]any{
			"seq": 1, "type": "response", "request_seq": launch["seq"], "success": true,
			"command": "launch",
		})
		writeMessage(t, adapter, map[string]any{
			"seq": 2, "type": "event", "event": "initialized", "body": map[string]any{},
		})
		done <- nil
	}()

	ch, err := c.Launch("launch", map[string]any{"program": "."})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.WaitResponse(ctx, "launch", ch); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-c.Events():
		if ev.Event != "initialized" {
			t.Fatalf("event %q", ev.Event)
		}
	case <-ctx.Done():
		t.Fatal("no initialized event")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSetBreakpointsAndStackTrace(t *testing.T) {
	clientSide, adapterSide := net.Pipe()
	c := newClient(Options{Name: "test"}, clientSide, clientSide, clientSide)
	defer c.Close()
	go c.readLoop()
	adapter := bufio.NewReadWriter(bufio.NewReader(adapterSide), bufio.NewWriter(adapterSide))
	defer adapterSide.Close()

	go func() {
		msg := readMessage(t, adapter)
		writeMessage(t, adapter, map[string]any{
			"seq": 1, "type": "response", "request_seq": msg["seq"], "success": true,
			"command": "setBreakpoints",
			"body":    map[string]any{"breakpoints": []map[string]any{{"verified": true, "line": 7}}},
		})
		msg = readMessage(t, adapter)
		writeMessage(t, adapter, map[string]any{
			"seq": 2, "type": "response", "request_seq": msg["seq"], "success": true,
			"command": "stackTrace",
			"body": map[string]any{"stackFrames": []map[string]any{
				{"id": 11, "name": "main", "source": map[string]any{"path": "/tmp/main.go"}, "line": 7, "column": 2},
			}},
		})
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	points, err := c.SetBreakpoints(ctx, "/tmp/main.go", []int{7})
	if err != nil || len(points) != 1 || !points[0].Verified {
		t.Fatalf("breakpoints %+v, %v", points, err)
	}
	frames, err := c.StackTrace(ctx, 1)
	if err != nil || len(frames) != 1 || frames[0].Source.Path != "/tmp/main.go" || frames[0].Line != 7 {
		t.Fatalf("frames %+v, %v", frames, err)
	}
}

func TestListenAddress(t *testing.T) {
	got, err := listenAddress(strings.NewReader("Delve Debugger\nDAP server listening at: 127.0.0.1:54321\n"), nil)
	if err != nil || got != "127.0.0.1:54321" {
		t.Fatalf("address %q, %v", got, err)
	}
	if _, err := listenAddress(strings.NewReader("no address\n"), nil); err == nil {
		t.Fatal("missing address did not fail")
	}
}

func readMessage(t *testing.T, rw *bufio.ReadWriter) map[string]any {
	t.Helper()
	body, err := readFrame(rw.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var msg map[string]any
	if err := json.Unmarshal(body, &msg); err != nil {
		t.Fatal(err)
	}
	return msg
}

func writeMessage(t *testing.T, rw *bufio.ReadWriter, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rw.WriteString("Content-Length: " + strconv.Itoa(len(data)) + "\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := rw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := rw.Flush(); err != nil {
		t.Fatal(err)
	}
}
