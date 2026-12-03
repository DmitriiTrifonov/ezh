package buffer

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

func bigDoc() []byte {
	return bytes.Repeat([]byte("the quick brown fox jumps over the lazy dog 0123456789\n"), 200_000) // ~11 MB
}

// BenchmarkTyping types one byte at a time in the middle of an 11 MB file.
func BenchmarkTyping(b *testing.B) {
	buf := New(bigDoc())
	off := buf.Len() / 2
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		_ = buf.Insert(off+i, []byte{'x'}, 1)
	}
}

// BenchmarkRandomEdits replaces short ranges at random spots, like an agent
// applying scattered changes.
func BenchmarkRandomEdits(b *testing.B) {
	buf := New(bigDoc())
	r := rand.New(rand.NewPCG(1, 1))
	b.ReportAllocs()
	for b.Loop() {
		s := r.IntN(buf.Len() - 10)
		_, _ = buf.Apply(2, Edit{Start: s, End: s + r.IntN(10), Text: []byte("edit")})
	}
}

func BenchmarkLineStart(b *testing.B) {
	buf := New(bigDoc())
	r := rand.New(rand.NewPCG(1, 1))
	for range 10_000 {
		s := r.IntN(buf.Len())
		_ = buf.Insert(s, []byte("y\n"), 1)
	}
	s := buf.Snapshot()
	n := s.LineCount()
	b.ResetTimer()
	for b.Loop() {
		_, _ = s.LineStart(r.IntN(n))
	}
}

func BenchmarkLoad(b *testing.B) {
	doc := bigDoc()
	b.SetBytes(int64(len(doc)))
	for b.Loop() {
		New(doc)
	}
}
