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
