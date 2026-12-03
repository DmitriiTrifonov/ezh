package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"
)

type echoParams struct {
	Text  string `json:"text"`
	Count int    `json:"count"`
}

type echoResult struct {
	Text  string `json:"text"`
	Count int    `json:"count"`
}

func newPair(t *testing.T, mux *Mux) (*Client, *Conn, func()) {
	t.Helper()
	a, b := net.Pipe()
	srv := NewConn(a)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- mux.Serve(ctx, srv) }()
	client := NewClient(b)
	cleanup := func() {
		cancel()
		client.Close()
		srv.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("server did not stop")
		}
	}
	return client, srv, cleanup
}

func TestCallAndNotification(t *testing.T) {
	mux := NewMux()
	mux.Handle("echo", func(_ context.Context, p json.RawMessage) (any, *Error) {
		var in echoParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, InvalidParams(err)
		}
		return echoResult(in), nil
	})
	notified := make(chan string, 1)
	mux.Handle("ping", func(context.Context, json.RawMessage) (any, *Error) {
		notified <- "ping"
		return nil, nil
	})
	client, srv, cleanup := newPair(t, mux)
	defer cleanup()

	notes := make(chan string, 1)
	client.Handle("hello", func(p json.RawMessage) {
		var v struct{ Text string }
		if err := json.Unmarshal(p, &v); err == nil {
			notes <- v.Text
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var out echoResult
	if err := client.Call(ctx, "echo", echoParams{Text: "hi", Count: 2}, &out); err != nil {
		t.Fatal(err)
	}
	if out.Text != "hi" || out.Count != 2 {
		t.Fatalf("result %+v", out)
	}

	if err := client.Notify("ping", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-notified:
	case <-time.After(time.Second):
		t.Fatal("notification not delivered")
	}

	// Notifications flow the other way too.
	if err := srv.Notify("hello", struct{ Text string }{"there"}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-notes:
		if got != "there" {
			t.Fatalf("notification %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("client notification not delivered")
	}
}

func TestMethodNotFound(t *testing.T) {
	client, _, cleanup := newPair(t, NewMux())
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := client.Call(ctx, "nope", nil, nil)
	var rerr *Error
	if !errors.As(err, &rerr) || rerr.Code != CodeMethodNotFound {
		t.Fatalf("error %v", err)
	}
}

func TestBadParams(t *testing.T) {
	mux := NewMux()
	mux.Handle("strict", func(_ context.Context, p json.RawMessage) (any, *Error) {
		var v struct {
			N int `json:"n"`
		}
		if err := json.Unmarshal(p, &v); err != nil {
			return nil, InvalidParams(err)
		}
		return v.N, nil
	})
	client, _, cleanup := newPair(t, mux)
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := client.Call(ctx, "strict", "not an object", nil)
	var rerr *Error
	if !errors.As(err, &rerr) || rerr.Code != CodeInvalidParams {
		t.Fatalf("error %v", err)
	}
}

func TestCloseWakesCalls(t *testing.T) {
	mux := NewMux()
	mux.Handle("slow", func(context.Context, json.RawMessage) (any, *Error) {
		time.Sleep(time.Hour)
		return nil, nil
	})
	client, _, _ := newPair(t, mux)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	errs := make(chan error, 1)
	go func() { errs <- client.Call(ctx, "slow", nil, nil) }()
	time.Sleep(10 * time.Millisecond)
	client.Close()
	select {
	case err := <-errs:
		if err == nil {
			t.Fatal("call succeeded after close")
		}
	case <-time.After(time.Second):
		t.Fatal("call did not return after close")
	}
}

func TestNotificationUnknownMethodIsIgnored(t *testing.T) {
	mux := NewMux()
	client, _, cleanup := newPair(t, mux)
	defer cleanup()
	if err := client.Notify("missing", nil); err != nil {
		t.Fatal(err)
	}
	// A subsequent request still works: the server did not die.
	mux.Handle("ok", func(context.Context, json.RawMessage) (any, *Error) { return true, nil })
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var ok bool
	if err := client.Call(ctx, "ok", nil, &ok); err != nil || !ok {
		t.Fatalf("call after unknown notification: %v %v", ok, err)
	}
}
