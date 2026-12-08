package server

import (
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

func TestSendFrameMergesPendingDiffs(t *testing.T) {
	cc := &clientConn{wake: make(chan struct{}, 1)}
	cc.sendFrame(&proto.Frame{
		Seq: 1, Width: 10, Height: 3,
		Cursor: proto.Cursor{X: 1, Y: 1, Shape: proto.CursorBar},
		Title:  "one", Mouse: true,
		Cells: []proto.Cell{{X: 0, Y: 0, Ch: 'a'}},
	})
	cc.sendFrame(&proto.Frame{
		Seq: 2, Width: 10, Height: 3,
		Cursor: proto.Cursor{X: 2, Y: 2, Shape: proto.CursorBlock},
		Title:  "two", Mouse: false,
		Cells: []proto.Cell{{X: 1, Y: 0, Ch: 'b'}},
	})
	got := cc.pending
	if got == nil {
		t.Fatal("no pending frame")
	}
	if got.Full {
		t.Fatal("merged frame is full, so a busy agent would repaint the screen")
	}
	if got.Seq != 2 || got.Cursor.X != 2 || got.Cursor.Y != 2 || got.Title != "two" || got.Mouse {
		t.Fatalf("merged metadata = %+v", got)
	}
	if len(got.Cells) != 2 {
		t.Fatalf("merged cells = %+v", got.Cells)
	}
}

func TestSendFrameMergesWithFullPending(t *testing.T) {
	cc := &clientConn{wake: make(chan struct{}, 1)}
	cc.sendFrame(&proto.Frame{Seq: 1, Width: 4, Height: 2, Full: true})
	cc.sendFrame(&proto.Frame{Seq: 2, Width: 4, Height: 2, Cells: []proto.Cell{{X: 0, Y: 0, Ch: 'x'}}})
	if got := cc.pending; got == nil || !got.Full || len(got.Cells) != 1 {
		t.Fatalf("diff merged into a full pending frame = %+v", got)
	}
	cc.sendFrame(&proto.Frame{Seq: 3, Width: 5, Height: 2, Full: true})
	got := cc.pending
	if got == nil || !got.Full || got.Width != 5 || got.Height != 2 {
		t.Fatalf("resize frame = %+v", got)
	}
}
