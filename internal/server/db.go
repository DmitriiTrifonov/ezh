package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/db"
)

// buildDBConns converts configured databases into worker connections. The
// manager never sees config.toml; the core only gets display metadata.
func (s *Session) buildDBConns() []db.Conn {
	if len(s.opts.Databases) == 0 {
		return nil
	}
	names := make([]string, 0, len(s.opts.Databases))
	for name := range s.opts.Databases {
		names = append(names, name)
	}
	sort.Strings(names)
	conns := make([]db.Conn, 0, len(names))
	for _, name := range names {
		cfg := s.opts.Databases[name]
		timeout := 30 * time.Second
		if cfg.Timeout != "" {
			if d, err := time.ParseDuration(cfg.Timeout); err == nil && d > 0 {
				timeout = d
			}
		}
		conns = append(conns, db.Conn{
			Name:     name,
			Driver:   db.Driver(cfg.Driver),
			URL:      cfg.URL,
			URLEnv:   cfg.URLEnv,
			Host:     cfg.Host,
			Port:     cfg.Port,
			User:     cfg.User,
			Database: cfg.Database,
			Path:     cfg.Path,
			Root:     s.dir,
			ReadOnly: cfg.ReadOnly,
			Timeout:  timeout,
			Command:  cfg.Command,
		})
	}
	return conns
}

// collectDB hands the core's pending database request to the worker. It runs
// on the core goroutine and never starts a CLI process itself.
func (s *Session) collectDB(c *core.Core) {
	if s.db == nil {
		return
	}
	req, ok := c.TakeDBRequest()
	if !ok {
		return
	}
	select {
	case s.dbReqs <- req:
	default:
		c.Warn("database worker is busy; try again")
	}
}

func (s *Session) serveDB() {
	defer s.db.CancelAll()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.quit:
			return
		case req := <-s.dbReqs:
			s.handleDB(req)
		}
	}
}

func (s *Session) handleDB(req core.DBRequest) {
	if s.db == nil {
		return
	}
	switch req.Kind {
	case core.DBQuery:
		go func() {
			res, err := s.db.Query(context.Background(), req.Conn, req.SQL)
			if s.run(func(c *core.Core) { c.SetDBResult(req.Seq, req.Conn, res, err) }) && err == nil {
				s.appendDBHistory(req.SQL)
			}
		}()
	case core.DBCancel:
		s.db.Cancel(req.Conn)
	case core.DBSchema:
		go func() {
			tables, err := s.db.Schema(context.Background(), req.Conn)
			s.run(func(c *core.Core) { c.SetDBSchema(req.Seq, req.Conn, tables, err) })
		}()
	}
}

func (s *Session) loadDBHistory() []string {
	if s.dbHistPath == "" {
		return nil
	}
	data, err := os.ReadFile(s.dbHistPath)
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var q string
		if err := json.Unmarshal([]byte(line), &q); err == nil && strings.TrimSpace(q) != "" {
			out = append(out, q)
		}
	}
	if len(out) > 200 {
		out = out[len(out)-200:]
	}
	return out
}

func (s *Session) appendDBHistory(sql string) {
	sql = strings.TrimSpace(sql)
	if sql == "" || s.dbHistPath == "" {
		return
	}
	line, err := json.Marshal(sql)
	if err != nil {
		return
	}
	s.dbHistMu.Lock()
	defer s.dbHistMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.dbHistPath), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(s.dbHistPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(line, '\n'))
	_ = f.Close()
}
