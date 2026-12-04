// Package dap implements the Debug Adapter Protocol transport
// (docs/ARCHITECTURE.md, section 8.1). It owns one adapter process and the
// Content-Length framed JSON messages on its stdio or TCP stream. Editor and
// session state live elsewhere; this package never touches core.
package dap

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Options configure one debug adapter process.
type Options struct {
	Name      string   // debugger name from config, e.g. "go"
	Command   []string // adapter executable and arguments
	Dir       string   // working directory
	Env       []string // extra environment entries
	Transport string   // "stdio" (default) or "tcp"
	Address   string   // fixed tcp address; empty means read it from stdout
	OnLog     func(message string)
}

// Response is one DAP response message.
type Response struct {
	Seq        int             `json:"seq"`
	RequestSeq int             `json:"request_seq"`
	Success    bool            `json:"success"`
	Command    string          `json:"command"`
	Message    string          `json:"message,omitempty"`
	Body       json.RawMessage `json:"body,omitempty"`
}

// Event is one DAP event message.
type Event struct {
	Seq   int             `json:"seq"`
	Event string          `json:"event"`
	Body  json.RawMessage `json:"body,omitempty"`
}

// Capabilities are the adapter features ezh cares about.
type Capabilities struct {
	SupportsConfigurationDoneRequest bool `json:"supportsConfigurationDoneRequest"`
	SupportsConditionalBreakpoints   bool `json:"supportsConditionalBreakpoints"`
	SupportsEvaluateForHovers        bool `json:"supportsEvaluateForHovers"`
	SupportsTerminateRequest         bool `json:"supportsTerminateRequest"`
	SupportsRestartRequest           bool `json:"supportsRestartRequest"`
}

// Thread is one thread reported by the adapter.
type Thread struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Source identifies a source file in a stack frame.
type Source struct {
	Name            string `json:"name,omitempty"`
	Path            string `json:"path,omitempty"`
	SourceReference int    `json:"sourceReference,omitempty"`
}

// StackFrame is one frame of a thread's call stack.
type StackFrame struct {
	ID        int     `json:"id"`
	Name      string  `json:"name"`
	Source    *Source `json:"source,omitempty"`
	Line      int     `json:"line,omitempty"`
	Column    int     `json:"column,omitempty"`
	EndLine   int     `json:"endLine,omitempty"`
	EndColumn int     `json:"endColumn,omitempty"`
}

// Scope is one variable scope of a stack frame.
type Scope struct {
	Name               string `json:"name"`
	VariablesReference int    `json:"variablesReference"`
	Expensive          bool   `json:"expensive"`
}

// Variable is one value in a scope or a structured value's children.
type Variable struct {
	Name               string `json:"name"`
	Value              string `json:"value"`
	Type               string `json:"type,omitempty"`
	VariablesReference int    `json:"variablesReference"`
	NamedVariables     int    `json:"namedVariables,omitempty"`
	IndexedVariables   int    `json:"indexedVariables,omitempty"`
}

// Breakpoint is the adapter's answer to setBreakpoints.
type Breakpoint struct {
	ID       int     `json:"id,omitempty"`
	Verified bool    `json:"verified"`
	Line     int     `json:"line,omitempty"`
	Source   *Source `json:"source,omitempty"`
	Message  string  `json:"message,omitempty"`
}

// Stopped describes a stopped event.
type Stopped struct {
	Reason            string `json:"reason,omitempty"`
	Description       string `json:"description,omitempty"`
	Text              string `json:"text,omitempty"`
	ThreadID          int    `json:"threadId,omitempty"`
	AllThreadsStopped bool   `json:"allThreadsStopped,omitempty"`
	HitBreakpointIDs  []int  `json:"hitBreakpointIds,omitempty"`
}

// Output is an output event.
type Output struct {
	Category string `json:"category,omitempty"`
	Output   string `json:"output"`
}

// Client is one initialized DAP connection.
type Client struct {
	opt    Options
	cmd    *exec.Cmd
	stream io.Closer
	reader io.Reader
	writer io.Writer

	mu      sync.Mutex
	wmu     sync.Mutex
	nextSeq int
	pending map[int]chan Response
	closed  bool
	done    chan struct{}

	events chan Event
	stderr *tailBuffer
	caps   Capabilities

	closeOnce sync.Once
}

type message struct {
	Seq        int             `json:"seq"`
	Type       string          `json:"type"`
	RequestSeq int             `json:"request_seq,omitempty"`
	Success    *bool           `json:"success,omitempty"`
	Command    string          `json:"command,omitempty"`
	Message    string          `json:"message,omitempty"`
	Event      string          `json:"event,omitempty"`
	Body       json.RawMessage `json:"body,omitempty"`
}

// Start launches the adapter, connects to it and performs initialize. The
// caller still has to send launch or attach and configurationDone.
func Start(ctx context.Context, opt Options) (*Client, error) {
	if len(opt.Command) == 0 || opt.Command[0] == "" {
		return nil, errors.New("dap: empty adapter command")
	}
	if opt.Transport == "" {
		opt.Transport = "stdio"
	}
	if opt.Transport != "stdio" && opt.Transport != "tcp" {
		return nil, fmt.Errorf("dap: unknown transport %q", opt.Transport)
	}
	if resolved, err := filepath.EvalSymlinks(opt.Dir); err == nil {
		opt.Dir = resolved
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
	stderr := &tailBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		stdin.Close()
		return nil, err
	}

	var (
		reader io.Reader = stdout
		writer io.Writer = stdin
		stream io.Closer = stdin
		conn   net.Conn
	)
	exit := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exit)
	}()
	if opt.Transport == "tcp" {
		_ = stdin.Close()
		addr := opt.Address
		if addr == "" {
			addr, err = listenAddress(stdout, opt.OnLog)
			if err != nil {
				_ = cmd.Process.Kill()
				<-exit
				return nil, fmt.Errorf("dap %s: %w%s", opt.Name, err, stderr.suffix())
			}
		}
		dialer := net.Dialer{Timeout: 500 * time.Millisecond}
		for {
			conn, err = dialer.DialContext(ctx, "tcp", addr)
			if err == nil {
				break
			}
			select {
			case <-ctx.Done():
				_ = cmd.Process.Kill()
				<-exit
				return nil, fmt.Errorf("dap %s: connect %s: %w", opt.Name, addr, ctx.Err())
			case <-exit:
				return nil, fmt.Errorf("dap %s: adapter exited before connect: %v%s", opt.Name, err, stderr.suffix())
			case <-time.After(100 * time.Millisecond):
			}
		}
		reader, writer, stream = conn, conn, conn
		go drain(stdout, opt.OnLog)
	} else {
		go func() {
			<-exit
			// The read loop notices EOF and fails pending requests.
		}()
	}

	c := newClient(opt, reader, writer, stream)
	c.cmd = cmd
	c.stderr = stderr
	go c.readLoop()
	go func() {
		<-exit
		c.failAll(errors.New("debug adapter exited"))
	}()

	initCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var caps Capabilities
	if err := c.Request(initCtx, "initialize", map[string]any{
		"clientID": "ezh", "clientName": "ezh", "adapterID": opt.Name,
		"pathFormat": "path", "linesStartAt1": true, "columnsStartAt1": true,
		"supportsVariableType": true, "supportsVariablePaging": false,
		"supportsRunInTerminalRequest": false, "supportsStartDebuggingRequest": false,
	}, &caps); err != nil {
		c.Close()
		_ = cmd.Process.Kill()
		<-exit
		return nil, fmt.Errorf("dap %s initialize: %w%s", opt.Name, err, stderr.suffix())
	}
	c.caps = caps
	return c, nil
}

func newClient(opt Options, r io.Reader, w io.Writer, closer io.Closer) *Client {
	return &Client{
		opt:     opt,
		reader:  r,
		writer:  w,
		stream:  closer,
		pending: make(map[int]chan Response),
		done:    make(chan struct{}),
		events:  make(chan Event, 128),
	}
}

// Events delivers adapter events in arrival order. It is closed when the
// connection goes away.
func (c *Client) Events() <-chan Event { return c.events }

// Done is closed when the adapter connection ends.
func (c *Client) Done() <-chan struct{} { return c.done }

// Capabilities reports the features the adapter announced.
func (c *Client) Capabilities() Capabilities {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.caps
}

// Request sends a DAP request and waits for its response.
func (c *Client) Request(ctx context.Context, command string, args any, out any) error {
	ch, err := c.Go(command, args)
	if err != nil {
		return err
	}
	return c.wait(ctx, command, ch, out)
}

// Go sends a request without waiting. The returned channel receives the
// response once, including unsuccessful responses.
func (c *Client) Go(command string, args any) (<-chan Response, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, errors.New("debug adapter is closed")
	}
	c.nextSeq++
	seq := c.nextSeq
	ch := make(chan Response, 1)
	c.pending[seq] = ch
	c.mu.Unlock()
	msg := map[string]any{"seq": seq, "type": "request", "command": command}
	if args != nil {
		msg["arguments"] = args
	}
	if err := c.write(msg); err != nil {
		c.mu.Lock()
		delete(c.pending, seq)
		c.mu.Unlock()
		return nil, err
	}
	return ch, nil
}

func (c *Client) wait(ctx context.Context, command string, ch <-chan Response, out any) error {
	select {
	case resp := <-ch:
		if !resp.Success {
			if resp.Message != "" {
				return fmt.Errorf("%s: %s", command, resp.Message)
			}
			return fmt.Errorf("%s failed", command)
		}
		if out == nil || len(resp.Body) == 0 || string(resp.Body) == "null" {
			return nil
		}
		return json.Unmarshal(resp.Body, out)
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return errors.New("debug adapter disconnected")
	}
}

func (c *Client) write(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if _, err := fmt.Fprintf(c.writer, "Content-Length: %d\r\n\r\n", len(data)); err != nil {
		return err
	}
	_, err = c.writer.Write(data)
	return err
}

func (c *Client) readLoop() {
	defer c.failAll(errors.New("debug adapter closed its output"))
	br := bufio.NewReaderSize(c.reader, 64<<10)
	for {
		body, err := readFrame(br)
		if err != nil {
			c.mu.Lock()
			closed := c.closed
			c.mu.Unlock()
			if !closed && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				c.log("protocol: " + err.Error())
			}
			return
		}
		var msg message
		if err := json.Unmarshal(body, &msg); err != nil {
			c.log("protocol: invalid JSON: " + err.Error())
			continue
		}
		switch msg.Type {
		case "response":
			c.mu.Lock()
			ch := c.pending[msg.RequestSeq]
			delete(c.pending, msg.RequestSeq)
			c.mu.Unlock()
			if ch != nil {
				success := msg.Success != nil && *msg.Success
				ch <- Response{
					Seq: msg.Seq, RequestSeq: msg.RequestSeq, Success: success,
					Command: msg.Command, Message: msg.Message, Body: msg.Body,
				}
			}
		case "event":
			select {
			case c.events <- Event{Seq: msg.Seq, Event: msg.Event, Body: msg.Body}:
			default:
				c.log("protocol: dropped event " + msg.Event + ": the event queue is full")
			}
		}
	}
}

func (c *Client) failAll(err error) {
	c.mu.Lock()
	wasOpen := !c.closed
	if wasOpen {
		c.closed = true
		close(c.done)
		close(c.events)
	}
	pending := c.pending
	c.pending = make(map[int]chan Response)
	c.mu.Unlock()
	for _, ch := range pending {
		select {
		case ch <- Response{Success: false, Message: err.Error()}:
		default:
		}
	}
}

// Close drops the connection and stops the adapter process.
func (c *Client) Close() {
	c.closeOnce.Do(func() {
		c.failAll(errors.New("debug adapter closed"))
		if c.stream != nil {
			_ = c.stream.Close()
		}
		if c.cmd != nil && c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
	})
}

func (c *Client) log(s string) {
	if c.opt.OnLog != nil {
		c.opt.OnLog(s)
	}
}

// readFrame reads one Content-Length framed JSON message.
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
				return nil, fmt.Errorf("dap: bad Content-Length %q", value)
			}
			length = n
		}
	}
	if length < 0 {
		return nil, errors.New("dap: message without Content-Length")
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	return body, nil
}

var listenPattern = regexp.MustCompile(`(?i)(?:listening|listen(?:ing)? at)[^0-9A-Za-z]*(?:tcp://)?(\[[0-9a-fA-F:]+\]|[0-9A-Za-z._-]+:\d+)`)

// listenAddress reads stdout lines until the adapter prints its DAP address.
func listenAddress(r io.Reader, logf func(string)) (string, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			if logf != nil {
				logf(strings.TrimRight(line, "\r\n"))
			}
			if m := listenPattern.FindStringSubmatch(line); m != nil {
				return strings.TrimRight(m[1], ".,;"), nil
			}
		}
		if err != nil {
			return "", errors.New("adapter did not print a listening address")
		}
	}
}

func drain(r io.Reader, logf func(string)) {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := br.ReadString('\n')
		if line != "" && logf != nil {
			logf(strings.TrimRight(line, "\r\n"))
		}
		if err != nil {
			return
		}
	}
}

// tailBuffer keeps the last few KiB of adapter stderr for error messages.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

const tailLimit = 8 << 10

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > tailLimit {
		b.buf = b.buf[len(b.buf)-tailLimit:]
	}
	return len(p), nil
}

func (b *tailBuffer) suffix() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := strings.TrimSpace(string(b.buf))
	if s == "" {
		return ""
	}
	return ": " + s
}
