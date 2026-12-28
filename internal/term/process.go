package term

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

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

	viewMu       sync.Mutex
	history      []screenLine
	historyStart int
	parseMode    terminalParseMode

	onOutput func()
	onExit   func(error)
	done     chan struct{}
	readDone chan struct{}
	close    sync.Once
	waitOnce sync.Once
	writeMu  sync.Mutex
	waitErr  error
}

// maxWinsize is the largest PTY size: pty.Winsize stores columns and rows in
// uint16, so a bigger value would wrap to zero and send a 0x0 resize to the
// application.
const maxWinsize = 1<<16 - 1

// Start launches a command in a new terminal session.
func Start(opt Options) (*Process, error) {
	if len(opt.Command) == 0 {
		return nil, errors.New("term: empty command")
	}
	w, h := opt.Width, opt.Height
	if w <= 0 || w > maxWinsize {
		w = 80
	}
	if h <= 0 || h > maxWinsize {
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
		readDone: make(chan struct{}),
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
	defer close(p.readDone)
	for {
		if err := p.parseAvailable(r); err != nil {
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
	// Let the reader drain output the process wrote just before exiting.
	// Closing the PTY master first can discard bytes still queued on the
	// slave, and would also race with the reader's TeeWriter log write.
	select {
	case <-p.readDone:
	case <-time.After(100 * time.Millisecond):
		_ = p.file.Close()
		<-p.readDone
	}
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

// Size returns the virtual screen dimensions.
func (p *Process) Size() (int, int) {
	p.viewMu.Lock()
	defer p.viewMu.Unlock()
	p.vt.Lock()
	defer p.vt.Unlock()
	return p.vt.Size()
}

// Resize changes both the PTY and virtual screen dimensions. Columns and rows
// outside 1..65535 are rejected: a zero or wrapped size would crash terminal
// applications that must render a positive window.
func (p *Process) Resize(w, h int) error {
	if w <= 0 || h <= 0 {
		return errors.New("term: dimensions must be positive")
	}
	if w > maxWinsize || h > maxWinsize {
		return errors.New("term: dimensions are too large")
	}
	p.viewMu.Lock()
	p.vt.Lock()
	p.captureShrinkHistoryLocked(h)
	p.vt.Unlock()
	p.vt.Resize(w, h)
	err := pty.Setsize(p.file, &pty.Winsize{Cols: uint16(w), Rows: uint16(h)})
	p.viewMu.Unlock()
	if err != nil {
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
	Mouse         bool // the application enabled mouse reporting
	MouseMotion   bool // it expects motion (1002/1003) tracking
	MouseSGR      bool // it expects SGR (1006) mouse reports
	HistoryRows   int
	Scrolled      bool
	ScrollTop     int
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

// Snapshot copies the live virtual screen.
func (p *Process) Snapshot() Frame {
	return p.SnapshotAt(-1)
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
