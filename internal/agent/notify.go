package agent

import (
	"os/exec"
	"runtime"
	"strings"
)

// NotifySystem shows a desktop notification on macOS or Linux. It is best
// effort: without osascript/notify-send nothing happens. The command runs in
// the background so a slow notification service never delays an agent.
func NotifySystem(title, body string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		script := "display notification " + appleScript(body) + " with title " + appleScript(title)
		cmd = exec.Command("osascript", "-e", script)
	case "linux":
		cmd = exec.Command("notify-send", title, body)
	default:
		return
	}
	if err := cmd.Start(); err != nil {
		return
	}
	go func() { _ = cmd.Wait() }()
}

// appleScript quotes a string for an AppleScript literal.
func appleScript(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}
