package git

import (
	"context"
	"strconv"
	"strings"
)

// FileStatus is one entry from `git status --porcelain=v2`. Index and
// Worktree are the raw porcelain letters; '.' means unchanged.
type FileStatus struct {
	Path       string // repository-relative, slash-separated
	OldPath    string // source path of a rename or copy
	Index      byte
	Worktree   byte
	Staged     bool
	Unstaged   bool
	Untracked  bool
	Ignored    bool
	Conflicted bool
}

// Label is the two-letter porcelain status, with "??" for untracked files.
func (f FileStatus) Label() string {
	switch {
	case f.Untracked:
		return "??"
	case f.Conflicted:
		return "UU"
	}
	return string([]byte{f.Index, f.Worktree})
}

// Status is the branch and worktree state of a repository.
type Status struct {
	Branch   string // "(detached)" when HEAD is detached
	Upstream string
	Ahead    int
	Behind   int
	Files    []FileStatus
}

// Status reads `git status --porcelain=v2 --branch --ignored=matching -z`.
// It takes the write
// lock because git may refresh and lock the index while reading the worktree,
// which would otherwise race with a concurrent stage or commit.
func (r *Repo) Status(ctx context.Context) (Status, error) {
	out, err := r.write(ctx, "status", "--porcelain=v2", "--branch", "--untracked-files=normal", "--ignored=matching", "-z")
	if err != nil {
		return Status{}, err
	}
	return ParseStatus(out), nil
}

// ParseStatus parses porcelain v2 output with NUL-separated records.
func ParseStatus(out []byte) Status {
	var st Status
	records := strings.Split(string(out), "\x00")
	for i := 0; i < len(records); i++ {
		rec := records[i]
		if rec == "" {
			continue
		}
		switch rec[0] {
		case '#':
			parseStatusHeader(&st, strings.TrimPrefix(rec, "# "))
		case '1':
			fields := strings.SplitN(rec, " ", 9)
			if len(fields) == 9 {
				st.Files = append(st.Files, parseFileStatus(fields[8], fields[1]))
			}
		case '2':
			fields := strings.SplitN(rec, " ", 10)
			if len(fields) == 10 {
				f := parseFileStatus(fields[9], fields[1])
				if i+1 < len(records) {
					i++
					f.OldPath = records[i]
				}
				st.Files = append(st.Files, f)
			}
		case 'u':
			fields := strings.SplitN(rec, " ", 11)
			if len(fields) == 11 {
				f := parseFileStatus(fields[10], fields[1])
				f.Conflicted = true
				st.Files = append(st.Files, f)
			}
		case '?':
			if strings.HasPrefix(rec, "? ") {
				st.Files = append(st.Files, FileStatus{
					Path: rec[2:], Index: '?', Worktree: '?', Untracked: true, Unstaged: true,
				})
			}
		case '!':
			if strings.HasPrefix(rec, "! ") {
				st.Files = append(st.Files, FileStatus{
					Path: rec[2:], Index: '!', Worktree: '!', Ignored: true,
				})
			}
		}
	}
	return st
}

func parseStatusHeader(st *Status, line string) {
	key, value, ok := strings.Cut(line, " ")
	if !ok {
		return
	}
	switch key {
	case "branch.head":
		if value == "(detached)" {
			st.Branch = "(detached)"
		} else {
			st.Branch = value
		}
	case "branch.upstream":
		st.Upstream = value
	case "branch.ab":
		fields := strings.Fields(value)
		if len(fields) != 2 {
			return
		}
		st.Ahead, _ = strconv.Atoi(strings.TrimPrefix(fields[0], "+"))
		st.Behind, _ = strconv.Atoi(strings.TrimPrefix(fields[1], "-"))
	}
}

func parseFileStatus(path, xy string) FileStatus {
	f := FileStatus{Path: path}
	if len(xy) >= 2 {
		f.Index, f.Worktree = xy[0], xy[1]
	}
	f.Staged = f.Index != '.' && f.Index != '?'
	f.Unstaged = f.Worktree != '.' && f.Worktree != '?' && f.Worktree != '!'
	return f
}

// tracked reports whether git knows the file version in HEAD or the index.
func (f FileStatus) tracked() bool { return !f.Untracked && !f.Ignored }
