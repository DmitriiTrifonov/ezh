package buffer

import "bytes"

// source says which backing slice a piece points into.
type source uint8

const (
	srcOrig source = iota
	srcAdd
)

// Author identifies who produced a piece of text. The mapping from Author to
// a human, an agent or a plugin lives outside this package.
type Author uint16

// AuthorFile marks text that came from the file on disk.
const AuthorFile Author = 0

type piece struct {
	src    source
	author Author
	start  int // offset in the backing slice
	length int // bytes, always > 0 inside the tree
	lines  int // number of '\n' in the piece
}

// node is immutable once built.
type node struct {
	left, right *node
	p           piece
	height      int8
	size        int // bytes in subtree
	lines       int // '\n' in subtree
	count       int // pieces in subtree
}

func height(n *node) int8 {
	if n == nil {
		return 0
	}
	return n.height
}

func size(n *node) int {
	if n == nil {
		return 0
	}
	return n.size
}

func lines(n *node) int {
	if n == nil {
		return 0
	}
	return n.lines
}

func count(n *node) int {
	if n == nil {
		return 0
	}
	return n.count
}

func mk(l *node, p piece, r *node) *node {
	return &node{
		left:   l,
		right:  r,
		p:      p,
		height: max(height(l), height(r)) + 1,
		size:   size(l) + p.length + size(r),
		lines:  lines(l) + p.lines + lines(r),
		count:  count(l) + 1 + count(r),
	}
}

func rotL(n *node) *node {
	r := n.right
	return mk(mk(n.left, n.p, r.left), r.p, r.right)
}

func rotR(n *node) *node {
	l := n.left
	return mk(l.left, l.p, mk(l.right, n.p, n.right))
}

// join returns the in-order concatenation l, p, r as a balanced tree, for any
// heights of l and r ("Just Join for Parallel Ordered Sets", Blelloch et al.).
func join(l *node, p piece, r *node) *node {
	switch {
	case height(l) > height(r)+1:
		return joinRight(l, p, r)
	case height(r) > height(l)+1:
		return joinLeft(l, p, r)
	default:
		return mk(l, p, r)
	}
}

func joinRight(l *node, p piece, r *node) *node {
	if height(l.right) <= height(r)+1 {
		t := mk(l.right, p, r)
		if height(t) <= height(l.left)+1 {
			return mk(l.left, l.p, t)
		}
		return rotL(mk(l.left, l.p, rotR(t)))
	}
	t := joinRight(l.right, p, r)
	t2 := mk(l.left, l.p, t)
	if height(t) <= height(l.left)+1 {
		return t2
	}
	return rotL(t2)
}

func joinLeft(l *node, p piece, r *node) *node {
	if height(r.left) <= height(l)+1 {
		t := mk(l, p, r.left)
		if height(t) <= height(r.right)+1 {
			return mk(t, r.p, r.right)
		}
		return rotR(mk(rotL(t), r.p, r.right))
	}
	t := joinLeft(l, p, r.left)
	t2 := mk(t, r.p, r.right)
	if height(t) <= height(r.right)+1 {
		return t2
	}
	return rotR(t2)
}

// splitLast removes the last piece. n must not be nil.
func splitLast(n *node) (*node, piece) {
	if n.right == nil {
		return n.left, n.p
	}
	r, p := splitLast(n.right)
	return join(n.left, n.p, r), p
}

// join2 concatenates two trees.
func join2(l, r *node) *node {
	if l == nil {
		return r
	}
	if r == nil {
		return l
	}
	l2, p := splitLast(l)
	return join(l2, p, r)
}

// build makes a perfectly balanced tree from pieces in order.
func build(ps []piece) *node {
	if len(ps) == 0 {
		return nil
	}
	m := len(ps) / 2
	return mk(build(ps[:m]), ps[m], build(ps[m+1:]))
}

// store holds the backing slices. It is copied by value into snapshots; the
// add slice header captured there never sees bytes appended later.
type store struct {
	orig []byte
	add  []byte
}

func (s *store) bytes(p piece) []byte {
	if p.src == srcOrig {
		return s.orig[p.start : p.start+p.length]
	}
	return s.add[p.start : p.start+p.length]
}

// splitPiece cuts p after k bytes, 0 < k < p.length. Newlines are counted on
// the shorter side only.
func (s *store) splitPiece(p piece, k int) (piece, piece) {
	a, b := p, p
	a.length = k
	b.start = p.start + k
	b.length = p.length - k
	data := s.bytes(p)
	if k <= p.length-k {
		a.lines = bytes.Count(data[:k], nl)
		b.lines = p.lines - a.lines
	} else {
		b.lines = bytes.Count(data[k:], nl)
		a.lines = p.lines - b.lines
	}
	return a, b
}

var nl = []byte{'\n'}

// split returns trees holding bytes [0, off) and [off, size(n)).
func (s *store) split(n *node, off int) (*node, *node) {
	switch {
	case n == nil:
		return nil, nil
	case off <= 0:
		return nil, n
	case off >= n.size:
		return n, nil
	}
	ls := size(n.left)
	switch {
	case off <= ls:
		l, r := s.split(n.left, off)
		return l, join(r, n.p, n.right)
	case off >= ls+n.p.length:
		l, r := s.split(n.right, off-ls-n.p.length)
		return join(n.left, n.p, l), r
	default:
		a, b := s.splitPiece(n.p, off-ls)
		return join(n.left, a, nil), join(nil, b, n.right)
	}
}

// lineStart returns the byte offset where line starts; 0 <= line <= lines(n).
func (s *store) lineStart(n *node, line int) int {
	if line == 0 {
		return 0
	}
	// Find the line-th newline (1-based) and return the offset after it.
	off := 0
	for n != nil {
		if ll := lines(n.left); line <= ll {
			n = n.left
			continue
		} else {
			line -= ll
		}
		off += size(n.left)
		if line <= n.p.lines {
			return off + indexNth(s.bytes(n.p), line) + 1
		}
		line -= n.p.lines
		off += n.p.length
		n = n.right
	}
	panic("buffer: lineStart out of range")
}

// newlinesBefore counts '\n' in bytes [0, off).
func (s *store) newlinesBefore(n *node, off int) int {
	cnt := 0
	for n != nil {
		ls := size(n.left)
		if off <= ls {
			n = n.left
			continue
		}
		cnt += lines(n.left)
		off -= ls
		if off <= n.p.length {
			return cnt + bytes.Count(s.bytes(n.p)[:off], nl)
		}
		cnt += n.p.lines
		off -= n.p.length
		n = n.right
	}
	return cnt
}

// indexNth returns the index of the k-th (1-based) '\n' in data.
func indexNth(data []byte, k int) int {
	idx := -1
	for ; k > 0; k-- {
		i := bytes.IndexByte(data[idx+1:], '\n')
		if i < 0 {
			panic("buffer: indexNth out of range")
		}
		idx += i + 1
	}
	return idx
}

// walkRange calls fn for every non-empty run of bytes in [start, end), in
// order. base is the offset of n's first byte. It stops when fn returns false.
func (s *store) walkRange(n *node, base, start, end int, fn func(off int, data []byte, a Author) bool) bool {
	if n == nil || start >= end {
		return true
	}
	ls := size(n.left)
	if start < base+ls && !s.walkRange(n.left, base, start, end, fn) {
		return false
	}
	ps := base + ls
	pe := ps + n.p.length
	if start < pe && end > ps {
		lo, hi := max(start, ps), min(end, pe)
		if !fn(lo, s.bytes(n.p)[lo-ps:hi-ps], n.p.author) {
			return false
		}
	}
	if end > pe {
		return s.walkRange(n.right, pe, start, end, fn)
	}
	return true
}
