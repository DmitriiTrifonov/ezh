package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Journal is the structured action log of MCP and ACP agents. Each agent gets
// one JSON Lines file below the state directory; the PTY transcript is a
// separate, raw log.
type Journal struct {
	dir string
	mu  sync.Mutex
}

// Entry is one recorded agent action.
type Entry struct {
	Time   time.Time `json:"time"`
	Agent  string    `json:"agent"`
	Method string    `json:"method"`
	Detail string    `json:"detail,omitempty"`
	Result string    `json:"result,omitempty"` // "ok", "denied", "asked", "error"
}

// NewJournal creates a journal that writes below dir.
func NewJournal(dir string) *Journal { return &Journal{dir: dir} }

func (j *Journal) path(agent string) string {
	name := SanitizeName(agent)
	return filepath.Join(j.dir, name+".jsonl")
}

// Append records one entry. Failures are ignored: a missing journal must not
// stop an agent's work.
func (j *Journal) Append(e Entry) {
	if j == nil || e.Agent == "" {
		return
	}
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	data, err := json.Marshal(e)
	if err != nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := os.MkdirAll(j.dir, 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(j.path(e.Agent), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(data, '\n'))
}

// Read returns the journal of one agent, formatted for a scratch buffer.
// Lines that are not valid JSON are shown verbatim so a partially written
// entry is not lost.
func (j *Journal) Read(agent string) (string, error) {
	data, err := os.ReadFile(j.path(agent))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var e Entry
		if json.Unmarshal([]byte(line), &e) != nil {
			b.WriteString(line)
			b.WriteByte('\n')
			continue
		}
		b.WriteString(e.Time.Format("15:04:05"))
		b.WriteString("  ")
		b.WriteString(e.Method)
		if e.Result != "" {
			b.WriteString(" [")
			b.WriteString(e.Result)
			b.WriteString("]")
		}
		if e.Detail != "" {
			b.WriteString("  ")
			b.WriteString(e.Detail)
		}
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// SanitizeName keeps letters, digits, '-' and '_' and replaces everything
// else with '-'. It is used for agent IDs and journal file names.
func SanitizeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "mcp"
	}
	return out
}
