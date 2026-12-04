package git

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Blame is the commit and author of one line.
type Blame struct {
	Commit      string
	Author      string
	AuthorMail  string
	Time        time.Time
	Summary     string
	Line        int // 1-based
	Uncommitted bool
}

// Blame reads `git blame --porcelain -L line,line`.
func (r *Repo) Blame(ctx context.Context, path string, line int) (Blame, error) {
	if line < 1 {
		return Blame{}, fmt.Errorf("line must be positive")
	}
	out, err := r.output(ctx, "blame", "--porcelain", "-L", fmt.Sprintf("%d,%d", line, line), "--", path)
	if err != nil {
		return Blame{}, err
	}
	return ParseBlame(out, line)
}

// ParseBlame parses porcelain blame output for one line.
func ParseBlame(out []byte, line int) (Blame, error) {
	b := Blame{Line: line}
	lines := strings.Split(string(out), "\n")
	if len(lines) == 0 {
		return b, fmt.Errorf("empty blame output")
	}
	header := strings.Fields(lines[0])
	if len(header) < 4 {
		return b, fmt.Errorf("unexpected blame header %q", lines[0])
	}
	b.Commit = header[0]
	b.Uncommitted = strings.Trim(b.Commit, "0") == ""
	for _, text := range lines[1:] {
		key, value, ok := strings.Cut(text, " ")
		if !ok {
			continue
		}
		switch key {
		case "author":
			b.Author = value
		case "author-mail":
			b.AuthorMail = strings.Trim(value, "<>")
		case "author-time":
			if sec, err := strconv.ParseInt(value, 10, 64); err == nil {
				b.Time = time.Unix(sec, 0)
			}
		case "summary":
			b.Summary = value
		}
	}
	if b.Uncommitted {
		b.Author = "you"
		b.Summary = "uncommitted"
	}
	return b, nil
}
