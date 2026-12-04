package plugin

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// processPlugin is a plugin that runs in its own process and speaks the Core
// API JSON-RPC over the session socket, exactly like an agent client. ezh
// starts and supervises it but does not wrap its protocol
// (docs/ARCHITECTURE.md, section 10.3).
type processPlugin struct {
	name    string
	cmd     *exec.Cmd
	log     *os.File
	done    chan struct{}
	stopped bool
	mu      sync.Mutex
}

func startProcess(opts HostOptions, inst Installed) (*processPlugin, error) {
	entry, err := inst.Manifest.EntryPath(inst.Dir)
	if err != nil {
		return nil, err
	}
	log, err := OpenLog(opts.Paths, inst.Manifest.Name)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(entry)
	cmd.Dir = inst.Dir
	cmd.Stdout = log
	cmd.Stderr = log
	cmd.Env = pluginEnv(opts, inst.Manifest.Name)
	if err := os.MkdirAll(opts.Paths.PluginData(inst.Manifest.Name), 0o700); err != nil {
		log.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		log.Close()
		return nil, fmt.Errorf("start %s: %w", filepath.Base(entry), err)
	}
	p := &processPlugin{name: inst.Manifest.Name, cmd: cmd, log: log, done: make(chan struct{})}
	go p.wait(opts)
	return p, nil
}

func (p *processPlugin) wait(opts HostOptions) {
	err := p.cmd.Wait()
	_ = p.log.Close()
	close(p.done)
	p.mu.Lock()
	stopped := p.stopped
	p.mu.Unlock()
	if err != nil && !stopped && opts.OnError != nil {
		opts.OnError(p.name, fmt.Errorf("process exited: %w", err))
	}
}

func (p *processPlugin) stop() {
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		return
	}
	p.stopped = true
	p.mu.Unlock()
	select {
	case <-p.done:
		return
	default:
	}
	_ = p.cmd.Process.Signal(os.Interrupt)
	select {
	case <-p.done:
		return
	case <-time.After(2 * time.Second):
	}
	_ = p.cmd.Process.Kill()
	<-p.done
}

// pluginEnv is the parent environment without stale EZH_* values, plus the
// identity of this plugin session.
func pluginEnv(opts HostOptions, name string) []string {
	env := make([]string, 0, len(os.Environ())+6)
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "EZH_") {
			continue
		}
		env = append(env, entry)
	}
	return append(env,
		"EZH_HOME="+opts.Paths.Home,
		"EZH_SESSION="+opts.Session,
		"EZH_SOCKET="+opts.Socket,
		"EZH_CLIENT=plugin",
		"EZH_PLUGIN="+name,
		"EZH_PLUGIN_DATA="+opts.Paths.PluginData(name),
	)
}
