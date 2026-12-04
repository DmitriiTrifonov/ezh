package term

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
	"github.com/creack/pty"
	"github.com/hinshun/vt10x"
)

// Options configure a process attached to a pseudo-terminal.
type Options struct {
	Command  []string
	Dir      string
	Env      []string
	Width    int
	Height   int
	Log      io.WriteCloser
	OnOutput func()
	OnExit   func(error)
}

// Process owns one PTY and its virtual screen. Snapshot returns an immutable
// copy, so terminal I/O never shares mutable screen state with the core.
type Process struct {
	cmd  *exec.Cmd
	file *os.File
	vt   vt10x.Terminal
	log  io.WriteCloser

	onOutput func()
	onExit   func(error)
	done     chan struct{}
	close    sync.Once
	waitOnce sync.Once
	writeMu  sync.Mutex
	waitErr  error
}

// Start launches a command in a new terminal session.
func Start(opt Options) (*Process, error) {
	if len(opt.Command) == 0 {
		return nil, errors.New("term: empty command")
	}
	w, h := opt.Width, opt.Height
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 24
	}
	cmd := exec.Command(opt.Command[0], opt.Command[1:]...)
	cmd.Dir = opt.Dir
	cmd.Env = append(os.Environ(), opt.Env...)
	file, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(w), Rows: uint16(h)})
	if err != nil {
		if opt.Log != nil {
			_ = opt.Log.Close()
		}
		return nil, err
	}
	p := &Process{
		cmd:      cmd,
		file:     file,
		vt:       vt10x.New(vt10x.WithSize(w, h), vt10x.WithWriter(file)),
		log:      opt.Log,
		onOutput: opt.OnOutput,
		onExit:   opt.OnExit,
		done:     make(chan struct{}),
	}
	var reader io.Reader = file
	if opt.Log != nil {
		reader = io.TeeReader(file, opt.Log)
	}
	go p.read(bufio.NewReader(reader))
	go p.wait()
	return p, nil
}

func (p *Process) read(r *bufio.Reader) {
	for {
		if err := p.vt.Parse(r); err != nil {
			return
		}
		if p.onOutput != nil {
			p.onOutput()
		}
	}
}

func (p *Process) wait() {
	err := p.cmd.Wait()
	p.waitOnce.Do(func() { p.waitErr = err })
	_ = p.file.Close()
	if p.log != nil {
		_ = p.log.Close()
	}
	close(p.done)
	if p.onExit != nil {
		p.onExit(err)
	}
}

// PID is the operating system process ID.
func (p *Process) PID() int { return p.cmd.Process.Pid }

// ProcessState is available after the command exits.
func (p *Process) ProcessState() *os.ProcessState { return p.cmd.ProcessState }

// Done is closed after the command exits.
func (p *Process) Done() <-chan struct{} { return p.done }

// Err returns the command's exit result after Done is closed.
func (p *Process) Err() error {
	select {
	case <-p.done:
		return p.waitErr
	default:
		return nil
	}
}

// Write sends input to the command's terminal.
func (p *Process) Write(data []byte) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	select {
	case <-p.done:
		return errors.New("term: process has exited")
	default:
	}
	_, err := p.file.Write(data)
	return err
}

// Resize changes both the PTY and virtual screen dimensions.
func (p *Process) Resize(w, h int) error {
	if w <= 0 || h <= 0 {
		return errors.New("term: dimensions must be positive")
	}
	p.vt.Resize(w, h)
	if err := pty.Setsize(p.file, &pty.Winsize{Cols: uint16(w), Rows: uint16(h)}); err != nil {
		return err
	}
	if p.onOutput != nil {
		p.onOutput()
	}
	return nil
}

// Frame is an immutable terminal screen snapshot.
type Frame struct {
	Width, Height int
	Cells         []ui.Cell
	CursorX       int
	CursorY       int
	CursorVisible bool
}

// String returns the visible characters, primarily for diagnostics and tests.
func (f Frame) String() string {
	var b strings.Builder
	for y := 0; y < f.Height; y++ {
		for x := 0; x < f.Width; x++ {
			b.WriteRune(f.Cells[y*f.Width+x].Ch)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// Snapshot copies the virtual screen.
func (p *Process) Snapshot() Frame {
	p.vt.Lock()
	defer p.vt.Unlock()
	w, h := p.vt.Size()
	f := Frame{Width: w, Height: h, Cells: make([]ui.Cell, w*h)}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			g := p.vt.Cell(x, y)
			ch := g.Char
			if ch == 0 {
				ch = ' '
			}
			st := ui.Style{Fg: color(g.FG), Bg: color(g.BG)}
			const (
				reverse   = 1 << 0
				underline = 1 << 1
				bold      = 1 << 2
				italic    = 1 << 4
			)
			if g.Mode&reverse != 0 {
				st.Attr |= ui.Reverse
			}
			if g.Mode&underline != 0 {
				st.Attr |= ui.Underline
			}
			if g.Mode&bold != 0 {
				st.Attr |= ui.Bold
			}
			if g.Mode&italic != 0 {
				st.Attr |= ui.Italic
			}
			f.Cells[y*w+x] = ui.Cell{Ch: ch, Style: st}
		}
	}
	cur := p.vt.Cursor()
	f.CursorX, f.CursorY, f.CursorVisible = cur.X, cur.Y, p.vt.CursorVisible()
	return f
}

func color(c vt10x.Color) ui.Color {
	switch c {
	case vt10x.DefaultFG, vt10x.DefaultBG:
		return ui.Default
	}
	if c.ANSI() {
		return ui.Palette(uint8(c))
	}
	return ui.RGB(uint8(c>>16), uint8(c>>8), uint8(c))
}

// Close terminates the command and releases the PTY. It is safe to call more
// than once and does not wait for an unresponsive process.
func (p *Process) Close() error {
	var err error
	p.close.Do(func() {
		if p.cmd.Process != nil {
			err = p.cmd.Process.Kill()
		}
		if closeErr := p.file.Close(); err == nil {
			err = closeErr
		}
	})
	return err
}
