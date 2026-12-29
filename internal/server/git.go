package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/git"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
)

// collectGit hands the core's pending git request to the worker. It runs on
// the core goroutine and never executes git itself.
func (s *Session) collectGit(c *core.Core) {
	req, ok := c.TakeGitRequest()
	if !ok {
		return
	}
	// File and buffer diffs compare plain files and never need a repository.
	if s.git == nil && req.Kind != core.GitDiffFiles && req.Kind != core.GitDiffBuffer {
		return
	}
	select {
	case s.gitReqs <- req:
	default:
		c.Warn("git is busy; try again")
	}
}

func (s *Session) serveGit() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.quit:
			return
		case req := <-s.gitReqs:
			s.handleGit(req)
		}
	}
}

func (s *Session) gitContext() (context.Context, context.CancelFunc) {
	return s.gitTimeout(20 * time.Second)
}

func (s *Session) gitTimeout(d time.Duration) (context.Context, context.CancelFunc) {
	base := s.ctx
	if base == nil {
		base = context.Background()
	}
	return context.WithTimeout(base, d)
}

func (s *Session) handleGit(req core.GitRequest) {
	// File and buffer diffs work without a git repository.
	if s.git == nil && req.Kind != core.GitDiffFiles && req.Kind != core.GitDiffBuffer {
		return
	}
	ctx, cancel := s.gitContext()
	defer cancel()
	switch req.Kind {
	case core.GitRefresh:
		s.syncGit(ctx, req.Path, req.Line, req.WantLog, req.LogPath)
	case core.GitBlame:
		rel, ok := s.git.Relative(req.Path)
		if !ok {
			return
		}
		blame, err := s.git.Blame(ctx, rel, req.Line)
		if err != nil {
			return // untracked or uncommitted files simply have no blame
		}
		s.run(func(c *core.Core) { c.SetGitBlame(req.Path, req.Line, blame) })
	case core.GitStageHunk:
		if err := s.git.StageHunk(ctx, req.Hunk); err != nil {
			s.gitError("stage hunk", err)
			return
		}
		s.gitMessage("staged hunk")
		s.refreshGit(req.Path, 0)
	case core.GitRevertHunk:
		if err := s.git.RevertHunk(ctx, req.Hunk); err != nil {
			s.gitError("revert hunk", err)
			return
		}
		s.gitMessage("reverted hunk")
		s.refreshGit(req.Path, 0)
	case core.GitStageFile:
		rel, ok := s.git.Relative(req.Path)
		if !ok {
			s.gitError("stage", errors.New("file is outside the repository"))
			return
		}
		if err := s.git.StageFile(ctx, rel); err != nil {
			s.gitError("stage", err)
			return
		}
		s.gitMessage("staged " + rel)
		s.refreshGit(req.Path, 0)
	case core.GitUnstageFile:
		rel, ok := s.git.Relative(req.Path)
		if !ok {
			s.gitError("unstage", errors.New("file is outside the repository"))
			return
		}
		if err := s.git.UnstageFile(ctx, rel); err != nil {
			s.gitError("unstage", err)
			return
		}
		s.gitMessage("unstaged " + rel)
		s.refreshGit(req.Path, 0)
	case core.GitRestoreFile:
		rel, ok := s.git.Relative(req.Path)
		if !ok {
			s.gitError("restore", errors.New("file is outside the repository"))
			return
		}
		if err := s.git.RestoreFile(ctx, rel); err != nil {
			s.gitError("restore", err)
			return
		}
		s.gitMessage("discarded changes in " + rel)
		s.refreshGit(req.Path, 0)
	case core.GitCommit:
		hash, err := s.git.Commit(ctx, req.Message, req.Paths, req.Amend)
		if err != nil {
			if s.run(func(c *core.Core) { c.CommitFailed(err) }) {
				return
			}
			s.gitError("commit", err)
			return
		}
		s.run(func(c *core.Core) { c.CommitSucceeded(hash) })
		s.refreshGit("", 0)
	case core.GitLog:
		rel := ""
		if req.Path != "" {
			rel, _ = s.git.Relative(req.Path)
		}
		commits, err := s.git.Log(ctx, rel, 100)
		if err != nil {
			s.gitError("log", err)
			return
		}
		branches, _ := s.git.Branches(ctx)
		s.run(func(c *core.Core) {
			if len(branches) > 0 {
				c.UpdateGitBranches(branches)
			}
			c.SetGitLog(commits)
		})
	case core.GitShow:
		lines, err := s.git.Show(ctx, req.Commit)
		if err != nil {
			s.gitError("show", err)
			return
		}
		title := req.Commit
		if len(title) > 7 {
			title = title[:7]
		}
		s.run(func(c *core.Core) { c.SetGitShow(title, lines) })
	case core.GitDiff:
		s.loadDiff(req)
	case core.GitBranches:
		branches, err := s.git.Branches(ctx)
		if err != nil {
			s.gitError("branches", err)
			return
		}
		s.run(func(c *core.Core) { c.SetGitBranches(branches) })
	case core.GitFetch:
		netCtx, netCancel := s.gitTimeout(60 * time.Second)
		defer netCancel()
		err := s.git.Fetch(netCtx)
		s.clearGitBusy()
		if err != nil {
			s.gitError("fetch", err)
			return
		}
		s.gitMessage("fetched remotes")
		s.refreshGit("", 0)
	case core.GitPull:
		netCtx, netCancel := s.gitTimeout(60 * time.Second)
		defer netCancel()
		err := s.git.Pull(netCtx)
		s.clearGitBusy()
		if err != nil {
			s.gitError("pull", err)
			s.refreshGit("", 0)
			return
		}
		s.gitMessage("pulled upstream changes")
		s.refreshGit("", 0)
	case core.GitPush:
		netCtx, netCancel := s.gitTimeout(60 * time.Second)
		defer netCancel()
		err := s.git.Push(netCtx)
		s.clearGitBusy()
		if err != nil {
			s.gitError("push", err)
			return
		}
		s.gitMessage("pushed branch")
		s.refreshGit("", 0)
	case core.GitCheckout:
		err := s.git.Checkout(ctx, req.Branch)
		s.clearGitBusy()
		if err != nil {
			s.gitError("checkout", err)
			return
		}
		s.gitMessage("switched to " + req.Branch)
		s.refreshGit("", 0)
	case core.GitCreateBranch:
		err := s.git.CreateBranchFrom(ctx, req.Branch, req.Base)
		s.clearGitBusy()
		if err != nil {
			s.gitError("branch", err)
			return
		}
		if req.Base != "" {
			s.gitMessage("created branch " + req.Branch + " from " + req.Base)
		} else {
			s.gitMessage("created branch " + req.Branch)
		}
		s.refreshGit("", 0)
	case core.GitDeleteBranch:
		err := s.git.DeleteBranch(ctx, req.Branch, req.Force)
		s.clearGitBusy()
		if err != nil {
			s.gitError("branch -d", err)
			return
		}
		s.gitMessage("deleted branch " + req.Branch)
		s.refreshGit("", 0)
	case core.GitMergeBranch:
		err := s.git.MergeBranch(ctx, req.Branch)
		s.clearGitBusy()
		if err != nil {
			s.gitError("merge", err)
			s.refreshGit("", 0)
			return
		}
		s.gitMessage("merged " + req.Branch)
		s.refreshGit("", 0)
	case core.GitRebaseBranch:
		err := s.git.RebaseBranch(ctx, req.Branch)
		s.clearGitBusy()
		if err != nil {
			s.gitError("rebase", err)
			s.refreshGit("", 0)
			return
		}
		s.gitMessage("rebased onto " + req.Branch)
		s.refreshGit("", 0)
	case core.GitStash:
		err := s.git.Stash(ctx, req.Message)
		s.clearGitBusy()
		if err != nil {
			s.gitError("stash", err)
			return
		}
		s.gitMessage("stashed changes")
		s.refreshGit("", 0)
	case core.GitStashPop:
		err := s.git.StashPop(ctx)
		s.clearGitBusy()
		if err != nil {
			s.gitError("stash pop", err)
			s.refreshGit("", 0)
			return
		}
		s.gitMessage("restored stash")
		s.refreshGit("", 0)
	case core.GitWorktree:
		if err := s.git.WorktreeAdd(ctx, req.Dir, req.Branch, req.Create); err != nil {
			s.gitError("worktree", err)
			return
		}
		s.gitMessage("created worktree " + req.Dir)
	case core.GitDiffFiles:
		s.loadFileDiff(req)
	case core.GitDiffBuffer:
		s.loadBufferDiff(req)
	case core.GitDiffRefs:
		s.loadRefsDiff(ctx, req)
	}
}

const maxDiffBytes = 8 << 20 // 8 MiB safety cap for off-core file diffs

func readDiffFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", filepath.Base(path))
	}
	if fi.Size() > maxDiffBytes {
		return nil, fmt.Errorf("%s: file too large for diff (%d bytes > %d)", filepath.Base(path), fi.Size(), maxDiffBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxDiffBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxDiffBytes {
		return nil, fmt.Errorf("%s: file too large for diff (> %d bytes)", filepath.Base(path), maxDiffBytes)
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return nil, fmt.Errorf("%s: binary file cannot be diffed", filepath.Base(path))
	}
	return data, nil
}

// loadFileDiff compares two files on disk. The read and the diff run here,
// off the core goroutine; the core only renders the result.
func (s *Session) loadFileDiff(req core.GitRequest) {
	if len(req.Paths) != 2 {
		return
	}
	a, err := readDiffFile(req.Paths[0])
	if err != nil {
		s.gitError("diff", err)
		return
	}
	b, err := readDiffFile(req.Paths[1])
	if err != nil {
		s.gitError("diff", err)
		return
	}
	title := filepath.Base(req.Paths[0]) + " → " + filepath.Base(req.Paths[1])
	lines := core.UnifiedDiffLines(filepath.Base(req.Paths[0]), filepath.Base(req.Paths[1]), string(a), string(b))
	s.run(func(c *core.Core) { c.SetDiffView(title, lines) })
}

// loadBufferDiff compares a recorded buffer snapshot with the file on disk.
// Only the disk side is read here; the buffer is never touched.
func (s *Session) loadBufferDiff(req core.GitRequest) {
	data, err := readDiffFile(req.Path)
	if err != nil {
		s.gitError("diff", err)
		return
	}
	if strings.IndexByte(req.OldText, 0) >= 0 {
		s.gitError("diff", fmt.Errorf("%s: binary buffer cannot be diffed", filepath.Base(req.Path)))
		return
	}
	name := filepath.Base(req.Path)
	title := name + " disk → buffer"
	lines := core.UnifiedDiffLines(name, "buffer", string(data), req.OldText)
	s.run(func(c *core.Core) { c.SetDiffView(title, lines) })
}

// loadRefsDiff compares two git refs (or one ref against the worktree).
func (s *Session) loadRefsDiff(ctx context.Context, req core.GitRequest) {
	if s.git == nil {
		return
	}
	rel := ""
	if req.Path != "" {
		var ok bool
		rel, ok = s.git.Relative(req.Path)
		if !ok {
			s.gitError("diff", errors.New("file is outside the repository"))
			return
		}
	}
	text, err := s.git.DiffRefs(ctx, req.RefA, req.RefB, rel)
	if err != nil {
		s.gitError("diff", err)
		return
	}
	title := req.RefA
	if req.RefB != "" {
		title += " → " + req.RefB
	} else {
		title += " → worktree"
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	s.run(func(c *core.Core) { c.SetDiffView(title, lines) })
}

func (s *Session) clearGitBusy() {
	s.run(func(c *core.Core) { c.SetGitBusy("") })
}

// syncGit loads status, branches, and the diff of path, then hands them to the
// core in one call so the UI never shows a half-updated file.
func (s *Session) syncGit(ctx context.Context, path string, line int, wantLog bool, logPath string) {
	status, err := s.git.Status(ctx)
	if err != nil {
		s.gitError("status", err)
		return
	}
	branches, _ := s.git.Branches(ctx)
	var head, work []git.Hunk
	rel, ok := s.git.Relative(path)
	if ok {
		if files, err := s.git.Diff(ctx, rel, git.DiffHead); err == nil {
			head = flattenHunks(files, rel)
		}
		if files, err := s.git.Diff(ctx, rel, git.DiffWorktree); err == nil {
			work = flattenHunks(files, rel)
		}
	}
	var blame git.Blame
	haveBlame := false
	if ok && line > 0 {
		if b, err := s.git.Blame(ctx, rel, line); err == nil {
			blame, haveBlame = b, true
		}
	}
	var commits []git.Commit
	haveLog := false
	if wantLog {
		logRel := ""
		if logPath != "" {
			logRel, _ = s.git.Relative(logPath)
		}
		if list, err := s.git.Log(ctx, logRel, 100); err == nil {
			commits, haveLog = list, true
		}
	}
	s.run(func(c *core.Core) {
		c.SetGitStatus(status)
		c.UpdateGitBranches(branches)
		if ok {
			c.SetGitDiff(path, head, work)
		}
		if haveBlame {
			c.SetGitBlame(path, line, blame)
		}
		if haveLog {
			c.SetGitLog(commits)
		}
	})
}

func flattenHunks(files []git.FileDiff, path string) []git.Hunk {
	var out []git.Hunk
	for _, file := range files {
		if file.Path == path || file.OldPath == path {
			out = append(out, file.Hunks...)
		}
	}
	return out
}

func (s *Session) loadDiff(req core.GitRequest) {
	ctx, cancel := s.gitContext()
	defer cancel()
	rel := ""
	if req.Path != "" {
		var ok bool
		rel, ok = s.git.Relative(req.Path)
		if !ok {
			s.gitError("diff", errors.New("file is outside the repository"))
			return
		}
	}
	mode := git.DiffWorktree
	title := "Git Diff"
	if req.Staged {
		mode = git.DiffStaged
		title = "Git Diff --staged"
	}
	text, err := s.git.DiffText(ctx, rel, mode)
	if err != nil {
		s.gitError("diff", err)
		return
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = []string{"(no changes)"}
	}
	s.run(func(c *core.Core) { c.SetGitDiffText(title, lines) })
}

func (s *Session) refreshGit(path string, line int) {
	if s.git == nil {
		return
	}
	if path != "" {
		s.run(func(c *core.Core) { c.RequestGitRefresh(path) })
		return
	}
	s.run(func(c *core.Core) { c.RefreshGit() })
}

func (s *Session) gitMessage(text string) {
	s.run(func(c *core.Core) { c.Info(text) })
}

func (s *Session) gitError(what string, err error) {
	s.run(func(c *core.Core) { c.Warn("git " + what + ": " + err.Error()) })
}

// registerGit exposes the Core API git methods. They read the repository
// directly; writes then ask the core to reload status, so the TUI follows an
// agent's stage or commit without waiting for a keystroke.
func (s *Session) registerGit(m *rpc.Mux) {
	m.Handle(proto.MethodGitStatus, func(ctx context.Context, data json.RawMessage) (any, *rpc.Error) {
		if s.git == nil {
			return nil, rpc.InvalidParams(errors.New("the session is not in a git repository"))
		}
		var in proto.GitStatusParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		status, err := s.git.Status(ctx)
		if err != nil {
			return nil, rpc.Internal(err)
		}
		out := proto.GitStatusResult{
			Root: s.git.Root, Branch: status.Branch, Upstream: status.Upstream,
			Ahead: status.Ahead, Behind: status.Behind,
			Files: make([]proto.GitFileStatus, len(status.Files)),
		}
		for i, f := range status.Files {
			out.Files[i] = proto.GitFileStatus{
				Path: f.Path, OldPath: f.OldPath, Status: f.Label(),
				Staged: f.Staged, Unstaged: f.Unstaged,
				Untracked: f.Untracked, Conflicted: f.Conflicted,
			}
		}
		return out, nil
	})

	m.Handle(proto.MethodGitDiff, func(ctx context.Context, data json.RawMessage) (any, *rpc.Error) {
		if s.git == nil {
			return nil, rpc.InvalidParams(errors.New("the session is not in a git repository"))
		}
		var in proto.GitDiffParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		rel := in.Path
		if rel != "" && !strings.HasPrefix(rel, "/") {
			// Already repository-relative.
		} else if rel != "" {
			converted, ok := s.git.Relative(rel)
			if !ok {
				return nil, rpc.InvalidParams(errors.New("path is outside the repository"))
			}
			rel = converted
		}
		mode := git.DiffWorktree
		if in.Staged {
			mode = git.DiffStaged
		}
		text, err := s.git.DiffText(ctx, rel, mode)
		if err != nil {
			return nil, rpc.Internal(err)
		}
		files := git.ParseDiff([]byte(text))
		out := proto.GitDiffResult{Path: rel, Text: text}
		out.Files = make([]proto.GitFileDiff, len(files))
		for i, file := range files {
			out.Files[i] = proto.GitFileDiff{Path: file.Path, OldPath: file.OldPath, Hunks: wireHunks(file.Hunks)}
			out.Hunks = append(out.Hunks, wireHunks(file.Hunks)...)
		}
		return out, nil
	})

	m.Handle(proto.MethodGitStage, func(ctx context.Context, data json.RawMessage) (any, *rpc.Error) {
		if s.git == nil {
			return nil, rpc.InvalidParams(errors.New("the session is not in a git repository"))
		}
		var in proto.GitStageParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		rel, ok := s.git.Relative(in.Path)
		if !ok {
			if in.Path == "" {
				return nil, rpc.InvalidParams(errors.New("path is required"))
			}
			if filepath.IsAbs(in.Path) {
				return nil, rpc.InvalidParams(errors.New("path is outside the repository"))
			}
			rel = in.Path
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if in.Hunk != nil {
			hunk := unwireHunk(rel, *in.Hunk)
			if err := s.git.StageHunk(ctx, hunk); err != nil {
				return nil, rpc.Internal(err)
			}
		} else if err := s.git.StageFile(ctx, rel); err != nil {
			return nil, rpc.Internal(err)
		}
		s.refreshGit("", 0)
		return true, nil
	})

	m.Handle(proto.MethodGitCommit, func(ctx context.Context, data json.RawMessage) (any, *rpc.Error) {
		if s.git == nil {
			return nil, rpc.InvalidParams(errors.New("the session is not in a git repository"))
		}
		var in proto.GitCommitParams
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		hash, err := s.git.Commit(ctx, in.Message, in.Paths, in.Amend)
		if err != nil {
			return nil, rpc.Internal(err)
		}
		s.refreshGit("", 0)
		return proto.GitCommitResult{Commit: hash}, nil
	})
}

func wireHunks(hunks []git.Hunk) []proto.GitHunk {
	out := make([]proto.GitHunk, len(hunks))
	for i, h := range hunks {
		out[i] = proto.GitHunk{
			OldStart: h.OldStart, OldLines: h.OldLines,
			NewStart: h.NewStart, NewLines: h.NewLines,
			Section: h.Section, Patch: string(h.Patch()),
		}
		out[i].Lines = make([]proto.GitDiffLine, len(h.Lines))
		for j, line := range h.Lines {
			out[i].Lines[j] = proto.GitDiffLine{Kind: string(line.Kind), Text: line.Text}
		}
	}
	return out
}

func unwireHunk(path string, in proto.GitHunk) git.Hunk {
	if len(in.Lines) == 0 && in.Patch != "" {
		if files := git.ParseDiff([]byte(in.Patch)); len(files) > 0 && len(files[0].Hunks) > 0 {
			h := files[0].Hunks[0]
			if h.Path == "" {
				h.Path = path
				h.OldPath = path
			}
			return h
		}
	}
	h := git.Hunk{
		Path: path, OldPath: path,
		OldStart: in.OldStart, OldLines: in.OldLines,
		NewStart: in.NewStart, NewLines: in.NewLines, Section: in.Section,
	}
	h.Lines = make([]git.Line, len(in.Lines))
	for i, line := range in.Lines {
		kind := byte(' ')
		if line.Kind != "" {
			kind = line.Kind[0]
		}
		h.Lines[i] = git.Line{Kind: kind, Text: line.Text}
	}
	return h
}
