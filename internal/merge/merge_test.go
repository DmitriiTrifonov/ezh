package merge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sample = `start
<<<<<<< HEAD
one
two
=======
ONE
>>>>>>> feature
middle
<<<<<<< HEAD
three
=======
THREE
>>>>>>> foo
end
`

func TestParseAndViews(t *testing.T) {
	doc, err := Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Conflicts) != 2 {
		t.Fatalf("conflicts = %d, want 2", len(doc.Conflicts))
	}
	if doc.Conflicts[0].OursLabel != "HEAD" || doc.Conflicts[0].TheirsLabel != "feature" {
		t.Fatalf("labels = %+v", doc.Conflicts[0])
	}
	if doc.Conflicts[1].TheirsLabel != "foo" {
		t.Fatalf("second theirs label = %q", doc.Conflicts[1].TheirsLabel)
	}
	if !doc.TrailingNewline {
		t.Fatal("trailing newline was lost")
	}

	ours := doc.Ours()
	if got := strings.Join(ours.Lines, "|"); got != "start|one|two|middle|three|end" {
		t.Fatalf("ours = %q", got)
	}
	if ours.Ranges[0] != (Range{1, 3}) || ours.Ranges[1] != (Range{4, 5}) {
		t.Fatalf("ours ranges = %+v", ours.Ranges)
	}
	theirs := doc.Theirs()
	if got := strings.Join(theirs.Lines, "|"); got != "start|ONE|middle|THREE|end" {
		t.Fatalf("theirs = %q", got)
	}

	result := doc.Result([]Choice{Ours, Theirs})
	if got := strings.Join(result.Lines, "|"); got != "start|one|two|middle|THREE|end" {
		t.Fatalf("result = %q", got)
	}
	if result.Ranges[1] != (Range{4, 5}) {
		t.Fatalf("result range = %+v", result.Ranges[1])
	}
	if got := doc.Text(result); got != "start\none\ntwo\nmiddle\nTHREE\nend\n" {
		t.Fatalf("text = %q", got)
	}
}

func TestUnresolvedResultAndBoth(t *testing.T) {
	text := "<<<<<<< ours\nleft\n=======\nright\n>>>>>>> theirs"
	doc, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	if doc.TrailingNewline {
		t.Fatal("trailing newline on a file without one")
	}
	result := doc.Result(nil)
	if len(result.Lines) != 5 {
		t.Fatalf("unresolved result = %q", result.Lines)
	}
	if result.Lines[0] != "<<<<<<< ours" || result.Lines[2] != "=======" || result.Lines[4] != ">>>>>>> theirs" {
		t.Fatalf("markers = %q", result.Lines)
	}
	if got := doc.Text(result); got != text {
		t.Fatalf("unresolved text = %q", got)
	}
	result = doc.Result([]Choice{Both})
	if got := strings.Join(result.Lines, "|"); got != "left|right" {
		t.Fatalf("both = %q", got)
	}
	result = doc.Result([]Choice{Theirs})
	if got := strings.Join(result.Lines, "|"); got != "right" {
		t.Fatalf("theirs = %q", got)
	}
}

func TestDiff3Base(t *testing.T) {
	text := "a\n<<<<<<< HEAD\nours\n||||||| base\nold\n=======\ntheirs\n>>>>>>> topic\nb\n"
	doc, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Conflicts) != 1 || !doc.Conflicts[0].HasBase {
		t.Fatalf("conflicts = %+v", doc.Conflicts)
	}
	if got := strings.Join(doc.Conflicts[0].Base, "|"); got != "old" {
		t.Fatalf("base = %q", got)
	}
	result := doc.Result([]Choice{Unresolved})
	want := []string{"a", "<<<<<<< HEAD", "ours", "|||||||", "old", "=======", "theirs", ">>>>>>> topic", "b"}
	if len(result.Lines) != len(want) {
		t.Fatalf("result = %q", result.Lines)
	}
	for i := range want {
		if result.Lines[i] != want[i] {
			t.Fatalf("result line %d = %q, want %q", i, result.Lines[i], want[i])
		}
	}
}

func TestNoConflictsAndEmptySides(t *testing.T) {
	doc, err := Parse("one\ntwo\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Conflicts) != 0 || doc.Text(doc.Result(nil)) != "one\ntwo\n" {
		t.Fatalf("plain document = %+v", doc)
	}
	doc, err = Parse("a\n<<<<<<< HEAD\n=======\ntheirs\n>>>>>>> topic\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Conflicts[0].Ours) != 0 {
		t.Fatalf("ours = %q", doc.Conflicts[0].Ours)
	}
	if got := strings.Join(doc.Result([]Choice{Both}).Lines, "|"); got != "a|theirs" {
		t.Fatalf("both with an empty side = %q", got)
	}
	if got := doc.Text(doc.Result([]Choice{Ours})); got != "a\n" {
		t.Fatalf("ours text = %q", got)
	}
}

func TestParseErrors(t *testing.T) {
	cases := []string{
		"<<<<<<< HEAD\na\n",
		"<<<<<<< HEAD\na\n=======\nb\n",
		"<<<<<<< HEAD\na\n>>>>>>> x\n",
	}
	for _, text := range cases {
		if _, err := Parse(text); err == nil {
			t.Fatalf("Parse(%q) succeeded, want an error", text)
		}
	}
}

func TestResolved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "merged.txt")
	cases := []struct {
		text string
		want bool
	}{
		{"one\ntwo\n", true},
		{"", true},
		{sample, false},
		{"<<<<<<< HEAD\nunterminated\n", false}, // malformed markers need a human
	}
	for _, tc := range cases {
		if err := os.WriteFile(path, []byte(tc.text), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := Resolved(path)
		if err != nil {
			t.Fatalf("Resolved(%q): %v", tc.text, err)
		}
		if got != tc.want {
			t.Errorf("Resolved(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
	if _, err := Resolved(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("Resolved on a missing file succeeded")
	}
}

func TestCRLFPreserved(t *testing.T) {
	text := "a\r\n<<<<<<< HEAD\r\nours\r\n=======\r\ntheirs\r\n>>>>>>> topic\r\n"
	doc, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Conflicts) != 1 {
		t.Fatalf("conflicts = %+v", doc.Conflicts)
	}
	if got := doc.Text(doc.Result([]Choice{Theirs})); got != "a\r\ntheirs\r\n" {
		t.Fatalf("crlf text = %q", got)
	}
}
