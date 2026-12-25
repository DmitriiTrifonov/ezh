package term

import (
	"strings"
	"testing"
	"time"
)

func TestProcessInputAndSnapshot(t *testing.T) {
	output := make(chan struct{}, 16)
	p, err := Start(Options{
		Command: []string{"/bin/sh", "-c", `printf 'ready\n'; IFS= read -r line; printf 'got:%s\n' "$line"`},
		Width:   40,
		Height:  8,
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
	if err := p.Write([]byte("hello\r")); err != nil {
		t.Fatal(err)
	}
	waitForText(t, p, output, "got:hello")
	select {
	case <-p.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("process did not exit")
	}
}

func TestProcessResizeKeepsPositiveSize(t *testing.T) {
	p, err := Start(Options{Command: []string{"/bin/cat"}, Width: 0, Height: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if w, h := p.Size(); w != 80 || h != 24 {
		t.Fatalf("default size = %dx%d, want 80x24", w, h)
	}
	for _, size := range []struct {
		name string
		w, h int
	}{
		{"zero width", 0, 24},
		{"zero height", 80, 0},
		{"negative", -1, 24},
		{"wrapped width", 1 << 16, 24},
		{"wrapped height", 80, 1 << 16},
	} {
		if err := p.Resize(size.w, size.h); err == nil {
			t.Fatalf("%s: Resize(%d, %d) succeeded", size.name, size.w, size.h)
		}
		if w, h := p.Size(); w != 80 || h != 24 {
			t.Fatalf("%s: size changed to %dx%d", size.name, w, h)
		}
	}
	if err := p.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	if w, h := p.Size(); w != 100 || h != 30 {
		t.Fatalf("valid resize left %dx%d", w, h)
	}
}

func waitForText(t *testing.T, p *Process, output <-chan struct{}, want string) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	// Poll on a timer as well: output is a best-effort hint (the
	// buffered channel drops signals), so waiting only on it can
	// sleep until the deadline even after the text is on screen.
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		if strings.Contains(p.Snapshot().String(), want) {
			return
		}
		select {
		case <-output:
		case <-tick.C:
		case <-deadline:
			t.Fatalf("no %q on terminal screen:\n%s", want, p.Snapshot().String())
		}
	}
}

func TestKeyBytes(t *testing.T) {
	for key, want := range map[string]string{
		"x": "x", "<": "<", "<lt>": "<", "<CR>": "\r", "<C-c>": "\x03", "<A-x>": "\x1bx",
		"<Left>": "\x1b[D", "<S-Tab>": "\x1b[Z",
	} {
		if got := string(KeyBytes(key)); got != want {
			t.Errorf("%s: %q, want %q", key, got, want)
		}
	}
}
