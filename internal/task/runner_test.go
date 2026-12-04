package task

import (
	"strings"
	"testing"
	"time"
)

func TestRunnerRunsTask(t *testing.T) {
	done := make(chan Run, 1)
	r := NewRunner(Options{
		Root:   t.TempDir(),
		LogDir: t.TempDir(),
		OnExit: func(run Run) { done <- run },
	})
	defer r.Close()
	r.SetSpecs(map[string]Spec{
		"test": {Command: []string{"/bin/sh", "-c", `printf 'out\n'; printf 'err\n' >&2; exit 3`}},
	})
	if names := r.Specs(); len(names) != 1 || names[0] != "test" {
		t.Fatalf("specs = %v", names)
	}
	run, err := r.StartName("test")
	if err != nil {
		t.Fatal(err)
	}
	if !run.Running || run.ID != "test-1" {
		t.Fatalf("started %+v", run)
	}
	select {
	case finished := <-done:
		if finished.Running || finished.ExitCode != 3 {
			t.Fatalf("finished %+v", finished)
		}
		got, ok := r.Get(run.ID)
		if !ok || !strings.Contains(got.Output, "out") || !strings.Contains(got.Output, "err") {
			t.Fatalf("output %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("task did not finish")
	}
}

func TestRunnerStop(t *testing.T) {
	done := make(chan Run, 1)
	r := NewRunner(Options{
		Root:   t.TempDir(),
		LogDir: t.TempDir(),
		OnExit: func(run Run) { done <- run },
	})
	defer r.Close()
	r.SetSpecs(map[string]Spec{"serve": {Command: []string{"/bin/sh", "-c", "sleep 10"}}})
	run, err := r.StartName("serve")
	if err != nil {
		t.Fatal(err)
	}
	if !r.Stop(run.ID) {
		t.Fatal("Stop did not report a running task")
	}
	select {
	case finished := <-done:
		if finished.ExitCode != -1 {
			t.Fatalf("stopped task exit code %d", finished.ExitCode)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stopped task did not finish")
	}
	if r.Stop(run.ID) {
		t.Fatal("Stop reported an already finished task as running")
	}
}
