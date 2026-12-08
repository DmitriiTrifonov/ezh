package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/DmitriiTrifonov/ezh/internal/term"
)

// Options configure an agent process owned by an ezh server session.
type Options struct {
	Root     string
	Dir      string
	Worktree string // branch name when Dir is an isolated worktree
	Session  string
	Command  []string
	Env      []string
	OnOutput func(string)
	OnExit   func(string, error)
}

// Info describes an agent for the Core API.
type Info struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"` // "pty" or "acp"
	Command     []string `json:"command"`
	Dir         string   `json:"dir,omitempty"`
	Worktree    string   `json:"worktree,omitempty"`
	Permissions string   `json:"permissions,omitempty"` // ACP: ask, semi or auto
	PID         int      `json:"pid"`
	Running     bool     `json:"running"`
	ExitCode    int      `json:"exit_code"`
	Error       string   `json:"error,omitempty"`
	Log         string   `json:"log"`
}

type record struct {
	process  *term.Process
	command  []string
	dir      string
	worktree string
	log      string
}

// Hub owns agent processes. They are stopped only when the server session
// stops, not when a TUI client detaches.
type Hub struct {
	root string
	mu   sync.Mutex
	next int
	set  map[string]record
}

// NewHub creates an empty hub. Logs are written below root.
func NewHub(root string) *Hub {
	return &Hub{root: root, set: make(map[string]record)}
}

// Start launches an agent with EZH_SESSION and a terminal-compatible TERM.
func (h *Hub) Start(opt Options) (Info, error) {
	if len(opt.Command) == 0 {
		return Info{}, fmt.Errorf("agent: empty command")
	}
	h.mu.Lock()
	h.next++
	id := fmt.Sprintf("%s-%d", agentName(opt.Command[0]), h.next)
	h.mu.Unlock()

	if err := os.MkdirAll(h.root, 0o700); err != nil {
		return Info{}, err
	}
	logPath := filepath.Join(h.root, id+".log")
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return Info{}, err
	}
	p, err := term.Start(term.Options{
		Command: opt.Command,
		Dir:     opt.Dir,
		Env:     append([]string{"EZH_SESSION=" + opt.Session, "TERM=xterm-256color"}, opt.Env...),
		Width:   80,
		Height:  24,
		Log:     log,
		OnOutput: func() {
			if opt.OnOutput != nil {
				opt.OnOutput(id)
			}
		},
		OnExit: func(err error) {
			if opt.OnExit != nil {
				opt.OnExit(id, err)
			}
		},
	})
	if err != nil {
		return Info{}, err
	}
	r := record{process: p, command: append([]string(nil), opt.Command...), dir: opt.Dir, worktree: opt.Worktree, log: logPath}
	h.mu.Lock()
	h.set[id] = r
	h.mu.Unlock()
	return agentInfo(id, r), nil
}

func agentName(path string) string {
	base := filepath.Base(path)
	var b strings.Builder
	for _, r := range base {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	if b.Len() == 0 {
		return "agent"
	}
	return b.String()
}

func agentInfo(id string, r record) Info {
	p := r.process
	i := Info{ID: id, Kind: "pty", Command: append([]string(nil), r.command...), Dir: r.dir, Worktree: r.worktree, PID: p.PID(), Running: true, Log: r.log}
	select {
	case <-p.Done():
		i.Running = false
		if state := p.ProcessState(); state != nil {
			i.ExitCode = state.ExitCode()
		}
		if err := p.Err(); err != nil {
			i.Error = err.Error()
		}
	default:
	}
	return i
}

// Get returns the process and its current description.
func (h *Hub) Get(id string) (*term.Process, Info, bool) {
	h.mu.Lock()
	r, ok := h.set[id]
	h.mu.Unlock()
	if !ok {
		return nil, Info{}, false
	}
	return r.process, agentInfo(id, r), true
}

// List returns agents in creation order.
func (h *Hub) List() []Info {
	h.mu.Lock()
	ids := make([]string, 0, len(h.set))
	for id := range h.set {
		ids = append(ids, id)
	}
	h.mu.Unlock()
	sort.Slice(ids, func(i, j int) bool {
		a, _ := strconv.Atoi(ids[i][strings.LastIndexByte(ids[i], '-')+1:])
		b, _ := strconv.Atoi(ids[j][strings.LastIndexByte(ids[j], '-')+1:])
		return a < b
	})
	out := make([]Info, 0, len(ids))
	for _, id := range ids {
		if _, i, ok := h.Get(id); ok {
			out = append(out, i)
		}
	}
	return out
}

// Count returns the number of running agents.
func (h *Hub) Count() int {
	n := 0
	for _, i := range h.List() {
		if i.Running {
			n++
		}
	}
	return n
}

// Close stops all agents without waiting for them.
func (h *Hub) Close() {
	h.mu.Lock()
	list := make([]*term.Process, 0, len(h.set))
	for _, r := range h.set {
		list = append(list, r.process)
	}
	h.mu.Unlock()
	for _, p := range list {
		_ = p.Close()
	}
}
