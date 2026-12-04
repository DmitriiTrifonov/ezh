package core

import (
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

// ShowScratch opens (or refreshes) a read-only-looking scratch tab with the
// given name and text. The buffer stays editable in memory but has no file.
func (c *Core) ShowScratch(name, text string) {
	c.syncTab()
	for i, t := range c.tabs {
		if t.scratch && t.doc.Name == name {
			c.switchTab(i)
			c.fillScratch(t, text)
			return
		}
	}
	d, _, err := openDoc("")
	if err != nil {
		c.fail(err.Error())
		return
	}
	d.Name = name
	km, err := vim.New(c.cfg.Keys, d.ed)
	if err != nil {
		c.fail(err.Error())
		return
	}
	c.syncTab()
	c.tabs = append(c.tabs, &tabState{doc: d, km: km, scratch: true})
	c.loadTab(len(c.tabs) - 1)
	c.fillScratch(c.tabs[c.activeTab], text)
}

func (c *Core) fillScratch(t *tabState, text string) {
	_ = t.doc.reload([]byte(text))
	t.doc.syncSyntax()
	t.top, t.left = 0, 0
	t.doc.ed.SetSels([]edit.Range{edit.Cursor(0)})
	c.follow()
}

// TaskAction is what :task asks the server's TaskRunner to do.
type TaskAction uint8

const (
	TaskRun TaskAction = iota + 1
	TaskList
	TaskOutput
	TaskStop
)

// TaskRequest is one parsed :task command.
type TaskRequest struct {
	Action TaskAction
	Name   string
	ID     string
}

// TakeTaskRequest returns the pending :task command, if any.
func (c *Core) TakeTaskRequest() (TaskRequest, bool) {
	if c.taskReq == nil {
		return TaskRequest{}, false
	}
	req := *c.taskReq
	c.taskReq = nil
	return req, true
}

const taskUsage = ":task [list] · task <name> · task run <name> · task output [id] · task stop [id]"

func (c *Core) taskCommand(arg string) {
	f := strings.Fields(arg)
	if len(f) == 0 {
		c.taskReq = &TaskRequest{Action: TaskList}
		return
	}
	switch f[0] {
	case "list", "ls":
		if len(f) != 1 {
			c.fail("usage: :task list")
			return
		}
		c.taskReq = &TaskRequest{Action: TaskList}
	case "run", "start":
		if len(f) != 2 {
			c.fail("usage: :task run <name>")
			return
		}
		c.taskReq = &TaskRequest{Action: TaskRun, Name: f[1]}
	case "output", "log":
		switch len(f) {
		case 1:
			c.taskReq = &TaskRequest{Action: TaskOutput}
		case 2:
			c.taskReq = &TaskRequest{Action: TaskOutput, ID: f[1]}
		default:
			c.fail("usage: :task output [id]")
		}
	case "stop", "kill":
		switch len(f) {
		case 1:
			c.taskReq = &TaskRequest{Action: TaskStop}
		case 2:
			c.taskReq = &TaskRequest{Action: TaskStop, ID: f[1]}
		default:
			c.fail("usage: :task stop [id]")
		}
	case "help", "?":
		c.info(taskUsage)
	default:
		c.taskReq = &TaskRequest{Action: TaskRun, Name: f[0]}
	}
}
