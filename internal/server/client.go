package server

import (
	"net"
	"sync"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// clientConn is one connection to the session: a TUI client, an agent or a
// CLI helper. Only TUI clients attach and receive frames; all of them share
// the Core API.
type clientConn struct {
	sess *Session
	conn *rpc.Conn
	mux  *rpc.Mux

	done      chan struct{}
	closeOnce sync.Once

	mu          sync.Mutex
	attached    bool
	w, h        int
	full        bool
	pending     *proto.Frame
	pendingClip string
	hasClip     bool
	pendingURL  string
	hasURL      bool
	wake        chan struct{}
	subs        map[string]bool
	watchID     string // detach this client when that agent exits

	// Agent identity and policy, set by initialize. Empty for the TUI and
	// CLI helpers; only MCP/ACP connections are gated.
	agentID string
	mode    string
	policy  config.Policy

	// Owned by the core goroutine.
	grid, prev ui.Grid
	seq        uint64
}

func newClientConn(s *Session, nc net.Conn) *clientConn {
	return &clientConn{
		sess: s,
		conn: rpc.NewConn(nc),
		done: make(chan struct{}),
		wake: make(chan struct{}, 1),
	}
}

func (cc *clientConn) serve() {
	cc.mux = rpc.NewMux()
	cc.mux.Use(cc.sess.guard(cc))
	cc.sess.register(cc)
	go cc.writer()
	_ = cc.mux.Serve(cc.sess.ctx, cc.conn)
	cc.close()
}

func (cc *clientConn) close() {
	cc.closeOnce.Do(func() {
		close(cc.done)
		_ = cc.conn.Close()
	})
}

// writer sends the pending frame. A frame that has not been sent yet is
// merged by sendFrame, so a slow client gets every change in one diff instead
// of a backlog or a full repaint.
func (cc *clientConn) writer() {
	for {
		select {
		case <-cc.done:
			return
		case <-cc.sess.ctx.Done():
			return
		case <-cc.wake:
			cc.mu.Lock()
			f := cc.pending
			cc.pending = nil
			clip := cc.pendingClip
			hasClip := cc.hasClip
			cc.pendingClip = ""
			cc.hasClip = false
			openURL := cc.pendingURL
			hasURL := cc.hasURL
			cc.pendingURL = ""
			cc.hasURL = false
			cc.mu.Unlock()
			if hasClip {
				if err := cc.conn.Notify(proto.MethodUIClipboard, proto.Clipboard{Text: clip}); err != nil {
					cc.close()
					return
				}
			}
			if hasURL {
				if err := cc.conn.Notify(proto.MethodUIOpenURL, proto.OpenURL{URL: openURL}); err != nil {
					cc.close()
					return
				}
			}
			if f == nil {
				continue
			}
			if err := cc.conn.Notify(proto.MethodUIFrame, f); err != nil {
				cc.close()
				return
			}
		}
	}
}

// sendFrame queues a frame. If the writer has not sent the previous one yet,
// the new cells are merged into it. That keeps every change while the client
// still receives diffs: replacing a dropped diff with a full frame would make
// a busy agent repaint the whole screen on every update.
func (cc *clientConn) sendFrame(f *proto.Frame) {
	cc.mu.Lock()
	if prev := cc.pending; prev != nil {
		if prev.Full || f.Full || prev.Width != f.Width || prev.Height != f.Height {
			prev.Full = true
		}
		prev.Width, prev.Height = f.Width, f.Height
		prev.Cells = append(prev.Cells, f.Cells...)
		prev.Seq = f.Seq
		prev.Cursor = f.Cursor
		prev.Title = f.Title
		prev.Mouse = f.Mouse
	} else {
		cc.pending = f
	}
	cc.mu.Unlock()
	select {
	case cc.wake <- struct{}{}:
	default:
	}
}

func (cc *clientConn) sendClipboard(text string) {
	cc.mu.Lock()
	cc.pendingClip = text
	cc.hasClip = true
	cc.mu.Unlock()
	select {
	case cc.wake <- struct{}{}:
	default:
	}
}

func (cc *clientConn) sendOpenURL(rawURL string) {
	cc.mu.Lock()
	cc.pendingURL = rawURL
	cc.hasURL = true
	cc.mu.Unlock()
	select {
	case cc.wake <- struct{}{}:
	default:
	}
}

// attach starts sending frames at the client's screen size.
func (cc *clientConn) attach(w, h int) {
	cc.sess.mu.Lock()
	cc.attached = true
	cc.sess.mu.Unlock()
	cc.mu.Lock()
	cc.w, cc.h, cc.full = max(w, 0), max(h, 0), true
	cc.mu.Unlock()
}

func (cc *clientConn) resize(w, h int) {
	cc.mu.Lock()
	cc.w, cc.h, cc.full = max(w, 0), max(h, 0), true
	cc.mu.Unlock()
}

func (cc *clientConn) invalidate() {
	cc.mu.Lock()
	cc.full = true
	cc.mu.Unlock()
}

// watch tells the session to detach this client when the agent exits. A
// client opened by `ezh agent run` uses it to return to its shell.
func (cc *clientConn) watch(id string) {
	if id == "" {
		return
	}
	cc.mu.Lock()
	cc.watchID = id
	cc.mu.Unlock()
}

func (cc *clientConn) watches(id string) bool {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	return cc.watchID != "" && cc.watchID == id
}

func (cc *clientConn) subscribe(events []string) {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	if len(events) == 0 {
		return
	}
	if cc.subs == nil {
		cc.subs = make(map[string]bool)
	}
	for _, e := range events {
		cc.subs[e] = true
	}
}

func (cc *clientConn) wants(method string) bool {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	return cc.subs[method]
}

// render draws a frame for this client. It runs on the core goroutine.
func (cc *clientConn) render(c *core.Core) {
	cc.mu.Lock()
	if !cc.attached || cc.w <= 0 || cc.h <= 0 {
		cc.mu.Unlock()
		return
	}
	w, h := cc.w, cc.h
	full := cc.full || cc.grid.W != w || cc.grid.H != h
	cc.mu.Unlock()

	c.Resize(w, h)
	cur := c.Render(&cc.grid)

	cells := make([]proto.Cell, 0, 128)
	for i, cell := range cc.grid.Cells {
		if cell.Ch == 0 {
			continue // a continuation cell is painted by its wide character
		}
		if !full && cell == cc.prev.Cells[i] {
			continue
		}
		cells = append(cells, proto.Cell{
			X:     i % w,
			Y:     i / w,
			Ch:    cell.Ch,
			Style: wireStyle(cell.Style),
		})
	}
	cc.prev.Resize(w, h)
	copy(cc.prev.Cells, cc.grid.Cells)
	cc.seq++

	cc.mu.Lock()
	cc.full = false
	cc.mu.Unlock()
	cc.sendFrame(&proto.Frame{
		Seq:    cc.seq,
		Width:  w,
		Height: h,
		Full:   full,
		Cells:  cells,
		Cursor: proto.Cursor{X: cur.X, Y: cur.Y, Shape: uint8(cur.Shape)},
		Title:  c.Title(),
		Mouse:  c.MouseCapture(),
	})
}

func wireStyle(s ui.Style) proto.Style {
	return proto.Style{Fg: uint32(s.Fg), Bg: uint32(s.Bg), Attr: uint8(s.Attr)}
}

func actionFromName(s string) (core.MouseAction, bool) {
	switch s {
	case "press":
		return core.Press, true
	case "drag":
		return core.Drag, true
	case "release":
		return core.Release, true
	case "wheel_up":
		return core.WheelUp, true
	case "wheel_down":
		return core.WheelDown, true
	case "context":
		return core.Context, true
	case "middle":
		return core.Middle, true
	}
	return 0, false
}
