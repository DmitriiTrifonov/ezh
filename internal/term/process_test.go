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
	select {
	case <-p.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("process did not exit")
	}
	if text := p.Snapshot().String(); !strings.Contains(text, "got:hello") {
		t.Fatalf("terminal screen:\n%s", text)
	}
}

func waitForText(t *testing.T, p *Process, output <-chan struct{}, want string) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		if strings.Contains(p.Snapshot().String(), want) {
			return
		}
		select {
		case <-output:
		case <-deadline:
			t.Fatalf("no %q on terminal screen:\n%s", want, p.Snapshot().String())
		}
	}
}

func TestKeyBytes(t *testing.T) {
	for key, want := range map[string]string{
		"x": "x", "<CR>": "\r", "<C-c>": "\x03", "<A-x>": "\x1bx",
		"<Left>": "\x1b[D", "<S-Tab>": "\x1b[Z",
	} {
		if got := string(KeyBytes(key)); got != want {
			t.Errorf("%s: %q, want %q", key, got, want)
		}
	}
}
