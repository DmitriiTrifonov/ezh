package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/DmitriiTrifonov/ezh/internal/core"
)

// layoutPath keys the workspace by the absolute project directory, so two
// projects with the same folder name never share a layout.
func (s *Session) layoutPath() string {
	sum := sha256.Sum256([]byte(s.dir))
	name := hex.EncodeToString(sum[:8])
	return filepath.Join(s.opts.Paths.State, "layouts", name+".json")
}

// loadLayout restores the last workspace of this project. It runs before the
// core loop starts, so it may call the core directly.
func (s *Session) loadLayout(c *core.Core) {
	data, err := os.ReadFile(s.layoutPath())
	if err != nil {
		return
	}
	var l core.Layout
	if err := json.Unmarshal(data, &l); err != nil {
		return
	}
	c.ApplyLayout(l)
}

// saveLayout writes the workspace atomically: the shutdown path must never
// leave a half-written file behind.
func (s *Session) saveLayout(l core.Layout) {
	path := s.layoutPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	data, err := json.Marshal(l)
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
	}
}
