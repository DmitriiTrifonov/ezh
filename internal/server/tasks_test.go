package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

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
