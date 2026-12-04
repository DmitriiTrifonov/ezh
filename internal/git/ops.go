package git

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Commit stages paths and commits them with message. An empty paths list
// commits every change. It returns the new commit hash.
func (r *Repo) Commit(ctx context.Context, message string, paths []string, amend bool) (string, error) {
	message = strings.TrimSpace(message)
	if message == "" {
		return "", errors.New("empty commit message")
	}
	if len(paths) == 0 {
		if !amend {
			if _, err := r.write(ctx, "add", "-A"); err != nil {
				return "", err
			}
		}
	} else if _, err := r.write(ctx, append([]string{"add", "--"}, paths...)...); err != nil {
		return "", err
	}
	args := []string{"commit", "-m", message}
	if amend {
		args = append(args, "--amend")
	}
	if len(paths) > 0 {
		args = append(args, "--")
		args = append(args, paths...)
	}
	if _, err := r.write(ctx, args...); err != nil {
		return "", err
	}
	out, err := r.output(ctx, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// Branch is one local branch.
type Branch struct {
	Name    string
	Current bool
}

// Branches lists local branches.
func (r *Repo) Branches(ctx context.Context) ([]Branch, error) {
	out, err := r.output(ctx, "for-each-ref", "--format=%(refname:short)%09%(HEAD)", "refs/heads")
	if err != nil {
		return nil, err
	}
	var branches []Branch
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if line == "" {
			continue
		}
		name, head, _ := strings.Cut(line, "\t")
		branches = append(branches, Branch{Name: name, Current: head == "*"})
	}
	return branches, nil
}

// Checkout switches to an existing branch.
func (r *Repo) Checkout(ctx context.Context, branch string) error {
	if err := validRef(branch); err != nil {
		return err
	}
	_, err := r.write(ctx, "switch", branch)
	return err
}

// CreateBranch creates branch and switches to it.
func (r *Repo) CreateBranch(ctx context.Context, branch string) error {
	if err := validRef(branch); err != nil {
		return err
	}
	_, err := r.write(ctx, "switch", "-c", branch)
	return err
}

func validRef(name string) error {
	name = strings.TrimSpace(name)
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsAny(name, " \t\r\n~^:?*[\\") {
		return fmt.Errorf("invalid branch name %q", name)
	}
	return nil
}

// Stash saves the working tree (including staged changes) and cleans it.
func (r *Repo) Stash(ctx context.Context, message string) error {
	args := []string{"stash", "push", "--include-untracked"}
	if strings.TrimSpace(message) != "" {
		args = append(args, "-m", message)
	}
	_, err := r.write(ctx, args...)
	return err
}

// StashPop restores the newest stash.
func (r *Repo) StashPop(ctx context.Context) error {
	_, err := r.write(ctx, "stash", "pop")
	return err
}

// WorktreeAdd creates a worktree at dir. With branch it checks that branch
// out (creating it when create is true).
func (r *Repo) WorktreeAdd(ctx context.Context, dir, branch string, create bool) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("empty worktree path")
	}
	if strings.HasPrefix(dir, "-") {
		return fmt.Errorf("invalid worktree path %q", dir)
	}
	args := []string{"worktree", "add"}
	if branch != "" {
		if err := validRef(branch); err != nil {
			return err
		}
		if create {
			args = append(args, "-b", branch)
		}
		args = append(args, dir)
		if !create {
			args = append(args, branch)
		}
	} else {
		args = append(args, dir)
	}
	_, err := r.write(ctx, args...)
	return err
}

// RestoreFile discards worktree changes in path.
func (r *Repo) RestoreFile(ctx context.Context, path string) error {
	_, err := r.write(ctx, "restore", "--worktree", "--", path)
	return err
}
