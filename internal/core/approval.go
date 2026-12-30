package core

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// ApprovalMethodACPTool marks one ACP session/request_permission decision. The
// approval window can switch such an agent to a new mode while allowing it and
// answers its allow_always/reject_always choices with a number key.
const ApprovalMethodACPTool = "acp.tool"

// Standard ACP permission decision values carried by ApprovalOption.Value.
const (
	ApprovalAllowOnce    = "allow_once"
	ApprovalAllowAlways  = "allow_always"
	ApprovalRejectOnce   = "reject_once"
	ApprovalRejectAlways = "reject_always"
)

// ApprovalOption is one answer an ACP permission request offers. Value is the
// decision value (ApprovalAllowOnce, ApprovalAllowAlways, ...) and Label the
// display text shown under the queued request.
type ApprovalOption struct {
	Value string
	Label string
}

// ApprovalInfo is one policy decision an agent is waiting for.
type ApprovalInfo struct {
	ID     string
	Agent  string
	Method string
	Detail string
	// Options lists the permission choices of an ACP request that offers
	// more than the binary allow/reject prompt. Number keys pick them.
	Options []ApprovalOption
}

type approvalState struct {
	list     []ApprovalInfo
	lines    []string
	hints    []string // numbered option lines, parallel to list ("" = none)
	title    string
	selected int
	active   bool
}

type approvalDecision struct {
	id          string
	allow       bool
	permissions string // ACP mode to switch to after allowing, if any
	option      string // decision value of a chosen ACP permission option
	set         bool
}

// SetApprovals replaces the list of queued decisions. The caller builds it
// outside the render path; render only reads the preformatted lines.
func (c *Core) SetApprovals(list []ApprovalInfo) {
	c.approval.active = len(list) > 0
	c.approval.list = append(c.approval.list[:0], list...)
	c.approval.lines = c.approval.lines[:0]
	c.approval.hints = c.approval.hints[:0]
	c.approval.title = fmt.Sprintf(" Agents waiting (%d) ", len(list))
	for _, a := range list {
		line := a.Agent + "  " + a.Method
		if a.Detail != "" {
			line += "  " + a.Detail
		}
		c.approval.lines = append(c.approval.lines, line)
		c.approval.hints = append(c.approval.hints, approvalOptionHint(a.Options))
	}
	if c.approval.selected >= len(list) {
		c.approval.selected = max(len(list)-1, 0)
	}
}

// SetAgentStatus updates the status-bar indicator for server-owned agents.
// The text is built once here so rendering stays allocation-free.
func (c *Core) SetAgentStatus(running, waiting int) {
	c.agentsRunning, c.agentsWaiting = running, waiting
	if running == 0 && waiting == 0 {
		c.agentsText = ""
		return
	}
	var b strings.Builder
	b.WriteString("⚙ ")
	b.WriteString(fmt.Sprint(running))
	b.WriteString(" agent")
	if running != 1 {
		b.WriteString("s")
	}
	if waiting > 0 {
		b.WriteString(" · ")
		b.WriteString(fmt.Sprint(waiting))
		b.WriteString(" waiting")
	}
	c.agentsText = b.String()
}

// approvalOptionHint prebuilds the numbered option line shown under a queued
// ACP permission request ("1 Allow once · 2 Allow always"). It returns "" for
// entries without choices so the render path stays allocation-free.
func approvalOptionHint(options []ApprovalOption) string {
	if len(options) == 0 {
		return ""
	}
	var b strings.Builder
	for i, o := range options {
		if i > 0 {
			b.WriteString(" · ")
		}
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteString(" ")
		b.WriteString(o.Label)
	}
	return b.String()
}

// Approvals returns the queued decisions.
func (c *Core) Approvals() []ApprovalInfo { return c.approval.list }

// TakeApprovalDecision returns and clears the answer the user just gave.
// permissions is non-empty when an ACP request was allowed with a mode switch;
// option is the decision value of a chosen ACP permission option.
func (c *Core) TakeApprovalDecision() (id string, allow bool, permissions string, option string, ok bool) {
	d := c.approvalDecision
	c.approvalDecision = approvalDecision{}
	return d.id, d.allow, d.permissions, d.option, d.set
}

// approvalKey handles keys while the approvals window is open. It consumes
// every key except the detach prefix, so normal editing cannot happen behind
// a modal policy decision.
func (c *Core) approvalKey(k string) bool {
	if c.detachPrefix {
		c.detachPrefix = false
		if k == "d" || k == "D" || k == "в" || k == "В" {
			c.detach = true
		}
		return true
	}
	if k == "<C-q>" {
		c.detachPrefix = true
		return true
	}
	switch k {
	case "j", "<Down>", "о", "О":
		if len(c.approval.list) > 0 {
			c.approval.selected = (c.approval.selected + 1) % len(c.approval.list)
		}
	case "k", "<Up>", "л", "Л":
		if len(c.approval.list) > 0 {
			c.approval.selected = (c.approval.selected + len(c.approval.list) - 1) % len(c.approval.list)
		}
	case "y", "Y", "н", "Н", "<CR>":
		c.decideApproval(true)
	case "n", "N", "т", "Т", "<Esc>":
		c.decideApproval(false)
	case "a", "A", "ф", "Ф":
		c.decideApprovalMode(true, "auto")
	case "s", "S", "ы", "Ы":
		c.decideApprovalMode(true, "semi")
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		c.decideApprovalOption(int(k[0] - '1'))
	}
	return true
}

func (c *Core) decideApproval(allow bool) {
	c.decideApprovalMode(allow, "")
}

// decideApprovalMode answers one request and asks the server to switch an ACP
// agent to permissions before it continues. The keys do nothing for a non-ACP
// policy request, so the modal stays open.
func (c *Core) decideApprovalMode(allow bool, permissions string) {
	if len(c.approval.list) == 0 {
		return
	}
	a := c.approval.list[c.approval.selected]
	if permissions != "" && a.Method != ApprovalMethodACPTool {
		return
	}
	c.takeApprovalRow(a.ID, allow, permissions, "")
}

// decideApprovalOption answers the selected request with one of its ACP
// permission choices picked by a number key. It does nothing when the entry
// has no such option, so the modal stays open.
func (c *Core) decideApprovalOption(idx int) {
	if len(c.approval.list) == 0 {
		return
	}
	a := c.approval.list[c.approval.selected]
	if idx < 0 || idx >= len(a.Options) {
		return
	}
	o := a.Options[idx]
	allow := o.Value == ApprovalAllowOnce || o.Value == ApprovalAllowAlways
	c.takeApprovalRow(a.ID, allow, "", o.Value)
}

// takeApprovalRow records the decision and removes the selected row from the
// modal. The server sends the new queue after resolving this entry; hiding the
// row immediately makes the answer visible even before that round trip.
func (c *Core) takeApprovalRow(id string, allow bool, permissions, option string) {
	sel := c.approval.selected
	c.approvalDecision = approvalDecision{id: id, allow: allow, permissions: permissions, option: option, set: true}
	c.approval.list = append(c.approval.list[:sel], c.approval.list[sel+1:]...)
	c.approval.lines = append(c.approval.lines[:sel], c.approval.lines[sel+1:]...)
	c.approval.hints = append(c.approval.hints[:sel], c.approval.hints[sel+1:]...)
	if c.approval.selected >= len(c.approval.list) {
		c.approval.selected = max(len(c.approval.list)-1, 0)
	}
	c.approval.active = len(c.approval.list) > 0
}

const (
	approvalFooter          = " y allow · n deny · j/k select · Ctrl-q d detach"
	approvalFooterACP       = " y allow · n deny · a auto · s semi · j/k select · Ctrl-q d detach"
	approvalFooterACPChoice = " 1-9 pick option · y allow · n deny · a auto · s semi · j/k select · Ctrl-q d detach"
)

// renderApprovals draws a centered modal over the current screen.
func (c *Core) renderApprovals(g *ui.Grid, cur ui.Cursor) ui.Cursor {
	if !c.approval.active {
		return cur
	}
	footer := approvalFooter
	hasChoices := false
	if len(c.approval.list) > 0 && c.approval.list[c.approval.selected].Method == ApprovalMethodACPTool {
		footer = approvalFooterACP
		hasChoices = len(c.approval.list[c.approval.selected].Options) > 0
		if hasChoices {
			footer = approvalFooterACPChoice
		}
	}
	width := 20
	if w := ui.TextWidth(footer) + 2; w > width {
		width = w
	}
	for _, line := range c.approval.lines {
		if w := ui.TextWidth(line) + 4; w > width {
			width = w
		}
	}
	hintRows := 0
	if hasChoices && c.approval.selected < len(c.approval.hints) && c.approval.hints[c.approval.selected] != "" {
		hintRows = 1
		if w := ui.TextWidth(c.approval.hints[c.approval.selected]) + 4; w > width {
			width = w
		}
	}
	width = min(width, max(g.W-2, 10))
	height := min(len(c.approval.lines)+hintRows+4, max(g.H-2, 4))
	x := max((g.W-width)/2, 0)
	y := max((g.H-height)/2, 0)
	g.Fill(x, y, width, height, ' ', c.theme.Status)
	g.Text(x+1, y, x+width, c.approval.title, c.theme.ModeNormal)
	row := 0
	for i := 0; i < len(c.approval.lines) && row < height-3; i++ {
		st := c.theme.Text
		prefix := "  "
		if i == c.approval.selected {
			st = c.theme.Selection
			prefix = "> "
		}
		g.Text(x+1, y+1+row, x+width-1, prefix, st)
		g.Text(x+3, y+1+row, x+width-1, c.approval.lines[i], st)
		row++
		if i == c.approval.selected && row < height-3 && c.approval.hints[i] != "" {
			g.Text(x+1, y+1+row, x+width-1, "  ", c.theme.StatusDim)
			g.Text(x+3, y+1+row, x+width-1, c.approval.hints[i], c.theme.StatusDim)
			row++
		}
	}
	g.Text(x+1, y+height-2, x+width-1, footer, c.theme.StatusDim)
	return ui.Cursor{Shape: ui.CursorHidden}
}
