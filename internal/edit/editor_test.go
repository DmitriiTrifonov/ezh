package edit

import (
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/buffer"
)

func TestApplyExternal(t *testing.T) {
	buf := buffer.New([]byte("one two three"))
	e := New(buf, 1)
	// Cursors before, inside and after the replaced "two".
	e.SetSels([]Range{Cursor(0), Cursor(5), Cursor(8)})
	if err := e.ApplyExternal(2, buffer.Edit{Start: 4, End: 7, Text: []byte("2")}); err != nil {
		t.Fatal(err)
	}
	if got := e.Text().String(); got != "one 2 three" {
		t.Fatalf("text %q", got)
	}
	want := []int{0, 4, 6}
	for i, r := range e.Sels() {
		if r.Head != want[i] || r.Anchor != want[i] {
			t.Errorf("sel %d = %+v, want %d", i, r, want[i])
		}
	}
	var authors []buffer.Author
	e.Text().Authors(4, 5, func(_, _ int, a buffer.Author) bool {
		authors = append(authors, a)
		return true
	})
	if len(authors) != 1 || authors[0] != 2 {
		t.Errorf("authors of the new text: %v", authors)
	}
	if !e.Undo() || e.Text().String() != "one two three" {
		t.Fatalf("undo: %q", e.Text().String())
	}

	if err := e.ApplyExternal(2, buffer.Edit{Start: 5, End: 99}); err == nil {
		t.Fatal("out-of-range edit accepted")
	}
	if e.Undo() {
		t.Fatal("failed edit left an undo step")
	}
}
