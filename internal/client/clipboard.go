package client

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
)

// copyToClipboard writes text via the terminal's OSC 52 sequence (tcell) and,
// on real interactive terminals, also sends it to the local OS clipboard tool
// so terminals that ignore OSC 52 (such as macOS Terminal.app) still receive it.
// SimulationScreen in tests receives only OSC 52 so tests never touch the
// developer's system clipboard.
func copyToClipboard(scr tcell.Screen, text string) {
	if scr != nil {
		scr.SetClipboard([]byte(text))
		if _, sim := scr.(tcell.SimulationScreen); sim {
			return
		}
	}
	go writeOSClipboard(text)
}

func writeOSClipboard(text string) {
	name, args := osClipboardCommand()
	if name == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(text)
	_ = cmd.Run()
}

func readClipboard(scr tcell.Screen) string {
	if sim, ok := scr.(tcell.SimulationScreen); ok {
		return string(sim.GetClipboardData())
	}
	name, args := osClipboardReadCommand()
	if name == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

func osClipboardReadCommand() (string, []string) {
	switch runtime.GOOS {
	case "darwin":
		if p, err := exec.LookPath("pbpaste"); err == nil {
			return p, nil
		}
	case "linux":
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			if p, err := exec.LookPath("wl-paste"); err == nil {
				return p, nil
			}
		}
		if p, err := exec.LookPath("xclip"); err == nil {
			return p, []string{"-selection", "clipboard", "-o"}
		}
		if p, err := exec.LookPath("xsel"); err == nil {
			return p, []string{"--clipboard", "--output"}
		}
	}
	return "", nil
}

func osClipboardCommand() (string, []string) {
	switch runtime.GOOS {
	case "darwin":
		if p, err := exec.LookPath("pbcopy"); err == nil {
			return p, nil
		}
	case "linux":
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			if p, err := exec.LookPath("wl-copy"); err == nil {
				return p, nil
			}
		}
		if p, err := exec.LookPath("xclip"); err == nil {
			return p, []string{"-selection", "clipboard"}
		}
		if p, err := exec.LookPath("xsel"); err == nil {
			return p, []string{"--clipboard", "--input"}
		}
	}
	return "", nil
}

// openURLHook is used only by tests to observe external URL launches without
// starting a real browser.
var openURLHook func(string)

func openExternalURL(scr tcell.Screen, rawURL string) {
	u := strings.TrimSpace(rawURL)
	lower := strings.ToLower(u)
	if !strings.HasPrefix(lower, "http://") &&
		!strings.HasPrefix(lower, "https://") &&
		!strings.HasPrefix(lower, "mailto:") {
		return
	}
	if openURLHook != nil {
		openURLHook(u)
		return
	}
	if scr != nil {
		if _, sim := scr.(tcell.SimulationScreen); sim {
			return
		}
	}
	go launchOSOpenURL(u)
}

func launchOSOpenURL(rawURL string) {
	name, args := osOpenURLCommand(rawURL)
	if name == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, name, args...).Run()
}

func osOpenURLCommand(rawURL string) (string, []string) {
	switch runtime.GOOS {
	case "darwin":
		if p, err := exec.LookPath("open"); err == nil {
			return p, []string{rawURL}
		}
	case "linux":
		if p, err := exec.LookPath("xdg-open"); err == nil {
			return p, []string{rawURL}
		}
	}
	return "", nil
}
