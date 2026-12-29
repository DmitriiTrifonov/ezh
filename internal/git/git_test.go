package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testRepo(t *testing.T) *Repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	config := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(config, []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_SYSTEM", config)
	t.Setenv("GIT_AUTHOR_NAME", "Test Author")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test Author")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	gitCmd(t, dir, "init", "-q", "-b", "main")
	return Open(dir)
}

func gitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = commandEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func writeFile(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStatusDiffStageAndCommit(t *testing.T) {
	repo := testRepo(t)
	ctx := context.Background()
	writeFile(t, repo.Root, "a.txt", "one\ntwo\nthree\n")
	gitCmd(t, repo.Root, "add", "a.txt")
	gitCmd(t, repo.Root, "commit", "-q", "-m", "initial")

	writeFile(t, repo.Root, "a.txt", "one\nTWO\nthree\nfour\n")
	writeFile(t, repo.Root, "b.txt", "new\n")
	status, err := repo.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Branch != "main" || len(status.Files) != 2 {
		t.Fatalf("status = %+v", status)
	}
	byPath := map[string]FileStatus{}
	for _, f := range status.Files {
		byPath[f.Path] = f
	}
	if f := byPath["a.txt"]; f.Worktree != 'M' || !f.Unstaged || f.Staged {
		t.Fatalf("a.txt = %+v", f)
	}
	if f := byPath["b.txt"]; !f.Untracked || f.Label() != "??" {
		t.Fatalf("b.txt = %+v", f)
	}

	files, err := repo.Diff(ctx, "a.txt", DiffWorktree)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || len(files[0].Hunks) != 1 {
		t.Fatalf("diff = %+v", files)
	}
	hunk := files[0].Hunks[0]
	if hunk.NewStart != 1 || hunk.NewLines != 4 || len(hunk.Lines) == 0 {
		t.Fatalf("hunk = %+v", hunk)
	}
	if err := repo.StageHunk(ctx, hunk); err != nil {
		t.Fatal(err)
	}
	status, err = repo.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range status.Files {
		if f.Path == "a.txt" && (!f.Staged || f.Unstaged) {
			t.Fatalf("a.txt after stage = %+v", f)
		}
	}

	hash, err := repo.Commit(ctx, "change a", []string{"a.txt"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(hash) != 40 {
		t.Fatalf("commit hash %q", hash)
	}
	status, err = repo.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Files) != 1 || status.Files[0].Path != "b.txt" {
		t.Fatalf("status after commit = %+v", status)
	}
}

func TestStatusIncludesIgnoredFiles(t *testing.T) {
	repo := testRepo(t)
	writeFile(t, repo.Root, ".gitignore", "ignored.txt\n")
	writeFile(t, repo.Root, "ignored.txt", "secret\n")
	status, err := repo.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range status.Files {
		if file.Path == "ignored.txt" && file.Ignored {
			return
		}
	}
	t.Fatalf("ignored file missing from status: %+v", status.Files)
}

func TestAmendKeepsOneCommit(t *testing.T) {
	repo := testRepo(t)
	ctx := context.Background()
	writeFile(t, repo.Root, "a.txt", "one\n")
	gitCmd(t, repo.Root, "add", "a.txt")
	gitCmd(t, repo.Root, "commit", "-q", "-m", "first")
	writeFile(t, repo.Root, "a.txt", "one\ntwo\n")
	if _, err := repo.Commit(ctx, "first, fixed", []string{"a.txt"}, true); err != nil {
		t.Fatal(err)
	}
	commits, err := repo.Log(ctx, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 || commits[0].Subject != "first, fixed" {
		t.Fatalf("log after amend = %+v", commits)
	}
	// An empty path list with --amend only rewrites the message.
	if _, err := repo.Commit(ctx, "first, renamed", nil, true); err != nil {
		t.Fatal(err)
	}
	if commits, _ = repo.Log(ctx, "", 10); len(commits) != 1 || commits[0].Subject != "first, renamed" {
		t.Fatalf("message-only amend = %+v", commits)
	}
}

func TestCommitUntrackedPath(t *testing.T) {
	repo := testRepo(t)
	ctx := context.Background()
	writeFile(t, repo.Root, "new.txt", "hello\n")
	hash, err := repo.Commit(ctx, "add new", []string{"new.txt"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(hash) != 40 {
		t.Fatalf("hash = %q", hash)
	}
	status, err := repo.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Files) != 0 {
		t.Fatalf("status after commit = %+v", status)
	}
}

func TestRevertHunkAndStageFile(t *testing.T) {
	repo := testRepo(t)
	ctx := context.Background()
	writeFile(t, repo.Root, "a.txt", "a\nb\nc\n")
	gitCmd(t, repo.Root, "add", "a.txt")
	gitCmd(t, repo.Root, "commit", "-q", "-m", "initial")
	writeFile(t, repo.Root, "a.txt", "a\nB\nc\n")

	files, err := repo.Diff(ctx, "a.txt", DiffWorktree)
	if err != nil || len(files) != 1 || len(files[0].Hunks) != 1 {
		t.Fatalf("diff = %+v, %v", files, err)
	}
	if err := repo.RevertHunk(ctx, files[0].Hunks[0]); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(filepath.Join(repo.Root, "a.txt"))
	if string(body) != "a\nb\nc\n" {
		t.Fatalf("revert left %q", body)
	}

	writeFile(t, repo.Root, "a.txt", "a\nB\nc\n")
	if err := repo.StageFile(ctx, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := repo.UnstageFile(ctx, "a.txt"); err != nil {
		t.Fatal(err)
	}
	status, err := repo.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Files) != 1 || !status.Files[0].Unstaged {
		t.Fatalf("status = %+v", status)
	}
}

func TestUnbornRepository(t *testing.T) {
	repo := testRepo(t)
	ctx := context.Background()
	writeFile(t, repo.Root, "first.txt", "hello\n")
	status, err := repo.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Branch != "main" || len(status.Files) != 1 || !status.Files[0].Untracked {
		t.Fatalf("status = %+v", status)
	}
	if err := repo.StageFile(ctx, "first.txt"); err != nil {
		t.Fatal(err)
	}
	if err := repo.UnstageFile(ctx, "first.txt"); err != nil {
		t.Fatal(err)
	}
	if status, _ = repo.Status(ctx); len(status.Files) != 1 || !status.Files[0].Untracked {
		t.Fatalf("after unstage = %+v", status)
	}
}

func TestBlameAndLog(t *testing.T) {
	repo := testRepo(t)
	ctx := context.Background()
	writeFile(t, repo.Root, "a.txt", "first\nsecond\n")
	gitCmd(t, repo.Root, "add", "a.txt")
	gitCmd(t, repo.Root, "commit", "-q", "-m", "add a")
	writeFile(t, repo.Root, "a.txt", "first\nsecond\nthird\n")
	gitCmd(t, repo.Root, "add", "a.txt")
	gitCmd(t, repo.Root, "commit", "-q", "-m", "extend a")

	blame, err := repo.Blame(ctx, "a.txt", 2)
	if err != nil {
		t.Fatal(err)
	}
	if blame.Author != "Test Author" || blame.Summary != "add a" || blame.Time.IsZero() || blame.Uncommitted {
		t.Fatalf("blame = %+v", blame)
	}

	commits, err := repo.Log(ctx, "a.txt", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 2 || commits[0].Subject != "extend a" || commits[1].Subject != "add a" {
		t.Fatalf("log = %+v", commits)
	}
	if commits[0].Short == "" || commits[0].Hash == "" || commits[0].Time.IsZero() {
		t.Fatalf("log entry = %+v", commits[0])
	}
	lines, err := repo.Show(ctx, commits[0].Hash)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "+third") {
		t.Fatalf("show = %q", lines)
	}

	writeFile(t, repo.Root, "a.txt", "first\nsecond\nTHIRD\n")
	blame, err = repo.Blame(ctx, "a.txt", 3)
	if err != nil {
		t.Fatal(err)
	}
	if !blame.Uncommitted || blame.Author != "you" {
		t.Fatalf("uncommitted blame = %+v", blame)
	}
}

func TestParseStatusHeadersAndRename(t *testing.T) {
	out := []byte("# branch.oid abc\x00# branch.head main\x00# branch.upstream origin/main\x00" +
		"# branch.ab +2 -3\x00" +
		"1 .M N... 100644 100644 100644 abc abc a.txt\x00" +
		"2 R. N... 100644 100644 100644 abc abc R100 new.txt\x00old.txt\x00" +
		"u UU N... 100644 100644 100644 100644 abc abc abc conflict.txt\x00")
	st := ParseStatus(out)
	if st.Branch != "main" || st.Upstream != "origin/main" || st.Ahead != 2 || st.Behind != 3 {
		t.Fatalf("branch = %+v", st)
	}
	if len(st.Files) != 3 {
		t.Fatalf("files = %+v", st.Files)
	}
	if st.Files[1].OldPath != "old.txt" || !st.Files[1].Staged {
		t.Fatalf("rename = %+v", st.Files[1])
	}
	if !st.Files[2].Conflicted || st.Files[2].Label() != "UU" {
		t.Fatalf("conflict = %+v", st.Files[2])
	}
}

func TestParseDiffHandlesMultipleHunksAndNoNewline(t *testing.T) {
	diff := `diff --git a/a.txt b/a.txt
--- a/a.txt
+++ b/a.txt
@@ -1,3 +1,3 @@ func main()
 one
-two
+TWO
 three
@@ -10,2 +10,3 @@
 ten
+eleven
 twelve
\ No newline at end of file
`
	files := ParseDiff([]byte(diff))
	if len(files) != 1 || len(files[0].Hunks) != 2 {
		t.Fatalf("files = %+v", files)
	}
	if files[0].Path != "a.txt" || files[0].Hunks[0].Section != "func main()" {
		t.Fatalf("first hunk = %+v", files[0])
	}
	patch := string(files[0].Hunks[0].Patch())
	if !strings.Contains(patch, "--- a/a.txt") || !strings.Contains(patch, "+TWO") {
		t.Fatalf("patch = %q", patch)
	}
	if kind := files[0].Hunks[1].Lines[len(files[0].Hunks[1].Lines)-1].Kind; kind != '\\' {
		t.Fatalf("no-newline marker = %q", kind)
	}
}

func TestDiscover(t *testing.T) {
	repo := testRepo(t)
	sub := filepath.Join(repo.Root, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	root, err := Discover(ctx, sub)
	if err != nil {
		t.Fatal(err)
	}
	if root != repo.Root {
		t.Fatalf("root = %q, want %q", root, repo.Root)
	}
	if !repo.Contains(filepath.Join(sub, "file.txt")) {
		t.Fatal("path containment is wrong")
	}
	if rel, ok := repo.Relative(filepath.Join(sub, "file.txt")); !ok || rel != "a/b/file.txt" {
		t.Fatalf("relative path = %q, %v", rel, ok)
	}
}

func TestFetchPullPushAndBranchOps(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_SYSTEM", cfg)
	t.Setenv("GIT_AUTHOR_NAME", "Test Author")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test Author")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")

	ctx := context.Background()

	// Repo with no remotes reports a clear error on Fetch/Push.
	localOnly := testRepo(t)
	if err := localOnly.Fetch(ctx); err == nil {
		t.Fatal("Fetch with no remote succeeded")
	}
	if err := localOnly.Push(ctx); err == nil {
		t.Fatal("Push with no remote succeeded")
	}

	// Set up a bare remote and two clones.
	remoteDir := t.TempDir()
	gitCmd(t, remoteDir, "init", "--bare", "-q", "-b", "main")

	dirA := t.TempDir()
	gitCmd(t, dirA, "clone", "-q", remoteDir, ".")
	gitCmd(t, dirA, "checkout", "-q", "-b", "main")
	writeFile(t, dirA, "a.txt", "v1\n")
	gitCmd(t, dirA, "add", "a.txt")
	gitCmd(t, dirA, "commit", "-q", "-m", "initial")
	gitCmd(t, dirA, "push", "-q", "-u", "origin", "main")
	repoA := Open(dirA)

	dirB := t.TempDir()
	gitCmd(t, dirB, "clone", "-q", remoteDir, ".")
	writeFile(t, dirB, "b.txt", "from B\n")
	gitCmd(t, dirB, "add", "b.txt")
	gitCmd(t, dirB, "commit", "-q", "-m", "commit on remote main")
	gitCmd(t, dirB, "push", "-q", "origin", "main")
	gitCmd(t, dirB, "checkout", "-q", "-b", "remote-only")
	writeFile(t, dirB, "r.txt", "remote branch\n")
	gitCmd(t, dirB, "add", "r.txt")
	gitCmd(t, dirB, "commit", "-q", "-m", "remote branch commit")
	gitCmd(t, dirB, "push", "-q", "-u", "origin", "remote-only")

	// Fetch from repoA and inspect local + remote branches.
	if err := repoA.Fetch(ctx); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	branches, err := repoA.Branches(ctx)
	if err != nil {
		t.Fatalf("Branches: %v", err)
	}
	var sawLocalMain, sawOriginMain, sawOriginRemoteOnly bool
	for _, b := range branches {
		if b.Name == "origin/HEAD" {
			t.Fatalf("Branches included symbolic origin/HEAD: %+v", branches)
		}
		if b.Name == "main" && !b.Remote && b.Current {
			sawLocalMain = true
		}
		if b.Name == "origin/main" && b.Remote && b.Subject == "commit on remote main" {
			sawOriginMain = true
		}
		if b.Name == "origin/remote-only" && b.Remote {
			sawOriginRemoteOnly = true
		}
	}
	if !sawLocalMain || !sawOriginMain || !sawOriginRemoteOnly {
		t.Fatalf("branches = %+v", branches)
	}

	// Create a new branch starting at origin/main (with --no-track).
	if err := repoA.CreateBranchFrom(ctx, "feat/from-main", "origin/main"); err != nil {
		t.Fatalf("CreateBranchFrom: %v", err)
	}
	st, err := repoA.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Branch != "feat/from-main" {
		t.Fatalf("branch = %q, want feat/from-main", st.Branch)
	}
	if st.Upstream != "" {
		t.Fatalf("new branch unexpectedly tracks %q", st.Upstream)
	}
	if _, err := os.Stat(filepath.Join(dirA, "b.txt")); err != nil {
		t.Fatalf("b.txt from origin/main missing on new branch: %v", err)
	}

	// Push sets upstream automatically when none is configured.
	writeFile(t, dirA, "feat.txt", "hello\n")
	gitCmd(t, dirA, "add", "feat.txt")
	gitCmd(t, dirA, "commit", "-q", "-m", "feat commit")
	if err := repoA.Push(ctx); err != nil {
		t.Fatalf("Push: %v", err)
	}
	if st, _ = repoA.Status(ctx); st.Upstream != "origin/feat/from-main" {
		t.Fatalf("upstream after Push = %q, want origin/feat/from-main", st.Upstream)
	}

	// Checkout remote-only branch creates a tracking local branch.
	if err := repoA.Checkout(ctx, "origin/remote-only"); err != nil {
		t.Fatalf("Checkout remote: %v", err)
	}
	if st, _ = repoA.Status(ctx); st.Branch != "remote-only" || st.Upstream != "origin/remote-only" {
		t.Fatalf("status after remote checkout = %+v", st)
	}

	// Switch back to main and Pull the remote commit.
	if err := repoA.Checkout(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	if err := repoA.Pull(ctx); err != nil {
		t.Fatalf("Pull: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dirA, "b.txt")); err != nil {
		t.Fatalf("b.txt missing after Pull: %v", err)
	}

	// Merge feat/from-main into main and then delete it safely (-d).
	if err := repoA.MergeBranch(ctx, "feat/from-main"); err != nil {
		t.Fatalf("MergeBranch: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dirA, "feat.txt")); err != nil {
		t.Fatalf("feat.txt missing after MergeBranch: %v", err)
	}
	if err := repoA.DeleteBranch(ctx, "feat/from-main", false); err != nil {
		t.Fatalf("DeleteBranch: %v", err)
	}

	// Rebase remote-only onto main.
	if err := repoA.Checkout(ctx, "remote-only"); err != nil {
		t.Fatal(err)
	}
	if err := repoA.RebaseBranch(ctx, "main"); err != nil {
		t.Fatalf("RebaseBranch: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dirA, "feat.txt")); err != nil {
		t.Fatalf("feat.txt missing after RebaseBranch: %v", err)
	}
}

func TestDiffRefs(t *testing.T) {
	repo := testRepo(t)
	ctx := context.Background()
	writeFile(t, repo.Root, "a.txt", "one\ntwo\nthree\n")
	gitCmd(t, repo.Root, "add", "a.txt")
	gitCmd(t, repo.Root, "commit", "-q", "-m", "initial")

	// Branch off and change a.txt so main and feature differ by one line.
	gitCmd(t, repo.Root, "checkout", "-q", "-b", "feature")
	writeFile(t, repo.Root, "a.txt", "one\nTWO\nthree\n")
	gitCmd(t, repo.Root, "commit", "-q", "-am", "change")
	gitCmd(t, repo.Root, "checkout", "-q", "main")

	out, err := repo.DiffRefs(ctx, "main", "feature", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "-two") || !strings.Contains(out, "+TWO") {
		t.Fatalf("DiffRefs main feature =\n%s", out)
	}
	if !strings.Contains(out, "@@") {
		t.Fatalf("DiffRefs missing hunk header:\n%s", out)
	}

	// A path filter limits the diff to that file.
	writeFile(t, repo.Root, "b.txt", "other\n")
	gitCmd(t, repo.Root, "add", "b.txt")
	gitCmd(t, repo.Root, "commit", "-q", "-m", "add b")
	out, err = repo.DiffRefs(ctx, "main", "feature", "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "b.txt") {
		t.Fatalf("path filter leaked other files:\n%s", out)
	}

	// With an empty refB the diff is against the worktree.
	writeFile(t, repo.Root, "a.txt", "one\nTWO\nthree\nFOUR\n")
	out, err = repo.DiffRefs(ctx, "HEAD", "", "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "+FOUR") {
		t.Fatalf("worktree diff missing +FOUR:\n%s", out)
	}
}

func TestDiffRefsRejectsLeadingDash(t *testing.T) {
	var r Repo
	if _, err := r.DiffRefs(context.Background(), "--output=/tmp/pwn", "HEAD", ""); err == nil {
		t.Fatal("expected error for refA starting with '-'")
	}
	if _, err := r.DiffRefs(context.Background(), "HEAD", "-U0", ""); err == nil {
		t.Fatal("expected error for refB starting with '-'")
	}
}
