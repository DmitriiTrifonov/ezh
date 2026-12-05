// Package merge parses conflict markers in a worktree file and builds the
// three views of a 3-way merge: ours, theirs and the result.
//
// Parsing never writes anything. A caller keeps the result as a preview until
// the user has resolved every conflict, so a half-finished merge cannot be
// saved over the conflict markers by accident.
package merge

import (
	"fmt"
	"os"
	"strings"
)

// Choice is how one conflict is resolved.
type Choice uint8

const (
	Unresolved Choice = iota
	Ours
	Theirs
	Both
)

// Range is a half-open line range [Start, End).
type Range struct {
	Start int
	End   int
}

// Conflict is one <<<<<<< block. Base is non-nil only in diff3 style files
// that also carry a ||||||| section.
type Conflict struct {
	OursLabel   string
	TheirsLabel string
	Ours        []string
	Base        []string
	Theirs      []string
	HasBase     bool
}

// Segment is a run of common lines or one conflict. Conflict is -1 for
// common lines and otherwise indexes Document.Conflicts.
type Segment struct {
	Conflict int
	Lines    []string
}

// Document is a parsed file with conflict markers.
type Document struct {
	Segments        []Segment
	Conflicts       []Conflict
	TrailingNewline bool
}

// View is one side of the merge: lines plus the range each conflict occupies
// in that view. Ranges is indexed like Document.Conflicts.
type View struct {
	Lines  []string
	Ranges []Range
}

// Parse splits text into common lines and conflicts. A file without markers
// parses into one common segment and no conflicts.
func Parse(text string) (*Document, error) {
	lines, trailing := splitLines(text)
	doc := &Document{TrailingNewline: trailing}
	var common []string
	flushCommon := func() {
		if len(common) == 0 {
			return
		}
		doc.Segments = append(doc.Segments, Segment{Conflict: -1, Lines: common})
		common = nil
	}
	for i := 0; i < len(lines); {
		label, opener := marker(lines[i], '<')
		if !opener {
			common = append(common, lines[i])
			i++
			continue
		}
		flushCommon()
		conflict := Conflict{OursLabel: label}
		i++
		collectingBase := false
		seenSeparator := false
		for i < len(lines) {
			if _, ok := marker(lines[i], '|'); ok && !collectingBase {
				conflict.HasBase = true
				collectingBase = true
				i++
				continue
			}
			if _, ok := marker(lines[i], '='); ok {
				seenSeparator = true
				i++
				break
			}
			if _, ok := marker(lines[i], '>'); ok {
				return nil, fmt.Errorf("conflict at line %d ends before the ======= separator", i+1)
			}
			if collectingBase {
				conflict.Base = append(conflict.Base, lines[i])
			} else {
				conflict.Ours = append(conflict.Ours, lines[i])
			}
			i++
		}
		if !seenSeparator {
			return nil, fmt.Errorf("conflict starting at line %d has no ======= separator", i+1)
		}
		closed := false
		for i < len(lines) {
			if label, ok := marker(lines[i], '>'); ok {
				conflict.TheirsLabel = label
				i++
				closed = true
				break
			}
			conflict.Theirs = append(conflict.Theirs, lines[i])
			i++
		}
		if !closed {
			return nil, fmt.Errorf("conflict is missing its >>>>>>> end marker")
		}
		doc.Conflicts = append(doc.Conflicts, conflict)
		doc.Segments = append(doc.Segments, Segment{Conflict: len(doc.Conflicts) - 1})
	}
	flushCommon()
	return doc, nil
}

// Ours is the file as it looked on the current branch, with every conflict
// replaced by its <<<<<<< side.
func (d *Document) Ours() View { return d.side(false) }

// Theirs is the file as it looked on the merged branch.
func (d *Document) Theirs() View { return d.side(true) }

func (d *Document) side(theirs bool) View {
	v := View{Ranges: make([]Range, len(d.Conflicts))}
	for _, seg := range d.Segments {
		if seg.Conflict < 0 {
			v.Lines = append(v.Lines, seg.Lines...)
			continue
		}
		start := len(v.Lines)
		if theirs {
			v.Lines = append(v.Lines, d.Conflicts[seg.Conflict].Theirs...)
		} else {
			v.Lines = append(v.Lines, d.Conflicts[seg.Conflict].Ours...)
		}
		v.Ranges[seg.Conflict] = Range{Start: start, End: len(v.Lines)}
	}
	return v
}

// Result builds the result view from the current choices. Missing choices
// count as Unresolved, whose range includes the marker lines so the UI can
// show that the block is still undecided.
func (d *Document) Result(choices []Choice) View {
	v := View{Ranges: make([]Range, len(d.Conflicts))}
	for _, seg := range d.Segments {
		if seg.Conflict < 0 {
			v.Lines = append(v.Lines, seg.Lines...)
			continue
		}
		conflict := &d.Conflicts[seg.Conflict]
		choice := Unresolved
		if seg.Conflict < len(choices) {
			choice = choices[seg.Conflict]
		}
		start := len(v.Lines)
		switch choice {
		case Ours:
			v.Lines = append(v.Lines, conflict.Ours...)
		case Theirs:
			v.Lines = append(v.Lines, conflict.Theirs...)
		case Both:
			v.Lines = append(v.Lines, conflict.Ours...)
			v.Lines = append(v.Lines, conflict.Theirs...)
		default:
			v.Lines = append(v.Lines, markerLine("<<<<<<<", conflict.OursLabel))
			v.Lines = append(v.Lines, conflict.Ours...)
			if conflict.HasBase {
				v.Lines = append(v.Lines, "|||||||")
				v.Lines = append(v.Lines, conflict.Base...)
			}
			v.Lines = append(v.Lines, "=======")
			v.Lines = append(v.Lines, conflict.Theirs...)
			v.Lines = append(v.Lines, markerLine(">>>>>>>", conflict.TheirsLabel))
		}
		v.Ranges[seg.Conflict] = Range{Start: start, End: len(v.Lines)}
	}
	return v
}

// Text joins a view back into file text, preserving the original final
// newline.
func (d *Document) Text(v View) string {
	if len(v.Lines) == 0 {
		return ""
	}
	var b strings.Builder
	size := 0
	for _, line := range v.Lines {
		size += len(line) + 1
	}
	b.Grow(size)
	for i, line := range v.Lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
	}
	if d.TrailingNewline {
		b.WriteByte('\n')
	}
	return b.String()
}

// Resolved reports whether path has no conflict markers left. A file with
// malformed markers counts as unresolved: it still needs a human.
func Resolved(path string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	doc, err := Parse(string(data))
	if err != nil {
		return false, nil
	}
	return len(doc.Conflicts) == 0, nil
}

func splitLines(text string) ([]string, bool) {
	if text == "" {
		return nil, false
	}
	trailing := strings.HasSuffix(text, "\n")
	lines := strings.Split(text, "\n")
	if trailing {
		lines = lines[:len(lines)-1]
	}
	return lines, trailing
}

func markerLine(prefix, label string) string {
	if label == "" {
		return prefix
	}
	return prefix + " " + label
}

// marker reports whether line is a conflict marker made of at least seven
// copies of ch, and returns the label that follows it.
func marker(line string, ch byte) (string, bool) {
	n := 0
	for n < len(line) && line[n] == ch {
		n++
	}
	if n < 7 {
		return "", false
	}
	return strings.TrimSpace(line[n:]), true
}
