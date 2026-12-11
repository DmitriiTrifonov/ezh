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

// Branch is one local or remote-tracking branch.
type Branch struct {
	Name     string
	Current  bool
	Remote   bool
	Upstream string
	Hash     string
	Subject  string
}

// Branches lists local branches followed by remote-tracking branches (excluding
// symbolic remote HEAD pointers such as origin/HEAD).
func (r *Repo) Branches(ctx context.Context) ([]Branch, error) {
	out, err := r.output(
		ctx, "for-each-ref",
		"--format=%(refname)%09%(refname:short)%09%(HEAD)%09%(upstream:short)%09%(objectname:short)%09%(symref)%09%(contents:subject)",
		"refs/heads", "refs/remotes",
	)
	if err != nil {
		return nil, err
	}
	var branches []Branch
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 7)
		if len(parts) < 3 {
			continue
		}
		full, name, head := parts[0], parts[1], parts[2]
		var upstream, hash, symref, subject string
		if len(parts) > 3 {
			upstream = parts[3]
		}
		if len(parts) > 4 {
			hash = parts[4]
		}
		if len(parts) > 5 {
			symref = parts[5]
		}
		if len(parts) > 6 {
			subject = parts[6]
		}
		remote := strings.HasPrefix(full, "refs/remotes/")
		if remote && (symref != "" || strings.HasSuffix(full, "/HEAD")) {
			continue
		}
		branches = append(branches, Branch{
			Name:     name,
			Current:  !remote && head == "*",
			Remote:   remote,
			Upstream: upstream,
			Hash:     hash,
			Subject:  subject,
		})
	}
	return branches, nil
}

// Remotes returns configured remote names.
func (r *Repo) Remotes(ctx context.Context) ([]string, error) {
	out, err := r.output(ctx, "remote")
	if err != nil {
		return nil, err
	}
	var remotes []string
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			remotes = append(remotes, line)
		}
	}
	return remotes, nil
}

// Fetch updates all remotes and prunes deleted remote-tracking branches.
func (r *Repo) Fetch(ctx context.Context) error {
	remotes, err := r.Remotes(ctx)
	if err != nil {
		return err
	}
	if len(remotes) == 0 {
		return errors.New("no git remotes configured")
	}
	_, err = r.write(ctx, "fetch", "--all", "--prune")
	return err
}

// Pull fetches and integrates upstream changes for the current branch.
func (r *Repo) Pull(ctx context.Context) error {
	_, err := r.write(ctx, "pull")
	return err
}

// Push pushes the current branch. When no upstream is configured yet, it sets
// upstream on origin (or the first configured remote).
func (r *Repo) Push(ctx context.Context) error {
	if _, err := r.output(ctx, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}"); err == nil {
		_, err := r.write(ctx, "push")
		return err
	}
	remotes, err := r.Remotes(ctx)
	if err != nil {
		return err
	}
	if len(remotes) == 0 {
		return errors.New("no git remotes configured")
	}
	remote := remotes[0]
	for _, name := range remotes {
		if name == "origin" {
			remote = "origin"
			break
		}
	}
	_, err = r.write(ctx, "push", "--set-upstream", remote, "HEAD")
	return err
}

func (r *Repo) hasRef(ctx context.Context, ref string) bool {
	_, err := r.output(ctx, "show-ref", "--verify", "--quiet", ref)
	return err == nil
}

// Checkout switches to an existing local branch, or creates and tracks a local
// branch when given a remote-tracking branch (such as origin/feature).
func (r *Repo) Checkout(ctx context.Context, branch string) error {
	if err := validRef(branch); err != nil {
		return err
	}
	if !r.hasRef(ctx, "refs/heads/"+branch) && r.hasRef(ctx, "refs/remotes/"+branch) {
		if local := r.localNameForRemote(ctx, branch); local != "" && r.hasRef(ctx, "refs/heads/"+local) {
			_, err := r.write(ctx, "switch", local)
			return err
		}
		_, err := r.write(ctx, "switch", "--track", branch)
		return err
	}
	_, err := r.write(ctx, "switch", branch)
	return err
}

func (r *Repo) localNameForRemote(ctx context.Context, remoteBranch string) string {
	remotes, err := r.Remotes(ctx)
	if err == nil {
		for _, remote := range remotes {
			prefix := remote + "/"
			if strings.HasPrefix(remoteBranch, prefix) {
				return strings.TrimPrefix(remoteBranch, prefix)
			}
		}
	}
	if _, rest, ok := strings.Cut(remoteBranch, "/"); ok {
		return rest
	}
	return ""
}

// CreateBranch creates branch from HEAD and switches to it.
func (r *Repo) CreateBranch(ctx context.Context, branch string) error {
	return r.CreateBranchFrom(ctx, branch, "")
}

// CreateBranchFrom creates branch starting at startPoint (e.g. main, master,
// origin/main, or a commit hash) and switches to it. When startPoint is set,
// --no-track prevents a new feature branch from tracking origin/main.
func (r *Repo) CreateBranchFrom(ctx context.Context, branch, startPoint string) error {
	if err := validRef(branch); err != nil {
		return err
	}
	startPoint = strings.TrimSpace(startPoint)
	if startPoint == "" {
		_, err := r.write(ctx, "switch", "-c", branch)
		return err
	}
	if err := validRef(startPoint); err != nil {
		return err
	}
	_, err := r.write(ctx, "switch", "--no-track", "-c", branch, startPoint)
	return err
}

// DeleteBranch removes a local branch (-d, or -D when force is true).
func (r *Repo) DeleteBranch(ctx context.Context, branch string, force bool) error {
	if err := validRef(branch); err != nil {
		return err
	}
	flag := "-d"
	if force {
		flag = "-D"
	}
	_, err := r.write(ctx, "branch", flag, branch)
	return err
}

// MergeBranch merges branch into the current branch.
func (r *Repo) MergeBranch(ctx context.Context, branch string) error {
	if err := validRef(branch); err != nil {
		return err
	}
	_, err := r.write(ctx, "merge", branch)
	return err
}

// RebaseBranch rebases the current branch onto branch.
func (r *Repo) RebaseBranch(ctx context.Context, branch string) error {
	if err := validRef(branch); err != nil {
		return err
	}
	_, err := r.write(ctx, "rebase", branch)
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
