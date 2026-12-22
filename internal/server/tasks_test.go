package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

func fakeUpdateCommands(t *testing.T, curl string) {
	t.Helper()
	bin := t.TempDir()
	scripts := map[string]string{
		"curl": "#!/bin/sh\n" + curl,
		"go":   "#!/bin/sh\nprintf 'fake-go:%s\\n' \"$*\"\n",
	}
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}

func TestUpdateCommandsFromEditor(t *testing.T) {
	fakeUpdateCommands(t, "printf 'echo fake-release-update\\n'\n")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 120, 25, "")

	typeCommand(t, cli, ":update")
	waitForFrame(t, frames, "fake-release-update")
	waitForFrame(t, frames, "Update installed successfully.")
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "2"})
	waitForQuestions(t, s, 0)

	typeCommand(t, cli, ":update go")
	waitForFrame(t, frames, "fake-go:install github.com/DmitriiTrifonov/ezh/cmd/ezh@latest")
	waitForFrame(t, frames, "Update installed successfully.")
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<Esc>"})
	waitForQuestions(t, s, 0)

	typeCommand(t, cli, ":update go v0.2.1")
	waitForFrame(t, frames, "fake-go:install github.com/DmitriiTrifonov/ezh/cmd/ezh@v0.2.1")
	waitForFrame(t, frames, "Update installed successfully.")
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<Esc>"})
	waitForQuestions(t, s, 0)
	if s.Restarting() {
		t.Fatal("declining the update prompt restarted the session")
	}
}

func TestUpdateRestartConfirmation(t *testing.T) {
	fakeUpdateCommands(t, "printf 'echo fake-release-update\\n'\n")
	opt, s, done, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 120, 25, "")
	quit := make(chan proto.SessionQuit, 1)
	cli.Handle(proto.MethodSessionQuit, func(p json.RawMessage) {
		var q proto.SessionQuit
		if json.Unmarshal(p, &q) == nil {
			quit <- q
		}
	})

	typeCommand(t, cli, ":update")
	waitForFrame(t, frames, "Update installed successfully.")
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("session did not stop for restart")
	}
	if !s.Restarting() {
		t.Fatal("session stopped without the restart flag")
	}
	select {
	case q := <-quit:
		if !q.Restart {
			t.Fatal("client was not told to reconnect")
		}
	case <-time.After(time.Second):
		t.Fatal("client did not receive session.quit")
	}
}

func TestUpdateRestartRefusesUnsavedChanges(t *testing.T) {
	fakeUpdateCommands(t, "printf 'echo fake-release-update\\n'\n")
	opt, s, done, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 120, 25, "")
	for _, key := range []string{"A", "x", "<Esc>"} {
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: key})
	}

	typeCommand(t, cli, ":update")
	waitForFrame(t, frames, "Update installed successfully.")
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
	waitForFrame(t, frames, "unsaved changes: save all files before restarting")
	if s.Restarting() {
		t.Fatal("dirty buffer did not block restart")
	}
	select {
	case <-done:
		t.Fatal("session stopped with unsaved changes")
	default:
	}
}

func TestFailedUpdateAndShellDoNotOfferRestart(t *testing.T) {
	fakeUpdateCommands(t, "printf 'exit 7\\n'\n")
	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 120, 25, "")

	typeCommand(t, cli, ":update")
	waitForFrame(t, frames, "RUN · FAIL update (exit 7")
	if got := len(s.pendingQuestions()); got != 0 {
		t.Fatalf("failed update queued %d questions", got)
	}
	typeCommand(t, cli, ":shell printf shell-ok")
	waitForFrame(t, frames, "shell-ok")
	waitForFrame(t, frames, "OK printf shell-ok")
	if got := len(s.pendingQuestions()); got != 0 {
		t.Fatalf(":shell queued %d questions", got)
	}
	if s.Restarting() {
		t.Fatal("failed update or :shell set the restart flag")
	}
}

func TestTaskRunnerInSession(t *testing.T) {
	project := t.TempDir()
	configBody := `[tasks.hello]
command = ["/bin/sh", "-c", "printf 'task says hi\n'"]
`
	if err := os.WriteFile(filepath.Join(project, ".ezh.toml"), []byte(configBody), 0o644); err != nil {
		t.Fatal(err)
	}
	opt, _, _, cleanup := newTestSessionWith(t, "package main\n", func(o *Options) {
		o.Dir = project
	})
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)

	list := callT[proto.TaskListResult](t, cli, proto.MethodTaskList, struct{}{})
	if len(list.Tasks) != 1 || list.Tasks[0] != "hello" {
		t.Fatalf("tasks = %v", list.Tasks)
	}
	run := callT[proto.TaskInfo](t, cli, proto.MethodTaskRun, proto.TaskRunParams{Name: "hello"})
	if !run.Running || run.Name != "hello" {
		t.Fatalf("run = %+v", run)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		out := callT[proto.TaskOutputResult](t, cli, proto.MethodTaskOutput, proto.TaskOutputParams{ID: run.ID})
		if !out.Task.Running {
			if out.Task.ExitCode != 0 || !strings.Contains(out.Output, "task says hi") {
				t.Fatalf("finished = %+v output %q", out.Task, out.Output)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("task did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
