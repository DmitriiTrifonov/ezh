// Package server runs a session: the Unix socket, the core loop and the
// attached clients (docs/ARCHITECTURE.md, sections 3 and 13).
package server

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/agent"
	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/db"
	"github.com/DmitriiTrifonov/ezh/internal/git"
	"github.com/DmitriiTrifonov/ezh/internal/lsp"
	"github.com/DmitriiTrifonov/ezh/internal/plugin"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/syntax"
	"github.com/DmitriiTrifonov/ezh/internal/task"
)

// debounce coalesces the bursts of events one save produces (write, chmod,
// rename) into one reload.
const debounce = 40 * time.Millisecond

// Options configure a session.
type Options struct {
	Paths     config.Paths
	Name      string // session name, see NameForDir
	Path      string // file to open, "" for a scratch buffer
	Dir       string // working directory, default: the process directory
	Editor    config.Editor
	Agents    config.Agents
	Languages map[string]config.Language
	Debuggers map[string]config.Debugger // DAP adapters by name; defaults when nil
	Databases map[string]config.Database // database tool window connections
	SpannerCG config.SpannerCG
	// MCP is the shared [mcp] server set (docs/tasks/24-shared-mcp.md): one
	// declarative list filtered by profile/offline and passed to ACP agents in
	// session/new mcpServers. The legacy SpannerCG section keeps working as
	// the lowest layer for the server name "spannercg".
	MCP config.MCP
	// MCPProfile is the session-level profile selection (EZH_MCP_PROFILE);
	// a per-agent --mcp-profile flag overrides it when set.
	MCPProfile string
	// MCPOffline excludes servers without an authoritative allow_offline
	// (EZH_MCP_OFFLINE=1); project config can never disable it.
	MCPOffline bool
	// Version is the ezh version ACP agents see in clientInfo; empty means
	// "dev", so an agent that requires the field still connects.
	Version string
	// Notify shows a desktop notification; nil disables it (tests).
	Notify func(title, body string)
}

// Session owns one editor state and serves it to clients.
type Session struct {
	opts Options
	core *core.Core
	dir  string

	sock      *socketFiles
	ln        net.Listener
	w         *fileWatcher
	agents    *agent.Hub
	agentReqs chan core.AgentRequest

	git     *git.Repo
	gitReqs chan core.GitRequest

	db         *db.Manager
	dbReqs     chan core.DBRequest
	dbHistMu   sync.Mutex
	dbHistPath string

	project config.Project
	journal *agent.Journal

	tasks         *task.Runner
	taskReqs      chan core.TaskRequest
	testReqs      chan core.TestRequest
	testMu        sync.Mutex
	testRuns      map[string]testRunMeta
	activeTestID  string
	testOutNotify chan struct{}

	notify func(title, body string)

	acpMu    sync.Mutex
	acpSet   map[string]*acpAgent
	acpNext  int
	rpcSet   map[string]*piRPCAgent
	rpcNext  int
	chatReqs chan core.ChatRequest
	ptyAuto  map[string]bool

	questionsMu  sync.Mutex
	questions    []*questionEntry
	questionNext int

	approvalsMu  sync.Mutex
	approvals    []*approvalEntry
	approvalNext int

	lsp            *lsp.Manager
	lspQueue       *lspQueue
	lspReqs        chan core.LSPRequest
	lspVersions    map[string]uint64
	lspActionsMu   sync.Mutex
	lspActions     []lsp.CodeAction
	lspActionPath  string
	lspStatusLang  string
	lspStatusText  string
	lspStatusDiags int

	debugReqs chan core.DebugRequest

	syntaxReqs chan core.SyntaxRequest

	extEdits chan externalEdit

	plugins        *plugin.Host
	pluginReqs     chan core.PluginRequest
	pluginVersions map[string]uint64

	ctx     context.Context
	cancel  context.CancelFunc
	restart atomic.Bool

	calls     chan call
	quit      chan struct{}
	stopOnce  sync.Once
	err       error
	acceptErr chan error

	lastSelection proto.SelectionResult
	haveSelection bool

	mu      sync.Mutex
	clients map[*clientConn]struct{}

	reviewsMu sync.Mutex
	reviews   map[string]*reviewProposal

	wg       sync.WaitGroup // the accept loop
	clientsW sync.WaitGroup // per-connection goroutines
	ideWg    sync.WaitGroup
	agentWg  sync.WaitGroup // the :agent worker
	taskWg   sync.WaitGroup // the :task worker
	acpWg    sync.WaitGroup // the :agent acp chat worker
	lspWg    sync.WaitGroup // the language-server worker
	gitWg    sync.WaitGroup // the git worker
	dbWg     sync.WaitGroup // the database worker
	pluginWg sync.WaitGroup // the plugin worker
	debugWg  sync.WaitGroup // the debugger worker
	syntaxWg sync.WaitGroup // the background syntax parser
	extWg    sync.WaitGroup // background review loader for unopened/new agent edits
	idePort  atomic.Int64
}

type externalEdit struct {
	agentID string
	path    string
}

type call struct {
	fn   func(*core.Core)
	done chan struct{}
}

// New creates a session and binds its socket. It does not start serving;
// call Serve for that.
func New(opt Options) (*Session, error) {
	if err := ValidName(opt.Name); err != nil {
		return nil, err
	}
	if len(opt.Languages) == 0 {
		opt.Languages = config.DefaultLanguages()
	}
	if len(opt.Debuggers) == 0 {
		opt.Debuggers = config.DefaultDebuggers()
	}
	syntax.SetGrammarDir(opt.Paths.Grammars)
	c, err := core.New(opt.Editor, opt.Path)
	if err != nil {
		return nil, err
	}
	w, _ := newWatcher()
	w.setSkipRoots(opt.Paths.Home)
	s := &Session{
		opts:           opt,
		core:           c,
		w:              w,
		agents:         agent.NewHub(filepath.Join(opt.Paths.State, "agents")),
		agentReqs:      make(chan core.AgentRequest, 8),
		gitReqs:        make(chan core.GitRequest, 16),
		dbReqs:         make(chan core.DBRequest, 16),
		lspQueue:       newLSPQueue(),
		lspReqs:        make(chan core.LSPRequest, 16),
		lspVersions:    make(map[string]uint64),
		debugReqs:      make(chan core.DebugRequest, 16),
		syntaxReqs:     make(chan core.SyntaxRequest, 8),
		pluginReqs:     make(chan core.PluginRequest, 16),
		reviews:        make(map[string]*reviewProposal),
		pluginVersions: make(map[string]uint64),
		calls:          make(chan call),
		quit:           make(chan struct{}),
		acceptErr:      make(chan error, 1),
		clients:        make(map[*clientConn]struct{}),
	}
	s.dir = opt.Dir
	if s.dir == "" {
		if dir, err := os.Getwd(); err == nil {
			s.dir = dir
		} else {
			s.dir = filepath.Dir(opt.Path)
		}
	}
	if abs, err := filepath.Abs(s.dir); err == nil {
		s.dir = abs
	}
	projectName := ""
	if opt.Name != "" && opt.Name != NameForDir(s.dir) {
		projectName = opt.Name
	}
	c.SetProject(s.dir, projectName)
	project, err := config.LoadProject(s.dir)
	if err != nil {
		w.close()
		return nil, err
	}
	s.project = project
	s.notify = opt.Notify
	s.journal = agent.NewJournal(filepath.Join(opt.Paths.State, "agents"))
	s.acpSet = make(map[string]*acpAgent)
	s.rpcSet = make(map[string]*piRPCAgent)
	s.chatReqs = make(chan core.ChatRequest, 8)
	s.taskReqs = make(chan core.TaskRequest, 8)
	s.testReqs = make(chan core.TestRequest, 8)
	s.testRuns = make(map[string]testRunMeta)
	s.testOutNotify = make(chan struct{}, 1)
	s.extEdits = make(chan externalEdit, 32)
	s.tasks = task.NewRunner(task.Options{
		Root:     s.dir,
		LogDir:   filepath.Join(opt.Paths.State, "tasks"),
		Env:      []string{"EZH_SESSION=" + opt.Name},
		OnOutput: s.taskOutputChunk,
		OnExit:   s.taskExit,
	})
	specs := make(map[string]task.Spec, len(project.Tasks))
	for name, t := range project.Tasks {
		specs[name] = task.Spec{Command: t.Command, Dir: t.Dir}
	}
	s.tasks.SetSpecs(specs)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	if root, err := git.Discover(ctx, s.dir); err == nil {
		repo := git.Open(root)
		if opt.Path == "" || repo.Contains(opt.Path) {
			s.git = repo
			c.SetGitRepo(root)
		}
	}
	cancel()
	s.db = db.NewManager(s.buildDBConns())
	s.dbHistPath = filepath.Join(opt.Paths.State, "databases", "history.jsonl")
	c.SetDatabases(s.db.Infos())
	c.SetDBHistory(s.loadDBHistory())
	s.loadLayout(c)
	s.lsp = lsp.NewManager(lsp.ManagerOptions{
		Languages: opt.Languages, InstallDir: opt.Paths.LSP, Dir: s.dir,
		OnDiagnostics: s.lspDiagnostics,
		OnStatus:      s.lspStatus,
		OnLog:         s.lspLog,
	})
	s.sock, err = listen(opt.Paths, opt.Name)
	if err != nil {
		w.close()
		return nil, err
	}
	s.ln = s.sock.ln
	s.plugins = plugin.NewHost(plugin.HostOptions{
		Paths: opt.Paths, Session: opt.Name, Socket: s.sock.actual, ProjectDir: s.dir,
		API: pluginAPI{s}, OnError: s.pluginError,
	})
	s.w.setAll(c.WatchPaths())
	return s, nil
}

// Serve runs the accept loop and the core loop until Stop, a :q in the
// editor, or ctx is cancelled. The socket and pid file are removed on the way
// out; a panic keeps the unsaved buffer under state/recover.
func (s *Session) Serve(ctx context.Context) (err error) {
	s.ctx, s.cancel = context.WithCancel(ctx)
	if s.lsp != nil {
		s.lsp.SetContext(s.ctx)
	}
	s.tasks.SetContext(s.ctx)
	defer func() {
		restarting := s.Restarting()
		if !restarting {
			s.closeClients()
		}
		s.cancel()
		s.stop(nil)
		if s.plugins != nil {
			s.plugins.Close()
		}
		s.pluginWg.Wait()
		s.agentWg.Wait()
		s.acpWg.Wait()
		s.closeAllACP()
		s.taskWg.Wait()
		s.ideWg.Wait()
		s.lspWg.Wait()
		s.gitWg.Wait()
		s.dbWg.Wait()
		s.debugWg.Wait()
		s.syntaxWg.Wait()
		s.extWg.Wait()
		s.CloseAllReviews()
		s.agents.Close()
		s.tasks.Close()
		if s.lsp != nil {
			s.lsp.CloseAll()
		}
		_ = s.ln.Close()
		s.wg.Wait()
		// Close clients once more after the accept loop has stopped: a
		// connection accepted while the earlier closeClients ran would
		// otherwise stay blocked in Read and wedge clientsW.Wait.
		s.closeClients()
		s.clientsW.Wait()
		s.w.close()
		s.sock.close()
		if r := recover(); r != nil {
			err = s.crash(r)
		}
	}()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.accept()
	}()
	if s.opts.Agents.ClaudeIDE {
		s.ideWg.Add(1)
		go s.serveIDE()
	}
	s.agentWg.Add(1)
	go func() {
		defer s.agentWg.Done()
		s.serveAgentRequests()
	}()
	s.taskWg.Add(1)
	go func() {
		defer s.taskWg.Done()
		s.serveTaskRequests()
	}()
	s.acpWg.Add(1)
	go func() {
		defer s.acpWg.Done()
		s.serveChatRequests()
	}()
	s.lspWg.Add(1)
	go func() {
		defer s.lspWg.Done()
		s.serveLSP()
	}()
	s.pluginWg.Add(1)
	go func() {
		defer s.pluginWg.Done()
		s.servePlugins()
	}()
	s.debugWg.Add(1)
	go func() {
		defer s.debugWg.Done()
		s.serveDebug()
	}()
	s.syntaxWg.Add(1)
	go func() {
		defer s.syntaxWg.Done()
		s.serveSyntax()
	}()
	s.extWg.Add(1)
	go func() {
		defer s.extWg.Done()
		s.serveExternalEdits()
	}()
	s.gitWg.Add(1)
	go func() {
		defer s.gitWg.Done()
		s.serveGit()
	}()
	s.dbWg.Add(1)
	go func() {
		defer s.dbWg.Done()
		s.serveDB()
	}()
	s.collectLSP(s.core)
	s.collectGit(s.core)
	s.collectDB(s.core)
	s.updateLSPStatus(s.core)
	s.loop()
	return s.err
}

// crash writes the unsaved buffer and a crash log, both under EZH_HOME.
func (s *Session) crash(r any) error {
	stack := debug.Stack()
	fmt.Fprintf(os.Stderr, "ezh session %s crashed: %v\n", s.opts.Name, r)
	if f, err := s.core.SaveRecovery(filepath.Join(s.opts.Paths.State, "recover")); err != nil {
		fmt.Fprintln(os.Stderr, "ezh: could not save unsaved changes:", err)
	} else if f != "" {
		fmt.Fprintln(os.Stderr, "ezh: unsaved changes saved to", f)
	}
	if err := os.MkdirAll(s.opts.Paths.Logs, 0o700); err == nil {
		log := filepath.Join(s.opts.Paths.Logs, "crash-"+time.Now().Format("20060102-150405")+".log")
		body := fmt.Sprintf("ezh session %s\npanic: %v\n\n%s", s.opts.Name, r, stack)
		if os.WriteFile(log, []byte(body), 0o600) == nil {
			fmt.Fprintln(os.Stderr, "ezh: crash log:", log)
		}
	}
	return fmt.Errorf("panic: %v", r)
}

// Stop asks the session to shut down.
func (s *Session) Stop() { s.stop(nil) }

// Restarting reports whether the session should re-execute ezh after cleanup.
func (s *Session) Restarting() bool { return s.restart.Load() }

func (s *Session) stop(err error) {
	s.stopOnce.Do(func() {
		if err != nil {
			s.err = err
		}
		close(s.quit)
	})
}

// Name returns the session name.
func (s *Session) Name() string { return s.opts.Name }

// Socket is the path of the Unix socket (in $TMPDIR when the path is long).
func (s *Session) Socket() string { return s.sock.actual }

func (s *Session) accept() {
	for {
		nc, err := s.ln.Accept()
		if err != nil {
			select {
			case <-s.quit:
				return
			case <-s.ctx.Done():
				return
			default:
			}
			select {
			case s.acceptErr <- err:
			default:
			}
			return
		}
		cc := newClientConn(s, nc)
		s.mu.Lock()
		s.clients[cc] = struct{}{}
		s.mu.Unlock()
		s.clientsW.Add(1)
		go func() {
			defer s.clientsW.Done()
			defer s.removeClient(cc)
			cc.serve()
		}()
	}
}

func (s *Session) removeClient(cc *clientConn) {
	s.mu.Lock()
	delete(s.clients, cc)
	s.mu.Unlock()
	cc.close()
}

func (s *Session) closeClients() {
	s.mu.Lock()
	list := make([]*clientConn, 0, len(s.clients))
	for cc := range s.clients {
		list = append(list, cc)
	}
	s.mu.Unlock()
	for _, cc := range list {
		_ = cc.conn.Notify(proto.MethodSessionQuit, proto.SessionQuit{Restart: s.Restarting()})
		cc.close()
	}
}

// detachWatching closes clients that were opened just to follow one agent,
// so `ezh agent run` returns to the shell when the agent exits.
func (s *Session) detachWatching(id string) {
	s.mu.Lock()
	list := make([]*clientConn, 0, len(s.clients))
	for cc := range s.clients {
		if cc.watches(id) {
			list = append(list, cc)
		}
	}
	s.mu.Unlock()
	for _, cc := range list {
		_ = cc.conn.Notify(proto.MethodSessionDetach, nil)
		cc.close()
	}
}

func (s *Session) loop() {
	var reload <-chan time.Time
	var timer *time.Timer
	pendingOpen := make(map[string]string) // open path -> externalReviewAgent at event time
	pendingExt := make(map[string]string)  // unopened/new project path -> externalReviewAgent
	persisted := false
	persist := func() {
		if persisted {
			return
		}
		persisted = true
		s.saveLayout(s.core.Layout())
	}
	reset := func() {
		if timer == nil {
			timer = time.NewTimer(debounce)
		} else {
			timer.Reset(debounce)
		}
		reload = timer.C
	}
	events, errs := s.w.events(), s.w.errors()
	for {
		select {
		case <-s.ctx.Done():
			persist()
			s.stop(nil)
			return
		case <-s.quit:
			persist()
			return
		case c := <-s.calls:
			c.fn(s.core)
			s.collectLSP(s.core)
			s.collectSavedLSP(s.core)
			s.collectGit(s.core)
			s.collectDB(s.core)
			s.collectSyntax(s.core)
			s.collectPluginRequest(s.core)
			if req, ok := s.core.TakeAgentRequest(); ok {
				select {
				case s.agentReqs <- req:
				default:
					s.core.Warn("too many :agent commands; try again")
				}
			}
			if req, ok := s.core.TakeTaskRequest(); ok {
				select {
				case s.taskReqs <- req:
				default:
					s.core.Warn("too many :task commands; try again")
				}
			}
			if req, ok := s.core.TakeTestRequest(); ok {
				select {
				case s.testReqs <- req:
				default:
					s.core.Warn("too many test requests; try again")
				}
			}
			if text, ok := s.core.TakeClipboard(); ok {
				s.sendClipboard(text)
			}
			if rawURL, ok := s.core.TakeOpenURL(); ok {
				s.sendOpenURL(rawURL)
			}
			if wrap, ok := s.core.TakeWrapSave(); ok {
				s.saveEditorWrap(wrap)
			}
			if mode, ok := s.core.TakeScrollSave(); ok {
				s.saveEditorMouseScroll(mode)
			}
			if req, ok := s.core.TakeChatRequest(); ok {
				select {
				case s.chatReqs <- req:
				default:
					s.core.Warn("too many chat actions; try again")
				}
			}
			if req, ok := s.core.TakeLSPRequest(); ok {
				select {
				case s.lspReqs <- req:
				default:
					s.core.Warn("too many language-server requests; try again")
				}
			}
			if req, ok := s.core.TakeDebugRequest(); ok {
				select {
				case s.debugReqs <- req:
				default:
					s.core.Warn("too many debugger requests; try again")
				}
			}
			s.updateLSPStatus(s.core)
			s.broadcastSelection(s.core)
			s.syncWatch()
			if s.core.Quit() {
				persist()
				close(c.done)
				s.stop(nil)
				continue
			}
			s.renderClients()
			close(c.done)
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			agentID := s.externalReviewAgent()
			if openPath, projPaths := s.w.handleEvent(ev); openPath != "" {
				if prev := pendingOpen[openPath]; prev == "" || agentID != "" {
					pendingOpen[openPath] = agentID
				}
				reset()
			} else if len(projPaths) > 0 && agentID != "" {
				for _, p := range projPaths {
					pendingExt[p] = agentID
				}
				reset()
			}
		case err, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			if err != nil {
				s.core.Warn("file watcher: " + err.Error())
				s.renderClients()
			}
		case <-reload:
			reload = nil
			for path, evAgent := range pendingOpen {
				agentID := evAgent
				if agentID == "" {
					agentID = s.externalReviewAgent()
				}
				if agentID != "" && s.agentAuto(agentID) {
					s.core.DiskChangedPath(path)
					delete(pendingOpen, path)
					continue
				}
				before, oldText, beforeErr := s.core.BufferTextPath(path)
				s.core.DiskChangedPath(path)
				if agentID != "" && beforeErr == nil {
					if after, newText, err := s.core.BufferTextPath(path); err == nil && after.Version != before.Version && newText != oldText {
						s.core.NoteAgentEdit(agentID, path, oldText, before.Version, after.Version)
						if s.isSessionAutoAgent(agentID) {
							s.core.MarkAgentSessionAuto(agentID, path)
						}
						if _, active := s.core.ActiveReview(); !active {
							_, _ = s.core.OpenChangeset(agentID)
						}
					}
				}
				delete(pendingOpen, path)
			}
			for path, agentID := range pendingExt {
				delete(pendingExt, path)
				select {
				case s.extEdits <- externalEdit{agentID: agentID, path: path}:
				default:
				}
			}
			s.collectLSP(s.core)
			s.collectGit(s.core)
			s.collectDB(s.core)
			s.updateLSPStatus(s.core)
			s.renderClients()
		case err := <-s.acceptErr:
			s.stop(err)
		}
	}
}

// syncWatch follows opened, closed and replaced editor buffers, plus the
// project tree while an external review agent is running in a project root.
func (s *Session) syncWatch() {
	projRoot := ""
	if s.externalReviewAgent() != "" && shouldWatchProjectRoot(s.dir) {
		projRoot = s.dir
	}
	s.w.sync(s.core.WatchPaths(), projRoot)
}

const maxExternalReviewBytes = 1 << 20 // 1 MiB

// serveExternalEdits handles unopened or newly-created project files touched on
// disk by a running agent off the core goroutine.
func (s *Session) serveExternalEdits() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case ev := <-s.extEdits:
			s.handleExternalEdit(ev)
		}
	}
}

func (s *Session) handleExternalEdit(ev externalEdit) {
	if ev.agentID == "" || ev.path == "" || s.agentAuto(ev.agentID) {
		return
	}
	fi, err := os.Stat(ev.path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxExternalReviewBytes {
		return
	}
	data, err := os.ReadFile(ev.path)
	if err != nil || len(data) > maxExternalReviewBytes {
		return
	}
	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	if bytes.IndexByte(sample, 0) >= 0 {
		return // skip binary files
	}
	if s.git != nil {
		ctx, cancel := context.WithTimeout(s.ctx, 2*time.Second)
		ignored := s.git.IsIgnored(ctx, ev.path)
		cancel()
		if ignored {
			return
		}
	}
	alreadyOpen := false
	if !s.run(func(c *core.Core) {
		_, _, err := c.BufferTextPath(ev.path)
		alreadyOpen = err == nil
	}) {
		return
	}
	if alreadyOpen {
		return
	}
	baseline := ""
	tracked := false
	if s.git != nil {
		ctx, cancel := context.WithTimeout(s.ctx, 2*time.Second)
		baseline, tracked, _ = s.git.ShowHEAD(ctx, ev.path)
		cancel()
		if tracked && baseline == string(data) {
			return
		}
	}
	s.run(func(c *core.Core) {
		if _, _, err := c.BufferTextPath(ev.path); err == nil {
			return
		}
		if err := c.Open(ev.path); err != nil {
			return
		}
		after, newText, err := c.BufferTextPath(ev.path)
		if err != nil {
			return
		}
		if tracked && baseline == newText {
			return
		}
		c.NoteAgentEdit(ev.agentID, ev.path, baseline, 0, after.Version)
		if s.git != nil && !tracked {
			c.MarkAgentCreated(ev.agentID, ev.path)
		}
		if s.isSessionAutoAgent(ev.agentID) {
			c.MarkAgentSessionAuto(ev.agentID, ev.path)
		}
		if _, active := c.ActiveReview(); !active {
			_, _ = c.OpenChangeset(ev.agentID)
		}
	})
}

// run executes fn on the core goroutine and waits for it.
func (s *Session) run(fn func(*core.Core)) bool {
	done := make(chan struct{})
	select {
	case s.calls <- call{fn: fn, done: done}:
	case <-s.quit:
		return false
	}
	select {
	case <-done:
		return true
	case <-s.quit:
		return false
	}
}

// call runs fn and returns its result.
func (s *Session) call(fn func(*core.Core) any) (any, bool) {
	var result any
	if !s.run(func(c *core.Core) { result = fn(c) }) {
		return nil, false
	}
	return result, true
}

// renderClients paints a frame for every attached TUI client. It runs on the
// core goroutine.
func (s *Session) renderClients() {
	s.mu.Lock()
	list := make([]*clientConn, 0, len(s.clients))
	for cc := range s.clients {
		if cc.attached {
			list = append(list, cc)
		}
	}
	s.mu.Unlock()
	for _, cc := range list {
		cc.render(s.core)
	}
}

func (s *Session) sendClipboard(text string) {
	s.mu.Lock()
	list := make([]*clientConn, 0, len(s.clients))
	for cc := range s.clients {
		if cc.attached {
			list = append(list, cc)
		}
	}
	s.mu.Unlock()
	for _, cc := range list {
		cc.sendClipboard(text)
	}
}

func (s *Session) sendOpenURL(rawURL string) {
	s.mu.Lock()
	list := make([]*clientConn, 0, len(s.clients))
	for cc := range s.clients {
		if cc.attached {
			list = append(list, cc)
		}
	}
	s.mu.Unlock()
	for _, cc := range list {
		cc.sendOpenURL(rawURL)
	}
}

func (s *Session) saveEditorWrap(wrap bool) {
	if s.opts.Paths.Config == "" {
		return
	}
	if err := config.SaveEditorWrap(s.opts.Paths.ConfigFile(), wrap); err != nil {
		s.core.Warn("save config.toml: " + err.Error())
	}
}

func (s *Session) saveEditorMouseScroll(mode string) {
	if s.opts.Paths.Config == "" {
		return
	}
	if err := config.SaveEditorMouseScroll(s.opts.Paths.ConfigFile(), mode); err != nil {
		s.core.Warn("save config.toml: " + err.Error())
	}
}

func (s *Session) invalidateClients() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for cc := range s.clients {
		cc.invalidate()
	}
}

func (s *Session) attachedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for cc := range s.clients {
		if cc.attached {
			n++
		}
	}
	return n
}

// info describes the session; it reads core fields, so call it in s.call.
func (s *Session) info(c *core.Core) proto.SessionInfo {
	b := c.BufferInfo()
	return proto.SessionInfo{
		Name:   s.opts.Name,
		PID:    os.Getpid(),
		Dir:    s.dir,
		Path:   b.Path,
		Keys:   c.Keys(),
		Agents: s.agents.Count() + s.acpRunning(),
	}
}
