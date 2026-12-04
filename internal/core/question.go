package core

import (
	"fmt"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// QuestionInfo is a question an agent asked through ui.ask.
type QuestionInfo struct {
	ID       string
	Agent    string
	Question string
	Options  []string
}

type questionState struct {
	list     []QuestionInfo
	lines    []string
	title    string
	selected int
	active   bool
}

type questionAnswer struct {
	id        string
	answer    string
	cancelled bool
	set       bool
}

// SetQuestions replaces the queued agent questions.
func (c *Core) SetQuestions(list []QuestionInfo) {
	c.question.active = len(list) > 0
	c.question.list = append(c.question.list[:0], list...)
	c.question.lines = c.question.lines[:0]
	c.question.title = fmt.Sprintf(" Agent asks (%d) ", len(list))
	for _, q := range list {
		c.question.lines = append(c.question.lines, q.Agent+": "+q.Question)
		for i, opt := range q.Options {
			c.question.lines = append(c.question.lines, fmt.Sprintf("  %d. %s", i+1, opt))
		}
	}
	if c.question.selected >= len(list) {
		c.question.selected = max(len(list)-1, 0)
	}
}

// Questions returns the queued agent questions.
func (c *Core) Questions() []QuestionInfo { return c.question.list }

// TakeQuestionAnswer returns and clears the answer the user gave.
func (c *Core) TakeQuestionAnswer() (id, answer string, cancelled, ok bool) {
	a := c.questionAnswer
	c.questionAnswer = questionAnswer{}
	return a.id, a.answer, a.cancelled, a.set
}

// questionKey handles keys while a question modal is open. It consumes every
// key except the detach prefix.
func (c *Core) questionKey(k string) bool {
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
	if len(c.question.list) == 0 {
		return true
	}
	n := len(c.question.list)
	q := c.question.list[c.question.selected]
	switch k {
	case "j", "<Down>", "о", "О":
		c.question.selected = (c.question.selected + 1) % n
	case "k", "<Up>", "л", "Л":
		c.question.selected = (c.question.selected + n - 1) % n
	case "<CR>":
		c.answerQuestion(q, 0)
	case "<Esc>":
		c.questionAnswer = questionAnswer{id: q.ID, cancelled: true, set: true}
		c.removeQuestion()
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		idx := int(k[0] - '1')
		if idx < len(q.Options) {
			c.answerQuestion(q, idx)
		}
	}
	return true
}

func (c *Core) answerQuestion(q QuestionInfo, index int) {
	answer := ""
	if index >= 0 && index < len(q.Options) {
		answer = q.Options[index]
	}
	c.questionAnswer = questionAnswer{id: q.ID, answer: answer, set: true}
	c.removeQuestion()
}

func (c *Core) removeQuestion() {
	if len(c.question.list) == 0 {
		return
	}
	c.question.list = append(c.question.list[:c.question.selected], c.question.list[c.question.selected+1:]...)
	c.question.active = len(c.question.list) > 0
	if c.question.selected >= len(c.question.list) {
		c.question.selected = max(len(c.question.list)-1, 0)
	}
	c.SetQuestions(c.question.list)
}

// renderQuestions draws the question modal over the current screen.
func (c *Core) renderQuestions(g *ui.Grid, cur ui.Cursor) ui.Cursor {
	if !c.question.active {
		return cur
	}
	width := 24
	for _, line := range c.question.lines {
		if w := ui.TextWidth(line) + 4; w > width {
			width = w
		}
	}
	width = min(width, max(g.W-2, 10))
	height := min(len(c.question.lines)+4, max(g.H-2, 4))
	x := max((g.W-width)/2, 0)
	y := max((g.H-height)/2, 0)
	g.Fill(x, y, width, height, ' ', c.theme.Status)
	g.Text(x+1, y, x+width, c.question.title, c.theme.ModeSel)
	for i := 0; i < height-3 && i < len(c.question.lines); i++ {
		st := c.theme.Text
		g.Text(x+1, y+1+i, x+width-1, c.question.lines[i], st)
	}
	g.Text(x+1, y+height-2, x+width-1, " j/k select · Enter answer · 1..9 · Esc cancel", c.theme.StatusDim)
	return ui.Cursor{Shape: ui.CursorHidden}
}
