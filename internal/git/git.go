// Package git wraps the git CLI and models status, diffs, hunks, blame,
// commits and the operations the editor offers on them.
//
// Every command runs in a repository root with a clean, C locale, and write
// operations are serialized. The editor core never runs git itself: the
// session owns a Repo and answers asynchronous requests.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// Repo is one git worktree. Root is the absolute path reported by
// `git rev-parse --show-toplevel`.
type Repo struct {
	Root string

	mu sync.Mutex // serializes commands that change the repository
}

// Discover returns the worktree root that contains dir.
func Discover(ctx context.Context, dir string) (string, error) {
	if dir == "" {
		return "", errors.New("no directory")
	}
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel")
	cmd.Env = commandEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	root := strings.TrimSpace(string(out))
	if root == "" {
		return "", errors.New("git did not report a worktree root")
	}
	return canonical(root), nil
}

// Open wraps an existing worktree root.
func Open(root string) *Repo {
	return &Repo{Root: canonical(root)}
}

// canonical resolves symlinks, including for paths that do not exist yet, so
// a macOS /var temp directory compares equal to git's /private/var answer.
func canonical(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	var tail []string
	for dir := abs; ; dir = filepath.Dir(dir) {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return abs
		}
		tail = append(tail, filepath.Base(dir))
	}
}

func commandEnv() []string {
	return append(os.Environ(), "LC_ALL=C", "LANGUAGE=C", "GIT_TERMINAL_PROMPT=0")
}

func (r *Repo) args(args ...string) []string {
	return append([]string{"-C", r.Root, "-c", "core.quotepath=false"}, args...)
}

// output runs a read-only git command.
func (r *Repo) output(ctx context.Context, args ...string) ([]byte, error) {
	return r.execute(ctx, nil, args...)
}

// input runs a read-only git command with stdin.
func (r *Repo) input(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	return r.execute(ctx, stdin, args...)
}

// write runs a command that changes the repository. Write commands are
// serialized so two stage/commit operations cannot race.
func (r *Repo) write(ctx context.Context, args ...string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.execute(ctx, nil, args...)
}

// writeInput is write with stdin.
func (r *Repo) writeInput(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.execute(ctx, stdin, args...)
}

func (r *Repo) execute(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", r.args(args...)...)
	cmd.Env = commandEnv()
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("git %s: %s", args[0], msg)
	}
	return stdout.Bytes(), nil
}

// Relative returns path relative to the worktree root in slash form. ok is
// false when path is outside the repository.
func (r *Repo) Relative(path string) (string, bool) {
	abs := canonical(path)
	rel, err := filepath.Rel(r.Root, abs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// Absolute turns a repository-relative path from git output into an absolute
// path.
func (r *Repo) Absolute(rel string) string {
	return filepath.Join(r.Root, filepath.FromSlash(rel))
}

// Contains reports whether path belongs to this worktree.
func (r *Repo) Contains(path string) bool {
	_, ok := r.Relative(path)
	return ok
}

// HasHead reports whether the repository has at least one commit.
func (r *Repo) HasHead(ctx context.Context) bool {
	_, err := r.output(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
	return err == nil
}

// ShowHEAD returns the contents of path at HEAD, with tracked=false when path
// is not tracked in HEAD (e.g. a newly created file or an unborn repository).
func (r *Repo) ShowHEAD(ctx context.Context, path string) (string, bool, error) {
	rel, ok := r.Relative(path)
	if !ok {
		return "", false, nil
	}
	out, err := r.output(ctx, "show", "HEAD:"+rel)
	if err != nil {
		return "", false, nil
	}
	return string(out), true, nil
}

// IsIgnored reports whether path is matched by .gitignore rules.
func (r *Repo) IsIgnored(ctx context.Context, path string) bool {
	rel, ok := r.Relative(path)
	if !ok {
		return false
	}
	_, err := r.output(ctx, "check-ignore", "-q", "--", rel)
	return err == nil
}

// StatusText is a short human summary for the status line and messages.
func (s Status) StatusText() string {
	if s.Branch == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString(s.Branch)
	if s.Ahead > 0 {
		fmt.Fprintf(&b, " ↑%d", s.Ahead)
	}
	if s.Behind > 0 {
		fmt.Fprintf(&b, " ↓%d", s.Behind)
	}
	if n := len(s.Files); n > 0 {
		fmt.Fprintf(&b, " ●%d", n)
	}
	return b.String()
}
