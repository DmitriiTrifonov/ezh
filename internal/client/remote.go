package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// ErrRestart tells the caller to reconnect after the server re-executes ezh.
var ErrRestart = errors.New("session is restarting")

// Attach connects to a session and runs the terminal until the user detaches
// or the session quits. rw is the already-connected session socket.
func Attach(rw io.ReadWriteCloser, opt Options) error {
	scr, err := tcell.NewScreen()
	if err != nil {
		return err
	}
	return attach(scr, rw, opt)
}

// attach is Attach with an injected screen, so tests can use the simulation
// screen.
func attach(scr tcell.Screen, rw io.ReadWriteCloser, opt Options) error {
	if err := scr.Init(); err != nil {
		return err
	}
	defer scr.Fini()
	scr.EnablePaste()

	cli := rpc.NewClient(rw)
	defer cli.Close()
	r := &remote{
		scr:       scr,
		cli:       cli,
		opt:       opt,
		frames:    make(chan proto.Frame, 1),
		clipboard: make(chan string, 4),
		openURL:   make(chan string, 4),
		detached:  make(chan struct{}),
		quit:      make(chan struct{}),
	}
	if opt.Mouse {
		scr.EnableMouse(tcell.MouseDragEvents)
		r.mouseOn = true
	}
	r.register()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	var init proto.InitializeResult
	err := cli.Call(ctx, proto.MethodInitialize, proto.InitializeParams{
		Protocol: proto.Version,
		Client:   "tui",
		Keys:     opt.Keys,
	}, &init)
	cancel()
	if err != nil {
		return err
	}
	if init.Protocol != proto.Version {
		return rpcVersionError(init.Protocol)
	}
	if opt.Keys != "" && init.Session.Keys != opt.Keys {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := cli.Call(ctx, proto.MethodSessionKeys, proto.KeysParams{Keys: opt.Keys}, nil)
		cancel()
		if err != nil {
			return err
		}
	}

	w, h := scr.Size()
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	err = cli.Call(ctx, proto.MethodUIAttach, proto.AttachParams{
		Width: w, Height: h, Mouse: opt.Mouse, WatchAgent: opt.Agent,
	}, nil)
	cancel()
	if err != nil {
		return err
	}

	events := make(chan tcell.Event, 256)
	stop := make(chan struct{})
	defer close(stop)
	go scr.ChannelEvents(events, stop)

	for {
		select {
		case <-opt.Done:
			return nil
		case ev := <-events:
			r.handle(ev)
			for len(events) > 0 {
				r.handle(<-events)
			}
		case f := <-r.frames:
			r.apply(f)
		case text := <-r.clipboard:
			copyToClipboard(r.scr, text)
		case rawURL := <-r.openURL:
			openExternalURL(r.scr, rawURL)
		case <-r.detached:
			return nil
		case <-r.quit:
			if r.restart {
				return ErrRestart
			}
			return nil
		case <-cli.Done():
			select {
			case <-r.detached:
				return nil
			case <-r.quit:
				if r.restart {
					return ErrRestart
				}
				return nil
			default:
			}
			if err := cli.Err(); err != nil {
				return err
			}
			return rpc.ErrClosed
		}
	}
}

type remote struct {
	scr tcell.Screen
	cli *rpc.Client
	opt Options
	p   painter

	frames    chan proto.Frame
	clipboard chan string
	openURL   chan string
	detached  chan struct{}
	quit      chan struct{}

	mouse   mouseState
	mouseOn bool // the screen currently captures the mouse
	restart bool // set before quit is closed

	detachOnce sync.Once
	quitOnce   sync.Once
}

func rpcVersionError(have int) error {
	return fmt.Errorf("session speaks protocol version %d, this client needs %d", have, proto.Version)
}

func (r *remote) register() {
	r.cli.Handle(proto.MethodUIFrame, func(p json.RawMessage) {
		var f proto.Frame
		if err := json.Unmarshal(p, &f); err != nil {
			return
		}
		// Keep one pending frame without losing intermediate cell diffs.
		select {
		case r.frames <- f:
		default:
			select {
			case previous := <-r.frames:
				f = coalesceFrames(previous, f)
			default:
			}
			select {
			case r.frames <- f:
			default:
			}
		}
	})
	r.cli.Handle(proto.MethodUIClipboard, func(p json.RawMessage) {
		var clip proto.Clipboard
		if err := json.Unmarshal(p, &clip); err != nil {
			return
		}
		select {
		case r.clipboard <- clip.Text:
		default:
			select {
			case <-r.clipboard:
			default:
			}
			select {
			case r.clipboard <- clip.Text:
			default:
			}
		}
	})
	r.cli.Handle(proto.MethodUIOpenURL, func(p json.RawMessage) {
		var req proto.OpenURL
		if err := json.Unmarshal(p, &req); err != nil {
			return
		}
		select {
		case r.openURL <- req.URL:
		default:
			select {
			case <-r.openURL:
			default:
			}
			select {
			case r.openURL <- req.URL:
			default:
			}
		}
	})
	r.cli.Handle(proto.MethodSessionDetach, func(json.RawMessage) {
		r.detachOnce.Do(func() { close(r.detached) })
	})
	r.cli.Handle(proto.MethodSessionQuit, func(p json.RawMessage) {
		var quit proto.SessionQuit
		if err := json.Unmarshal(p, &quit); err == nil {
			r.restart = quit.Restart
		}
		r.quitOnce.Do(func() { close(r.quit) })
	})
}

func coalesceFrames(previous, next proto.Frame) proto.Frame {
	if next.Full || previous.Width != next.Width || previous.Height != next.Height {
		return next
	}
	previous.Cells = append(previous.Cells, next.Cells...)
	previous.Seq = next.Seq
	previous.Cursor = next.Cursor
	previous.Title = next.Title
	return previous
}

func (r *remote) handle(ev tcell.Event) {
	switch ev := ev.(type) {
	case *tcell.EventKey:
		k := keyName(ev)
		switch k {
		case "":
		case "<C-z>":
			if suspend(r.scr) {
				r.p.repaint(r.scr)
				r.resize()
			}
		case "<Paste>":
			_ = r.cli.Notify(proto.MethodInputPasteText, proto.InputPasteText{Text: readClipboard(r.scr)})
		default:
			_ = r.cli.Notify(proto.MethodInputKey, proto.InputKey{Key: k})
		}
	case *tcell.EventMouse:
		if m, ok := r.mouse.translate(ev); ok {
			_ = r.cli.Notify(proto.MethodInputMouse, proto.InputMouse{
				X: m.X, Y: m.Y, Action: mouseAction(m.Action), Ctrl: m.Ctrl, Shift: m.Shift,
			})
		}
	case *tcell.EventPaste:
		_ = r.cli.Notify(proto.MethodInputPaste, proto.InputPaste{Start: ev.Start()})
	case *tcell.EventResize:
		r.resize()
	}
}

func (r *remote) resize() {
	w, h := r.scr.Size()
	_ = r.cli.Notify(proto.MethodUIResize, proto.Resize{Width: w, Height: h})
}

func (r *remote) apply(f proto.Frame) {
	if f.Width <= 0 || f.Height <= 0 {
		return
	}
	if f.Mouse != r.mouseOn {
		if f.Mouse {
			r.scr.EnableMouse(tcell.MouseDragEvents)
		} else {
			r.scr.DisableMouse()
		}
		r.mouseOn = f.Mouse
	}
	if f.Full || f.Width != r.p.g.W || f.Height != r.p.g.H {
		r.p.g.Resize(f.Width, f.Height)
		clear(r.p.g.Cells)
		r.p.full = true
	}
	for _, c := range f.Cells {
		if c.X < 0 || c.Y < 0 || c.X >= f.Width || c.Y >= f.Height {
			continue
		}
		r.p.g.Set(c.X, c.Y, c.Ch, wireStyle(c.Style))
	}
	cur := ui.Cursor{X: f.Cursor.X, Y: f.Cursor.Y, Shape: ui.CursorShape(f.Cursor.Shape)}
	r.p.paint(r.scr, cur, f.Title)
}

func wireStyle(s proto.Style) ui.Style {
	return ui.Style{Fg: ui.Color(s.Fg), Bg: ui.Color(s.Bg), Attr: ui.Attr(s.Attr)}
}

func mouseAction(a core.MouseAction) string {
	switch a {
	case core.Press:
		return "press"
	case core.Drag:
		return "drag"
	case core.Release:
		return "release"
	case core.WheelUp:
		return "wheel_up"
	case core.WheelDown:
		return "wheel_down"
	case core.Context:
		return "context"
	case core.Middle:
		return "middle"
	}
	return ""
}
