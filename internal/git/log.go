package git

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Commit is one entry of the history.
type Commit struct {
	Hash    string
	Short   string
	Author  string
	Time    time.Time
	Refs    string
	Subject string
}

// Log reads up to limit commits, newest first. path limits the history to one
// file or directory.
func (r *Repo) Log(ctx context.Context, path string, limit int) ([]Commit, error) {
	if limit <= 0 {
		limit = 50
	}
	args := []string{
		"log", "-z", fmt.Sprintf("-n%d", limit),
		"--pretty=format:%H%x1f%h%x1f%an%x1f%at%x1f%D%x1f%s",
	}
	if path != "" {
		args = append(args, "--", path)
	}
	out, err := r.output(ctx, args...)
	if err != nil {
		return nil, err
	}
	return ParseLog(out), nil
}

// ParseLog parses records separated by NUL with unit-separated fields.
func ParseLog(out []byte) []Commit {
	records := strings.Split(string(out), "\x00")
	commits := make([]Commit, 0, len(records))
	for _, record := range records {
		record = strings.TrimPrefix(record, "\n")
		if record == "" {
			continue
		}
		fields := strings.Split(record, "\x1f")
		if len(fields) < 6 {
			continue
		}
		c := Commit{Hash: fields[0], Short: fields[1], Author: fields[2], Refs: fields[4], Subject: fields[5]}
		if sec, err := strconv.ParseInt(fields[3], 10, 64); err == nil {
			c.Time = time.Unix(sec, 0)
		}
		commits = append(commits, c)
	}
	return commits
}

// Show returns a human-readable patch of one commit.
func (r *Repo) Show(ctx context.Context, commit string) ([]string, error) {
	if strings.HasPrefix(commit, "-") || strings.ContainsAny(commit, " \t\n") {
		return nil, fmt.Errorf("invalid commit %q", commit)
	}
	out, err := r.output(ctx, "show", "--no-color", "--format=fuller", "--stat", "--patch", commit)
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimRight(string(out), "\n"), "\n"), nil
}
