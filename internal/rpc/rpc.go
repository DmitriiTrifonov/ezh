// Package rpc implements the JSON-RPC 2.0 transport used by the Core API.
//
// Messages are encoded as one JSON object per line over the connection, so
// the same transport works for Unix sockets and stdio pipes. The server side
// dispatches requests in order; the client side multiplexes responses by id
// and delivers notifications to handlers.
//
// See docs/ARCHITECTURE.md, sections 3 and 13.
package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Version is the JSON-RPC version every message carries.
const Version = "2.0"

// Standard JSON-RPC 2.0 error codes.
const (
	CodeParse          = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternal       = -32603
)

// Error is a JSON-RPC error object. It implements error so handlers can
// return it directly.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *Error) Error() string {
	if e.Data != nil {
		return fmt.Sprintf("%s (%d): %v", e.Message, e.Code, e.Data)
	}
	return fmt.Sprintf("%s (%d)", e.Message, e.Code)
}

// InvalidParams wraps a decoding problem in an InvalidParams error.
func InvalidParams(err error) *Error {
	return &Error{Code: CodeInvalidParams, Message: "invalid params", Data: err.Error()}
}

// Internal wraps an unexpected failure in an Internal error.
func Internal(err error) *Error {
	return &Error{Code: CodeInternal, Message: "internal error", Data: err.Error()}
}

// Request is one decoded JSON-RPC request or notification.
type Request struct {
	ID     json.RawMessage // nil for a notification
	Method string
	Params json.RawMessage
}

// Handler runs one method. It must not write to the connection itself.
type Handler func(ctx context.Context, params json.RawMessage) (any, *Error)

// ErrClosed is returned by a client whose connection is gone.
var ErrClosed = errors.New("rpc: connection closed")

// Conn is a frame codec over a byte stream. Reads are not safe for concurrent
// use; writes are serialized.
type Conn struct {
	rw  io.ReadWriteCloser
	dec *json.Decoder
	enc *json.Encoder
	wmu sync.Mutex
}

// NewConn wraps rw.
func NewConn(rw io.ReadWriteCloser) *Conn {
	dec := json.NewDecoder(rw)
	enc := json.NewEncoder(rw)
	enc.SetEscapeHTML(false)
	return &Conn{rw: rw, dec: dec, enc: enc}
}

// Read decodes the next request or notification.
func (c *Conn) Read() (Request, error) {
	var m message
	if err := c.dec.Decode(&m); err != nil {
		return Request{}, err
	}
	if m.JSONRPC != Version {
		return Request{}, fmt.Errorf("rpc: unsupported version %q", m.JSONRPC)
	}
	if m.Method == "" {
		return Request{}, errors.New("rpc: message without a method")
	}
	if len(m.ID) == 0 {
		m.ID = nil
	}
	return Request{ID: m.ID, Method: m.Method, Params: m.Params}, nil
}

// Write encodes v followed by a newline.
func (c *Conn) Write(v any) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return c.enc.Encode(v)
}

// Reply sends a successful response. A nil result is encoded as null.
func (c *Conn) Reply(id json.RawMessage, result any) error {
	return c.Write(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  any             `json:"result"`
	}{Version, id, result})
}

// ReplyError sends an error response.
func (c *Conn) ReplyError(id json.RawMessage, e *Error) error {
	return c.Write(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   *Error          `json:"error"`
	}{Version, id, e})
}

// Notify sends a notification (a request without an id).
func (c *Conn) Notify(method string, params any) error {
	return c.Write(struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}{Version, method, params})
}

// Close closes the underlying stream.
func (c *Conn) Close() error { return c.rw.Close() }

// message is the union of requests, responses and notifications on the wire.
type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Mux maps method names to handlers.
type Mux struct {
	mu         sync.RWMutex
	m          map[string]Handler
	middleware []Middleware
}

// Middleware wraps a handler. It may reject a request before it reaches the
// handler, which lets a connection apply agent policies to every method.
type Middleware func(method string, next Handler) Handler

// NewMux returns an empty method registry.
func NewMux() *Mux { return &Mux{m: make(map[string]Handler)} }

// Use appends middleware. Middleware runs in registration order around the
// handler.
func (m *Mux) Use(mw Middleware) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.middleware = append(m.middleware, mw)
}

func (m *Mux) wrap(method string, h Handler) Handler {
	m.mu.RLock()
	mws := m.middleware
	m.mu.RUnlock()
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](method, h)
	}
	return h
}

// Handle registers or replaces a method.
func (m *Mux) Handle(method string, h Handler) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.m[method] = h
}

func (m *Mux) lookup(method string) (Handler, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	h, ok := m.m[method]
	return h, ok
}

// Serve reads requests from c until the connection closes or ctx is done.
// Requests are handled one at a time so notifications keep their order; a
// handler must therefore return quickly.
func (m *Mux) Serve(ctx context.Context, c *Conn) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		req, err := c.Read()
		if err != nil {
			return err
		}
		h, ok := m.lookup(req.Method)
		if req.ID == nil {
			if ok {
				_, _ = m.wrap(req.Method, h)(ctx, req.Params) // notifications cannot report errors
			}
			continue
		}
		if !ok {
			if err := c.ReplyError(req.ID, &Error{Code: CodeMethodNotFound, Message: "method not found", Data: req.Method}); err != nil {
				return err
			}
			continue
		}
		result, rerr := m.wrap(req.Method, h)(ctx, req.Params)
		if rerr != nil {
			if err := c.ReplyError(req.ID, rerr); err != nil {
				return err
			}
			continue
		}
		if err := c.Reply(req.ID, result); err != nil {
			return err
		}
	}
}

// Client is the calling side of the protocol: it sends requests and receives
// responses and notifications.
type Client struct {
	conn *Conn

	mu       sync.Mutex
	next     uint64
	pending  map[string]chan response
	handlers map[string]func(json.RawMessage)

	done      chan struct{}
	closeOnce sync.Once
	err       error
}

type response struct {
	result json.RawMessage
	err    error
}

// NewClient starts the read loop on rw.
func NewClient(rw io.ReadWriteCloser) *Client {
	c := &Client{
		conn:     NewConn(rw),
		pending:  make(map[string]chan response),
		handlers: make(map[string]func(json.RawMessage)),
		done:     make(chan struct{}),
	}
	go c.read()
	return c
}

// Handle registers a notification handler. Handlers run on the read loop and
// must not block it for long.
func (c *Client) Handle(method string, fn func(json.RawMessage)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.handlers[method] = fn
}

// Call sends a request and waits for its result. result may be nil.
func (c *Client) Call(ctx context.Context, method string, params, result any) error {
	id, raw := c.newID()
	key := string(raw)
	ch := make(chan response, 1)
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return err
	}
	c.pending[key] = ch
	c.mu.Unlock()

	err := c.conn.Write(struct {
		JSONRPC string `json:"jsonrpc"`
		ID      uint64 `json:"id"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}{Version, id, method, params})
	if err != nil {
		c.forget(key)
		return err
	}

	select {
	case <-ctx.Done():
		c.forget(key)
		return ctx.Err()
	case <-c.done:
		// The response may have arrived just before the connection closed.
		select {
		case r := <-ch:
			return c.unmarshal(r, result)
		default:
			return ErrClosed
		}
	case r := <-ch:
		return c.unmarshal(r, result)
	}
}

func (c *Client) unmarshal(r response, result any) error {
	if r.err != nil {
		return r.err
	}
	if result == nil || len(r.result) == 0 {
		return nil
	}
	if err := json.Unmarshal(r.result, result); err != nil {
		return fmt.Errorf("rpc: decode result: %w", err)
	}
	return nil
}

func (c *Client) newID() (uint64, json.RawMessage) {
	c.mu.Lock()
	c.next++
	n := c.next
	c.mu.Unlock()
	return n, json.RawMessage(fmt.Sprintf("%d", n))
}

func (c *Client) forget(key string) {
	c.mu.Lock()
	delete(c.pending, key)
	c.mu.Unlock()
}

// Notify sends a notification.
func (c *Client) Notify(method string, params any) error {
	c.mu.Lock()
	err := c.err
	c.mu.Unlock()
	if err != nil {
		return err
	}
	return c.conn.Notify(method, params)
}

// Close closes the connection and wakes every pending call.
func (c *Client) Close() error { return c.conn.Close() }

// Done is closed when the connection is gone.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err returns why the read loop stopped, if it has.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *Client) read() {
	for {
		var m message
		if err := c.conn.dec.Decode(&m); err != nil {
			c.fail(err)
			return
		}
		if m.Method != "" {
			if m.ID != nil { // the server does not call the client yet
				_ = c.conn.ReplyError(m.ID, &Error{Code: CodeMethodNotFound, Message: "method not found", Data: m.Method})
				continue
			}
			c.mu.Lock()
			h := c.handlers[m.Method]
			c.mu.Unlock()
			if h != nil {
				h(m.Params)
			}
			continue
		}
		key := string(m.ID)
		c.mu.Lock()
		ch := c.pending[key]
		delete(c.pending, key)
		c.mu.Unlock()
		if ch != nil {
			var rerr error
			if m.Error != nil {
				rerr = m.Error
			}
			ch <- response{result: m.Result, err: rerr}
		}
	}
}

func (c *Client) fail(err error) {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.err = err
		pending := c.pending
		c.pending = make(map[string]chan response)
		c.mu.Unlock()
		for _, ch := range pending {
			ch <- response{err: ErrClosed}
		}
		close(c.done)
	})
}
