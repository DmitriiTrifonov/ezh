package buffer

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
)

// checkTree verifies AVL balance and cached aggregates.
func checkTree(t *testing.T, s *store, n *node) {
	t.Helper()
	var walk func(n *node) (h int8, sz, ln, cnt int)
	walk = func(n *node) (int8, int, int, int) {
		if n == nil {
			return 0, 0, 0, 0
		}
		lh, ls, ll, lc := walk(n.left)
		rh, rs, rl, rc := walk(n.right)
		if d := int(lh) - int(rh); d < -1 || d > 1 {
			t.Fatalf("unbalanced node: heights %d/%d", lh, rh)
		}
		if n.p.length <= 0 {
			t.Fatalf("empty piece in tree")
		}
		if got := countNL(s.bytes(n.p)); got != n.p.lines {
			t.Fatalf("piece lines = %d, actual %d", n.p.lines, got)
		}
		h := max(lh, rh) + 1
		sz, ln, cnt := ls+n.p.length+rs, ll+n.p.lines+rl, lc+1+rc
		if n.height != h || n.size != sz || n.lines != ln || n.count != cnt {
			t.Fatalf("stale aggregates: h %d/%d size %d/%d lines %d/%d count %d/%d",
				n.height, h, n.size, sz, n.lines, ln, n.count, cnt)
		}
		return h, sz, ln, cnt
	}
	walk(n)
}

// checkSnapshot compares every query against a plain []byte model.
func checkSnapshot(t *testing.T, s Snapshot, want []byte) {
	t.Helper()
	checkTree(t, &s.st, s.root)
	if got := s.Bytes(); !bytes.Equal(got, want) {
		t.Fatalf("content mismatch:\n got %q\nwant %q", trunc(got), trunc(want))
	}
	if s.Len() != len(want) {
		t.Fatalf("Len = %d, want %d", s.Len(), len(want))
	}
	wantLines := bytes.Split(want, nl)
	if s.LineCount() != len(wantLines) {
		t.Fatalf("LineCount = %d, want %d", s.LineCount(), len(wantLines))
	}
	off := 0
	for i, wl := range wantLines {
		start, err := s.LineStart(i)
		if err != nil || start != off {
			t.Fatalf("LineStart(%d) = %d, %v; want %d", i, start, err, off)
		}
		got, _ := s.Line(i)
		if !bytes.Equal(got, wl) {
			t.Fatalf("Line(%d) = %q, want %q", i, got, wl)
		}
		off += len(wl) + 1
	}
}

func trunc(b []byte) []byte {
	if len(b) > 200 {
		return append(append([]byte{}, b[:200]...), "..."...)
	}
	return b
}

func modelApply(m []byte, edits []Edit) []byte {
	for i := len(edits) - 1; i >= 0; i-- {
		e := edits[i]
		m = append(m[:e.Start:e.Start], append(append([]byte{}, e.Text...), m[e.End:]...)...)
	}
	return m
}

func randText(r *rand.Rand, max int) []byte {
	const alphabet = "abc xyz\n\nйё€" // multi-byte runes and lots of newlines
	runes := []rune(alphabet)
	n := r.IntN(max + 1)
	var sb strings.Builder
	for range n {
		sb.WriteRune(runes[r.IntN(len(runes))])
	}
	return []byte(sb.String())
}

// randEdits builds sorted, non-overlapping edits against a document of n bytes.
// Offsets may split multi-byte runes; the buffer works on bytes, so that is fine.
func randEdits(r *rand.Rand, n int) []Edit {
	k := 1 + r.IntN(4)
	cuts := make([]int, 2*k)
	for i := range cuts {
		cuts[i] = r.IntN(n + 1)
	}
	sortInts(cuts)
	edits := make([]Edit, k)
	for i := range k {
		e := Edit{Start: cuts[2*i], End: cuts[2*i+1]}
		switch r.IntN(3) {
		case 0: // insert
			e.End = e.Start
			e.Text = randText(r, 8)
		case 1: // delete
		case 2: // replace
			e.Text = randText(r, 8)
		}
		edits[i] = e
	}
	return edits
}

func sortInts(a []int) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

func TestRandomEditsMatchModel(t *testing.T) {
	for seed := range uint64(20) {
		r := rand.New(rand.NewPCG(seed, 42))
		initial := randText(r, 300)
		b := New(append([]byte{}, initial...))
		model := append([]byte{}, initial...)
		checkSnapshot(t, b.Snapshot(), model)

		type saved struct {
			snap Snapshot
			want []byte
		}
		var history []saved

		for step := range 300 {
			edits := randEdits(r, len(model))
			author := Author(r.IntN(3))
			if _, err := b.Apply(author, edits...); err != nil {
				t.Fatalf("seed %d step %d: %v", seed, step, err)
			}
			model = modelApply(model, edits)
			if step%10 == 0 {
				checkSnapshot(t, b.Snapshot(), model)
				history = append(history, saved{b.Snapshot(), append([]byte{}, model...)})
			}
		}
		checkSnapshot(t, b.Snapshot(), model)
		// Old snapshots must be unaffected by everything that came after.
		for _, h := range history {
			checkSnapshot(t, h.snap, h.want)
		}
	}
}

func TestLargeFileChunking(t *testing.T) {
	var sb strings.Builder
	for i := 0; sb.Len() < 5*chunkSize; i++ {
		sb.WriteString("line with some text and a number ")
		sb.WriteString(strings.Repeat("ж", i%7))
		sb.WriteByte('\n')
	}
	content := []byte(sb.String())
	b := New(append([]byte{}, content...))
	s := b.Snapshot()
	if s.Pieces() < 5 {
		t.Fatalf("expected the file to be chunked, got %d pieces", s.Pieces())
	}
	// Chunks must end on line boundaries when lines are short.
	s.Chunks(0, s.Len(), func(off int, d []byte) bool {
		if d[len(d)-1] != '\n' {
			t.Fatalf("chunk at %d does not end on a newline", off)
		}
		return true
	})
	checkSnapshot(t, s, content)

	mid := len(content) / 2
	if err := b.Insert(mid, []byte("X\nY"), 1); err != nil {
		t.Fatal(err)
	}
	want := append(append(append([]byte{}, content[:mid]...), "X\nY"...), content[mid:]...)
	checkSnapshot(t, b.Snapshot(), want)
}

func TestTypingCoalesces(t *testing.T) {
	b := New([]byte("hello\n"))
	for i, c := range []byte("abcdef") {
		if err := b.Insert(5+i, []byte{c}, 1); err != nil {
			t.Fatal(err)
		}
	}
	s := b.Snapshot()
	if got := s.String(); got != "helloabcdef\n" {
		t.Fatalf("got %q", got)
	}
	// original "hello", one typed piece, original "\n"
	if s.Pieces() != 3 {
		t.Fatalf("typing was not coalesced: %d pieces", s.Pieces())
	}
	// A different author must not extend the piece.
	if err := b.Insert(11, []byte("!"), 2); err != nil {
		t.Fatal(err)
	}
	if b.Snapshot().Pieces() != 4 {
		t.Fatalf("different author coalesced")
	}
}

func TestAuthors(t *testing.T) {
	b := New([]byte("aaaa"))
	const agent Author = 7
	if _, err := b.Apply(agent, Edit{Start: 2, End: 2, Text: []byte("BB")}); err != nil {
		t.Fatal(err)
	}
	type run struct {
		off, n int
		a      Author
	}
	var got []run
	b.Snapshot().Authors(0, 6, func(off, n int, a Author) bool {
		got = append(got, run{off, n, a})
		return true
	})
	want := []run{{0, 2, AuthorFile}, {2, 2, agent}, {4, 2, AuthorFile}}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestApplyAtStale(t *testing.T) {
	b := New([]byte("fn main() {}\n"))
	agentView := b.Snapshot() // the agent reads version 0

	// The human types first.
	if err := b.Insert(0, []byte("// hi\n"), 1); err != nil {
		t.Fatal(err)
	}
	_, err := b.ApplyAt(agentView.Version(), 9, Edit{Start: 3, End: 7, Text: []byte("run")})
	if !errors.Is(err, ErrStale) {
		t.Fatalf("want ErrStale, got %v", err)
	}
	if got := b.Snapshot().String(); got != "// hi\nfn main() {}\n" {
		t.Fatalf("stale edit changed the buffer: %q", got)
	}
	// Retrying against the current version succeeds.
	v, err := b.ApplyAt(b.Version(), 9, Edit{Start: 9, End: 13, Text: []byte("run")})
	if err != nil {
		t.Fatal(err)
	}
	if v != 2 || b.Snapshot().String() != "// hi\nfn run() {}\n" {
		t.Fatalf("v=%d content=%q", v, b.Snapshot().String())
	}
}

func TestApplyValidation(t *testing.T) {
	b := New([]byte("0123456789"))
	tests := []struct {
		name  string
		edits []Edit
		want  error
	}{
		{"negative", []Edit{{Start: -1, End: 0}}, ErrRange},
		{"past end", []Edit{{Start: 5, End: 11}}, ErrRange},
		{"inverted", []Edit{{Start: 5, End: 4}}, ErrRange},
		{"overlap", []Edit{{Start: 0, End: 5}, {Start: 4, End: 6}}, ErrOrder},
		{"unsorted", []Edit{{Start: 6, End: 7}, {Start: 1, End: 2}}, ErrOrder},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := b.Apply(1, tt.edits...); !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
			if b.Version() != 0 || b.Snapshot().String() != "0123456789" {
				t.Fatal("failed Apply changed the buffer")
			}
		})
	}
}

func TestMultiEditAtomicAndOrdered(t *testing.T) {
	b := New([]byte("a.b.c"))
	v, err := b.Apply(1,
		Edit{Start: 1, End: 2, Text: []byte("::")},
		Edit{Start: 3, End: 3, Text: []byte("[")}, // two inserts at one offset keep order
		Edit{Start: 3, End: 3, Text: []byte("]")},
		Edit{Start: 3, End: 4, Text: []byte("::")},
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Snapshot().String(); got != "a::b[]::c" || v != 1 {
		t.Fatalf("got %q v=%d", got, v)
	}
	// No-op edits do not bump the version.
	if v, _ := b.Apply(1, Edit{Start: 2, End: 2}); v != 1 {
		t.Fatalf("no-op bumped version to %d", v)
	}
}

func TestPositionOffset(t *testing.T) {
	s := New([]byte("ab\n\ncdé\n")).Snapshot()
	cases := []struct{ off, line, col int }{
		{0, 0, 0}, {2, 0, 2}, {3, 1, 0}, {4, 2, 0}, {8, 2, 4}, {9, 3, 0},
	}
	for _, c := range cases {
		line, col, err := s.Position(c.off)
		if err != nil || line != c.line || col != c.col {
			t.Errorf("Position(%d) = %d:%d %v, want %d:%d", c.off, line, col, err, c.line, c.col)
		}
		if off, err := s.Offset(c.line, c.col); err != nil || off != c.off {
			t.Errorf("Offset(%d,%d) = %d %v, want %d", c.line, c.col, off, err, c.off)
		}
	}
	if off, _ := s.Offset(0, 99); off != 2 {
		t.Errorf("column not clamped: %d", off)
	}
	if _, _, err := s.Position(10); !errors.Is(err, ErrRange) {
		t.Errorf("Position past end: %v", err)
	}
	if _, err := s.LineStart(4); !errors.Is(err, ErrRange) {
		t.Errorf("LineStart past end: %v", err)
	}
}

func TestEmptyBuffer(t *testing.T) {
	b := New(nil)
	checkSnapshot(t, b.Snapshot(), nil)
	if err := b.Insert(0, []byte("x"), 1); err != nil {
		t.Fatal(err)
	}
	if err := b.Delete(0, 1, 1); err != nil {
		t.Fatal(err)
	}
	checkSnapshot(t, b.Snapshot(), []byte{})
}

func TestWriteTo(t *testing.T) {
	b := New([]byte("one\ntwo\n"))
	_ = b.Insert(4, []byte("1.5\n"), 1)
	var out bytes.Buffer
	n, err := b.Snapshot().WriteTo(&out)
	if err != nil || n != 12 || out.String() != "one\n1.5\ntwo\n" {
		t.Fatalf("n=%d err=%v out=%q", n, err, out.String())
	}
}

// TestConcurrentSnapshotReads must be run with -race: readers walk snapshots
// while the owner keeps editing.
func TestConcurrentSnapshotReads(t *testing.T) {
	b := New(bytes.Repeat([]byte("line\n"), 2000))
	snaps := make(chan Snapshot, 16)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for s := range snaps {
				want := s.Len()
				if got := len(s.String()); got != want {
					t.Errorf("snapshot length %d, content %d", want, got)
				}
				_, _ = s.LineStart(s.LineCount() / 2)
			}
		}()
	}
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 2000 {
		off := r.IntN(b.Len() + 1)
		_ = b.Insert(off, []byte("x\n"), Author(i%2))
		if i%20 == 0 {
			snaps <- b.Snapshot()
		}
	}
	close(snaps)
	wg.Wait()
}
