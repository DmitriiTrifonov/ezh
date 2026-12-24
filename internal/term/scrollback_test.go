package term

import (
	"strings"
	"testing"
	"time"
)

func TestProcessScrollback(t *testing.T) {
	output := make(chan struct{}, 128)
	p, err := Start(Options{
		Command: []string{"/bin/sh", "-c", `printf 'line-00\nline-01\nline-02\nline-03\nline-04\nline-05\nline-06\nline-07\nline-08\nline-09\nline-10\nline-11\n'; sleep 30`},
		Width:   20,
		Height:  4,
		OnOutput: func() {
			select {
			case output <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	waitForText(t, p, output, "line-11")

	deadline := time.Now().Add(3 * time.Second)
	for p.Snapshot().HistoryRows != 9 {
		if time.Now().After(deadline) {
			t.Fatalf("history rows = %d, want 9; screen:\n%s", p.Snapshot().HistoryRows, p.Snapshot().String())
		}
		time.Sleep(time.Millisecond)
	}
	live := p.Snapshot()
	if live.Scrolled || !strings.Contains(live.String(), "line-11") {
		t.Fatalf("live frame: scrolled=%v\n%s", live.Scrolled, live.String())
	}
	first := p.SnapshotAt(0)
	if !first.Scrolled || first.ScrollTop != 0 || !strings.Contains(first.String(), "line-00") || !strings.Contains(first.String(), "line-03") {
		t.Fatalf("first history page:\n%s", first.String())
	}
	second := p.SnapshotAt(1)
	if !strings.Contains(second.String(), "line-01") || !strings.Contains(second.String(), "line-04") {
		t.Fatalf("second history page:\n%s", second.String())
	}
	if bottom := p.SnapshotAt(1000); bottom.Scrolled || !strings.Contains(bottom.String(), "line-11") {
		t.Fatalf("clamped bottom frame:\n%s", bottom.String())
	}
}

func TestProcessResizeShrinkMovesDroppedRowsToScrollback(t *testing.T) {
	output := make(chan struct{}, 128)
	p, err := Start(Options{
		Command: []string{"/bin/sh", "-c", `printf 'line-00\nline-01\nline-02\nline-03\nline-04\nline-05\nline-06\nline-07\nline-08\nline-09\nline-10\nline-11\nline-12\nline-13\nline-14\nline-15\nline-16\nline-17\nline-18\nline-19\n'; sleep 30`},
		Width:   80,
		Height:  24,
		OnOutput: func() {
			select {
			case output <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	// Wait until all 20 lines and their trailing newlines are parsed: the
	// cursor then rests on row 20, one past the last line. This removes the
	// race between the output and the resize.
	deadline := time.After(3 * time.Second)
	for {
		if f := p.Snapshot(); f.CursorY == 20 && strings.Contains(f.String(), "line-19") {
			break
		}
		select {
		case <-output:
		case <-deadline:
			t.Fatalf("terminal did not settle after 20 lines:\n%s", p.Snapshot().String())
		}
	}

	// 20 lines fit in the 24-row screen, so nothing has scrolled yet.
	if got := p.Snapshot().HistoryRows; got != 0 {
		t.Fatalf("history rows before resize = %d, want 0", got)
	}

	// Shrinking to 11 rows must move the rows that no longer fit into the
	// scrollback instead of losing them. Cursor at row 20, new height 11:
	// slide = 20 - 11 + 1 = 10 rows are dropped.
	if err := p.Resize(32, 11); err != nil {
		t.Fatal(err)
	}
	if got := p.Snapshot().HistoryRows; got != 10 {
		t.Fatalf("history rows after resize = %d, want 10; screen:\n%s", got, p.Snapshot().String())
	}
	if first := p.SnapshotAt(0); !strings.Contains(first.String(), "line-00") {
		t.Fatalf("shrink lost the first line:\n%s", first.String())
	}
	if live := p.Snapshot(); !strings.Contains(live.String(), "line-19") {
		t.Fatalf("shrink lost the last visible line:\n%s", live.String())
	}
}

func TestProcessReportsMouseMode(t *testing.T) {
	output := make(chan struct{}, 16)
	p, err := Start(Options{
		Command: []string{"/bin/sh", "-c", `printf '\033[?1000h\033[?1006hready'; sleep 30`},
		Width:   20,
		Height:  4,
		OnOutput: func() {
			select {
			case output <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	waitForText(t, p, output, "ready")

	frame := p.Snapshot()
	if !frame.Mouse || !frame.MouseSGR {
		t.Fatalf("mouse mode = %v, SGR = %v; want both enabled", frame.Mouse, frame.MouseSGR)
	}
}

func TestMouseBytes(t *testing.T) {
	if got := string(MouseBytes(MouseReport{X: 4, Y: 2, Wheel: true, Button: 64, SGR: true})); got != "\x1b[<64;5;3M" {
		t.Fatalf("SGR wheel up = %q", got)
	}
	if got := string(MouseBytes(MouseReport{X: 4, Y: 2, Wheel: true, Button: 65, SGR: true})); got != "\x1b[<65;5;3M" {
		t.Fatalf("SGR wheel down = %q", got)
	}
	if got := string(MouseBytes(MouseReport{X: 4, Y: 2, Button: 0, SGR: true})); got != "\x1b[<0;5;3M" {
		t.Fatalf("SGR left press = %q", got)
	}
	if got := string(MouseBytes(MouseReport{X: 4, Y: 2, Button: 0, Release: true, SGR: true})); got != "\x1b[<3;5;3m" {
		t.Fatalf("SGR left release = %q", got)
	}
	if got := string(MouseBytes(MouseReport{X: 4, Y: 2, Button: 0, Motion: true, SGR: true})); got != "\x1b[<32;5;3M" {
		t.Fatalf("SGR motion = %q", got)
	}
	want := []byte{0x1b, '[', 'M', 32 + 65, 33 + 4, 33 + 2}
	if got := MouseBytes(MouseReport{X: 4, Y: 2, Wheel: true, Button: 65}); string(got) != string(want) {
		t.Fatalf("legacy wheel down = %q, want %q", got, want)
	}
	if got := MouseBytes(MouseReport{X: 4, Y: 2, Button: 0, Release: true}); string(got) != string([]byte{0x1b, '[', 'M', 35, 33 + 4, 33 + 2}) {
		t.Fatalf("legacy release = %q", got)
	}
}

func TestScrollbackViewportStaysPutOnOutput(t *testing.T) {
	output := make(chan struct{}, 128)
	p, err := Start(Options{
		Command: []string{"/bin/sh", "-c", `printf 'old-00\nold-01\nold-02\nold-03\nold-04\nold-05\n'; IFS= read -r line; printf 'new-00\nnew-01\nnew-02\n'; sleep 30`},
		Width:   20,
		Height:  4,
		OnOutput: func() {
			select {
			case output <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	waitForText(t, p, output, "old-05")
	first := p.SnapshotAt(0)
	if !strings.Contains(first.String(), "old-00") {
		t.Fatalf("initial history page:\n%s", first.String())
	}
	if err := p.Write([]byte("continue\r")); err != nil {
		t.Fatal(err)
	}
	waitForText(t, p, output, "new-02")
	if got := p.SnapshotAt(0).String(); !strings.Contains(got, "old-00") || strings.Contains(got, "new-02") {
		t.Fatalf("history viewport moved after output:\n%s", got)
	}
}
