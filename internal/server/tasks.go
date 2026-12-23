package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
	"github.com/DmitriiTrifonov/ezh/internal/task"
)

func (s *Session) registerTasks(m *rpc.Mux) {
	m.Handle(proto.MethodTaskList, func(context.Context, json.RawMessage) (any, *rpc.Error) {
		return s.taskList(), nil
	})

	m.Handle(proto.MethodTaskRun, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.TaskRunParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		run, err := s.tasks.StartName(in.Name)
		if err != nil {
			return nil, rpc.InvalidParams(err)
		}
		s.run(func(c *core.Core) {
			c.Info(fmt.Sprintf("task %s started as %s", in.Name, run.ID))
		})
		return wireTask(run), nil
	})

	m.Handle(proto.MethodTaskOutput, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.TaskOutputParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		run, ok := s.taskOutput(in.ID)
		if !ok {
			return nil, rpc.InvalidParams(errors.New("no task runs"))
		}
		return proto.TaskOutputResult{Task: wireTask(run), Output: run.Output}, nil
	})

	m.Handle(proto.MethodTaskStop, func(_ context.Context, p json.RawMessage) (any, *rpc.Error) {
		var in proto.TaskOutputParams
		if err := json.Unmarshal(p, &in); err != nil {
			return nil, rpc.InvalidParams(err)
		}
		id := in.ID
		if id == "" {
			if run, ok := s.taskOutput(""); ok {
				id = run.ID
			}
		}
		if id == "" || !s.tasks.Stop(id) {
			return nil, rpc.InvalidParams(fmt.Errorf("task %q is not running", id))
		}
		return true, nil
	})
}

func (s *Session) taskList() proto.TaskListResult {
	runs := s.tasks.List()
	out := proto.TaskListResult{Tasks: s.tasks.Specs(), Runs: make([]proto.TaskInfo, len(runs))}
	for i, run := range runs {
		out.Runs[i] = wireTask(run)
	}
	return out
}

func (s *Session) taskOutput(id string) (task.Run, bool) {
	if id == "" {
		list := s.tasks.List()
		if len(list) == 0 {
			return task.Run{}, false
		}
		return s.tasks.Get(list[len(list)-1].ID)
	}
	return s.tasks.Get(id)
}

type testRunMeta struct {
	path    string
	name    string
	shell   string
	update  bool
	started chan struct{}
}

func (s *Session) taskOutputChunk(run task.Run) {
	s.testMu.Lock()
	active := s.activeTestID == run.ID
	s.testMu.Unlock()
	if !active {
		return
	}
	select {
	case s.testOutNotify <- struct{}{}:
	default:
	}
}

// taskExit runs after a task process finishes, on the runner's goroutine.
func (s *Session) taskExit(run task.Run) {
	info := wireTask(run)
	s.broadcast(proto.MethodTaskFinished, proto.TaskFinished{Task: info})

	s.testMu.Lock()
	meta, isTest := s.testRuns[run.ID]
	if isTest {
		delete(s.testRuns, run.ID)
		if s.activeTestID == run.ID {
			s.activeTestID = ""
		}
	}
	s.testMu.Unlock()

	if isTest {
		if meta.started != nil {
			select {
			case <-meta.started:
			case <-s.ctx.Done():
				return
			}
		}
		dur := run.Ended.Sub(run.Started)
		if full, ok := s.tasks.Get(run.ID); ok {
			run = full
		}
		s.run(func(c *core.Core) {
			c.TestFinished(run.ID, meta.path, meta.name, run.ExitCode, dur, run.Output, run.Error)
		})
		status := "PASS"
		if run.ExitCode != 0 || run.Error != "" {
			status = "FAIL"
		}
		s.notifyUser(fmt.Sprintf("ezh: %s %s", status, meta.name), meta.shell)
		s.invalidateClients()
		if meta.update && run.ExitCode == 0 && run.Error == "" {
			go s.offerUpdateRestart()
		}
		return
	}

	message := fmt.Sprintf("task %s finished (exit %d)", run.ID, run.ExitCode)
	if run.ExitCode != 0 {
		message = fmt.Sprintf("task %s failed (exit %d)", run.ID, run.ExitCode)
	}
	s.run(func(c *core.Core) { c.Info(message) })
	s.notifyUser("ezh: "+message, strings.Join(run.Command, " "))
	s.invalidateClients()
}

func (s *Session) offerUpdateRestart() {
	fields := []core.QuestionField{{
		Key:      "restart",
		Kind:     core.QuestionSingle,
		Required: true,
		Options: []core.QuestionOption{
			{Value: "Restart now", Label: "Restart now"},
			{Value: "Later", Label: "Later"},
		},
	}}
	res, err := s.askQuestionCore(s.ctx, "update", "session.restart", "Update installed successfully. Restart ezh now?", nil, fields)
	if err != nil || res.Cancelled || res.Index != 0 {
		return
	}
	dirty := false
	if !s.run(func(c *core.Core) {
		for _, b := range c.Buffers() {
			if b.Dirty {
				dirty = true
				break
			}
		}
	}) {
		return
	}
	if dirty {
		s.run(func(c *core.Core) { c.Warn("unsaved changes: save all files before restarting") })
		return
	}
	s.restart.Store(true)
	s.stop(nil)
}

// serveTaskRequests executes :task and :test commands away from the core goroutine.
func (s *Session) serveTaskRequests() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case req := <-s.taskReqs:
			s.handleTaskRequest(req)
		case req := <-s.testReqs:
			s.handleTestRequest(req)
		case <-s.testOutNotify:
			s.flushTestOutput()
		}
	}
}

func (s *Session) flushTestOutput() {
	s.testMu.Lock()
	id := s.activeTestID
	s.testMu.Unlock()
	if id == "" {
		return
	}
	run, ok := s.tasks.Get(id)
	if !ok || !run.Running {
		return
	}
	s.run(func(c *core.Core) { c.SetTestOutput(id, run.Output) })
}

func (s *Session) handleTestRequest(req core.TestRequest) {
	switch req.Action {
	case core.TestStop:
		s.testMu.Lock()
		id := s.activeTestID
		s.testMu.Unlock()
		if id == "" || !s.tasks.Stop(id) {
			s.run(func(c *core.Core) { c.Info("no running test") })
		}
	case core.TestRun:
		s.testMu.Lock()
		prev := s.activeTestID
		s.testMu.Unlock()
		if prev != "" {
			s.tasks.Stop(prev)
		}
		started := make(chan struct{})
		s.testMu.Lock()
		run, err := s.tasks.Start(task.Spec{
			Name:    "test-" + req.Case.Name,
			Command: req.Case.Command,
			Dir:     req.Case.Dir,
		})
		if err == nil {
			s.testRuns[run.ID] = testRunMeta{
				path:    req.Path,
				name:    req.Case.Name,
				shell:   req.Case.Shell,
				update:  req.Update,
				started: started,
			}
			s.activeTestID = run.ID
		}
		s.testMu.Unlock()
		if err != nil {
			close(started)
			s.run(func(c *core.Core) {
				c.TestFinished("", req.Path, req.Case.Name, -1, 0, "", err.Error())
			})
			return
		}
		s.run(func(c *core.Core) { c.TestStarted(run.ID, req.Path, req.Case) })
		close(started)
	}
}

func (s *Session) handleTaskRequest(req core.TaskRequest) {
	switch req.Action {
	case core.TaskList:
		list := s.taskList()
		s.run(func(c *core.Core) { c.Info(taskSummary(list)) })
	case core.TaskRun:
		run, err := s.tasks.StartName(req.Name)
		if err != nil {
			s.run(func(c *core.Core) { c.Warn("task: " + err.Error()) })
			return
		}
		s.run(func(c *core.Core) { c.Info("task " + run.ID + " started") })
	case core.TaskOutput:
		run, ok := s.taskOutput(req.ID)
		if !ok {
			s.run(func(c *core.Core) { c.Warn("no task runs") })
			return
		}
		name := "[task " + run.ID + "]"
		s.run(func(c *core.Core) { c.ShowScratch(name, taskText(run)) })
	case core.TaskStop:
		run, ok := s.taskOutput(req.ID)
		if !ok {
			s.run(func(c *core.Core) { c.Warn("no task runs") })
			return
		}
		if !s.tasks.Stop(run.ID) {
			s.run(func(c *core.Core) { c.Warn("task " + run.ID + " is not running") })
			return
		}
		s.run(func(c *core.Core) { c.Info("stopped task " + run.ID) })
	}
}

func taskText(run task.Run) string {
	head := "$ " + strings.Join(run.Command, " ")
	if run.Running {
		head += "  [running]"
	} else {
		head += fmt.Sprintf("  [exit %d]", run.ExitCode)
	}
	if run.Dir != "" {
		head += "\n# " + run.Dir
	}
	if run.Error != "" {
		head += "\n# " + run.Error
	}
	if run.Log != "" {
		head += "\n# log: " + run.Log
	}
	text := head + "\n\n" + run.Output
	if strings.TrimSpace(run.Output) == "" {
		text += "(no output yet)"
	}
	return text
}

func taskSummary(list proto.TaskListResult) string {
	if len(list.Tasks) == 0 {
		return "no tasks configured; add [tasks.<name>] to .ezh.toml"
	}
	var b strings.Builder
	b.WriteString("tasks: ")
	b.WriteString(strings.Join(list.Tasks, " · "))
	running := 0
	for _, run := range list.Runs {
		if run.Running {
			running++
		}
	}
	if len(list.Runs) > 0 {
		fmt.Fprintf(&b, " · %d run(s), %d running", len(list.Runs), running)
	}
	return b.String()
}

func wireTask(run task.Run) proto.TaskInfo {
	return proto.TaskInfo{
		ID: run.ID, Name: run.Name, Command: run.Command, Running: run.Running,
		ExitCode: run.ExitCode, Error: run.Error, Log: run.Log, Dir: run.Dir,
	}
}
