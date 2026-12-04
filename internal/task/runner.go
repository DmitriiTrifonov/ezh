// Package task runs build, test and lint tasks (docs/ARCHITECTURE.md,
// section 4.2). Commands come from the project's .ezh.toml; the runner is
// owned by the server and survives client detach.
package task

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxOutput is how much of a task's output stays in memory. The complete log
// is on disk.
const maxOutput = 256 << 10

// Spec is one named task.
type Spec struct {
	Name    string
	Command []string
	Dir     string // relative to Root, optional
}

// Run is one execution of a task.
type Run struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Command  []string  `json:"command"`
	Running  bool      `json:"running"`
	ExitCode int       `json:"exit_code"`
	Error    string    `json:"error,omitempty"`
	Log      string    `json:"log,omitempty"`
	Started  time.Time `json:"started"`
	Ended    time.Time `json:"ended,omitempty"`
	Output   string    `json:"output,omitempty"`
	Dir      string    `json:"dir,omitempty"`
}

// Options configure a Runner.
type Options struct {
	Root   string
	LogDir string
	Env    []string
	// OnOutput is called after chunks of output (without the full text, to
	// keep the callback cheap); OnExit after a run finishes. Both run outside
	// the core goroutine and must not block.
	OnOutput func(Run)
	OnExit   func(Run)
}

// Runner owns task processes. It is safe for concurrent use.
type Runner struct {
	opt   Options
	ctx   context.Context
	mu    sync.Mutex
	n     int
	set   map[string]*run
	specs map[string]Spec
}

type run struct {
	info     Run
	cancel   context.CancelFunc
	onOutput func(Run)
	mu       sync.Mutex
	out      []byte
	log      *os.File
}

// NewRunner creates a runner; Close stops everything it started.
func NewRunner(opt Options) *Runner {
	return &Runner{opt: opt, ctx: context.Background(), set: make(map[string]*run), specs: make(map[string]Spec)}
}

// SetSpecs replaces the named tasks the runner can start.
func (r *Runner) SetSpecs(specs map[string]Spec) {
	r.mu.Lock()
	r.specs = make(map[string]Spec, len(specs))
	for name, spec := range specs {
		spec.Name = name
		r.specs[name] = spec
	}
	r.mu.Unlock()
}

// Specs returns the configured task names, sorted.
func (r *Runner) Specs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.specs))
	for name := range r.specs {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Spec returns one configured task.
func (r *Runner) Spec(name string) (Spec, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	spec, ok := r.specs[name]
	return spec, ok
}

// StartName starts a configured task by name.
func (r *Runner) StartName(name string) (Run, error) {
	spec, ok := r.Spec(name)
	if !ok {
		return Run{}, fmt.Errorf("unknown task %q", name)
	}
	return r.Start(spec)
}

// SetContext replaces the context cancelled when the session stops.
func (r *Runner) SetContext(ctx context.Context) { r.ctx = ctx }

// Start launches one task. The command runs in Root (or Root/Dir).
func (r *Runner) Start(spec Spec) (Run, error) {
	if len(spec.Command) == 0 {
		return Run{}, errors.New("task: empty command")
	}
	dir := r.opt.Root
	if spec.Dir != "" {
		if filepath.IsAbs(spec.Dir) {
			dir = spec.Dir
		} else {
			dir = filepath.Join(dir, spec.Dir)
		}
	}
	r.mu.Lock()
	r.n++
	id := fmt.Sprintf("%s-%d", specName(spec.Name), r.n)
	r.mu.Unlock()

	if err := os.MkdirAll(r.opt.LogDir, 0o700); err != nil {
		return Run{}, err
	}
	logPath := filepath.Join(r.opt.LogDir, id+".log")
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return Run{}, err
	}
	ctx, cancel := context.WithCancel(r.ctx)
	cmd := exec.CommandContext(ctx, spec.Command[0], spec.Command[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), r.opt.Env...)
	rr := &run{
		info: Run{
			ID: id, Name: spec.Name, Command: append([]string(nil), spec.Command...),
			Running: true, Log: logPath, Started: time.Now(), Dir: dir,
		},
		cancel:   cancel,
		onOutput: r.opt.OnOutput,
		log:      log,
	}
	cmd.Stdout = rr
	cmd.Stderr = rr
	r.mu.Lock()
	r.set[id] = rr
	r.mu.Unlock()

	go func() {
		err := cmd.Run()
		cancel()
		rr.mu.Lock()
		rr.info.Running = false
		rr.info.Ended = time.Now()
		if err != nil {
			var ee *exec.ExitError
			switch {
			case errors.As(err, &ee):
				rr.info.ExitCode = ee.ExitCode()
			case ctx.Err() != nil:
				rr.info.ExitCode = -1
			default:
				rr.info.ExitCode = -1
				rr.info.Error = err.Error()
			}
		}
		rr.log.Close()
		info := rr.snapshotLocked()
		rr.mu.Unlock()
		if r.opt.OnExit != nil {
			r.opt.OnExit(info)
		}
	}()
	return rr.snapshot(), nil
}

// Write appends output to the run and its log.
func (r *run) Write(p []byte) (int, error) {
	r.mu.Lock()
	_, _ = r.log.Write(p)
	r.out = append(r.out, p...)
	if len(r.out) > maxOutput {
		r.out = append([]byte(nil), r.out[len(r.out)-maxOutput/2:]...)
	}
	info := r.snapshotLocked()
	onOutput := r.onOutput
	r.mu.Unlock()
	if onOutput != nil {
		onOutput(info)
	}
	return len(p), nil
}

// Stop cancels a running task. Canceled tasks get exit code -1.
func (r *Runner) Stop(id string) bool {
	r.mu.Lock()
	rr := r.set[id]
	r.mu.Unlock()
	if rr == nil {
		return false
	}
	rr.mu.Lock()
	running := rr.info.Running
	rr.mu.Unlock()
	if running {
		rr.cancel()
	}
	return running
}

// Get returns one run, including its in-memory output.
func (r *Runner) Get(id string) (Run, bool) {
	r.mu.Lock()
	rr := r.set[id]
	r.mu.Unlock()
	if rr == nil {
		return Run{}, false
	}
	return rr.snapshot(), true
}

// List returns runs in start order.
func (r *Runner) List() []Run {
	r.mu.Lock()
	ids := make([]string, 0, len(r.set))
	for id := range r.set {
		ids = append(ids, id)
	}
	r.mu.Unlock()
	sort.Slice(ids, func(i, j int) bool {
		return seq(ids[i]) < seq(ids[j])
	})
	out := make([]Run, 0, len(ids))
	for _, id := range ids {
		if run, ok := r.Get(id); ok {
			out = append(out, run)
		}
	}
	return out
}

// Close stops every running task.
func (r *Runner) Close() {
	r.mu.Lock()
	list := make([]*run, 0, len(r.set))
	for _, rr := range r.set {
		list = append(list, rr)
	}
	r.mu.Unlock()
	for _, rr := range list {
		rr.cancel()
	}
}

func (rr *run) snapshot() Run {
	rr.mu.Lock()
	defer rr.mu.Unlock()
	info := rr.snapshotLocked()
	info.Output = string(rr.out)
	return info
}

func (rr *run) snapshotLocked() Run {
	info := rr.info
	info.Command = append([]string(nil), rr.info.Command...)
	return info
}

func specName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	if b.Len() == 0 {
		return "task"
	}
	return b.String()
}

func seq(id string) int {
	i := strings.LastIndexByte(id, '-')
	if i < 0 {
		return 0
	}
	n, _ := strconv.Atoi(id[i+1:])
	return n
}
