package core

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// QuestionFieldKind describes how one field/question in a prompt is answered.
type QuestionFieldKind uint8

const (
	QuestionSingle  QuestionFieldKind = iota // pick one option
	QuestionMulti                            // toggle zero or more options
	QuestionBool                             // yes / no choice
	QuestionText                             // free-text string input
	QuestionInteger                          // integer input
	QuestionNumber                           // floating-point input
)

// QuestionOption is one selectable choice in a single- or multi-select field.
type QuestionOption struct {
	Value       string // wire value returned to the agent (falls back to Label)
	Label       string // display label shown to the user
	Description string // optional secondary description
}

// QuestionField is one question or form field inside a QuestionInfo.
type QuestionField struct {
	Key         string
	Label       string
	Description string
	Kind        QuestionFieldKind
	Required    bool
	AllowCustom bool // append an "Other (type custom answer)" option for single/multi select
	Options     []QuestionOption
	MinItems    int
	MaxItems    int
	HasMinItems bool
	HasMaxItems bool
	Default     string   // default value for single/bool/text/number
	Defaults    []string // default selected values for multi-select
}

func (f QuestionField) hasCustom() bool {
	return f.AllowCustom && (f.Kind == QuestionSingle || f.Kind == QuestionMulti)
}

func (f QuestionField) optionCount() int {
	n := len(f.Options)
	if f.hasCustom() {
		n++
	}
	return n
}

// QuestionInfo is a question or form an agent asked the human to answer.
type QuestionInfo struct {
	ID       string
	Agent    string
	Question string          // header message / prompt
	Options  []string        // shorthand for single-select ui.ask
	Fields   []QuestionField // structured fields for ACP elicitation or choice prompts
}

// QuestionFieldAnswer is the user's answer for one field.
type QuestionFieldAnswer struct {
	Key    string
	Value  string
	Values []string
	Index  int
	Bool   bool
	Custom bool // true when the user typed a custom answer via the Other option
}

// QuestionResult is the completed user response returned by TakeQuestionAnswer.
type QuestionResult struct {
	ID        string
	Answer    string                // shorthand for single-field single-select/text
	Index     int                   // chosen option index for single-select (-1 if none/custom)
	Custom    bool                  // true when single-field answer came from custom text input
	Fields    []QuestionFieldAnswer // answers for all fields
	Declined  bool                  // user explicitly declined
	Cancelled bool                  // user cancelled
}

type questionFieldDraft struct {
	cursor        int    // highlighted option index (single/multi/bool)
	chosen        int    // selected option index for single/bool (-1 if not yet chosen)
	checked       []bool // toggled checkboxes for multi
	customChecked bool   // whether the custom Other option is checked (multi)
	customEditing bool   // true while typing into the custom Other input
	text          string // input text for text/integer/number or custom Other answer
	answered      bool   // user has explicitly confirmed/modified this field
}

type questionDraft struct {
	id     string
	fields []questionFieldDraft
	field  int    // active field index
	scroll int    // vertical scroll offset in content rows
	errMsg string // inline validation error message
}

type questionRenderRow struct {
	text      string
	prefix    string
	optionIdx int // >= 0 if this row belongs to an option
	isHeader  bool
	isDesc    bool
	isInput   bool
	isError   bool
	selected  bool
}

type questionHitTab struct {
	x1, x2 int
	y      int
	label  string
	field  int
	active bool
}

type questionHitButton struct {
	x1, x2 int
	y      int
	label  string
	action uint8
}

const (
	qBtnNone uint8 = iota
	qBtnPrev
	qBtnNext
	qBtnSubmit
	qBtnCancel
)

type questionState struct {
	list     []QuestionInfo
	drafts   []questionDraft
	selected int // active queued question index
	title    string
	active   bool

	// Cached layout for zero-allocation steady-state rendering and hit testing.
	dirty     bool
	layoutW   int
	layoutH   int
	boxX      int
	boxY      int
	boxW      int
	boxH      int
	bodyY     int
	bodyH     int
	inputRowY int
	inputX    int
	hasCursor bool
	cursorX   int
	cursorY   int
	footer    string
	header    []string
	tabs      []questionHitTab
	rows      []questionRenderRow
	buttons   []questionHitButton
}

// SetQuestions replaces the queued agent questions while preserving drafts for
// any questions that remain queued.
func (c *Core) SetQuestions(list []QuestionInfo) {
	prevDrafts := make(map[string]questionDraft, len(c.question.drafts))
	for _, d := range c.question.drafts {
		prevDrafts[d.id] = d
	}
	activeID := ""
	if c.question.selected >= 0 && c.question.selected < len(c.question.list) {
		activeID = c.question.list[c.question.selected].ID
	}

	c.question.list = c.question.list[:0]
	c.question.drafts = c.question.drafts[:0]
	newSelected := 0
	for i, raw := range list {
		q := normalizeQuestion(raw)
		c.question.list = append(c.question.list, q)
		if d, ok := prevDrafts[q.ID]; ok && len(d.fields) == len(q.Fields) {
			c.question.drafts = append(c.question.drafts, d)
		} else {
			c.question.drafts = append(c.question.drafts, initQuestionDraft(q))
		}
		if q.ID == activeID {
			newSelected = i
		}
	}
	c.question.active = len(c.question.list) > 0
	c.question.selected = newSelected
	if c.question.selected >= len(c.question.list) {
		c.question.selected = max(len(c.question.list)-1, 0)
	}
	c.question.title = fmt.Sprintf(" Agent asks (%d) ", len(c.question.list))
	c.question.dirty = true
}

func normalizeQuestion(q QuestionInfo) QuestionInfo {
	if len(q.Fields) == 0 {
		opts := make([]QuestionOption, len(q.Options))
		for i, o := range q.Options {
			opts[i] = QuestionOption{Value: o, Label: o}
		}
		if len(opts) == 0 {
			opts = []QuestionOption{{Value: "OK", Label: "OK"}}
		}
		q.Fields = []QuestionField{{
			Key:         "answer",
			Kind:        QuestionSingle,
			Required:    true,
			AllowCustom: true,
			Options:     opts,
		}}
		return q
	}
	fields := make([]QuestionField, len(q.Fields))
	for i, f := range q.Fields {
		if f.Kind == QuestionBool && len(f.Options) == 0 {
			f.Options = []QuestionOption{
				{Value: "true", Label: "Yes"},
				{Value: "false", Label: "No"},
			}
		} else if len(f.Options) > 0 {
			opts := make([]QuestionOption, len(f.Options))
			for j, o := range f.Options {
				if o.Label == "" {
					o.Label = o.Value
				}
				if o.Value == "" {
					o.Value = o.Label
				}
				opts[j] = o
			}
			f.Options = opts
		}
		fields[i] = f
	}
	q.Fields = fields
	return q
}

func initQuestionDraft(q QuestionInfo) questionDraft {
	d := questionDraft{
		id:     q.ID,
		fields: make([]questionFieldDraft, len(q.Fields)),
	}
	for i, f := range q.Fields {
		fd := questionFieldDraft{chosen: -1}
		switch f.Kind {
		case QuestionSingle:
			if len(f.Options) > 0 {
				fd.cursor = 0
				if f.Default != "" {
					for j, o := range f.Options {
						if o.Value == f.Default || o.Label == f.Default {
							fd.cursor = j
							fd.chosen = j
							fd.answered = true
							break
						}
					}
				}
			}
		case QuestionBool:
			if f.Default == "true" {
				fd.cursor = 0
				fd.chosen = 0
				fd.answered = true
			} else if f.Default == "false" {
				fd.cursor = 1
				fd.chosen = 1
				fd.answered = true
			} else {
				fd.cursor = 0
			}
		case QuestionMulti:
			fd.checked = make([]bool, len(f.Options))
			if len(f.Defaults) > 0 {
				defSet := make(map[string]bool, len(f.Defaults))
				for _, v := range f.Defaults {
					defSet[v] = true
				}
				for j, o := range f.Options {
					if defSet[o.Value] || defSet[o.Label] {
						fd.checked[j] = true
						fd.answered = true
					}
				}
			}
		case QuestionText, QuestionInteger, QuestionNumber:
			fd.text = f.Default
			if fd.text != "" {
				fd.answered = true
			}
		}
		d.fields[i] = fd
	}
	return d
}

// Questions returns the queued agent questions.
func (c *Core) Questions() []QuestionInfo { return c.question.list }

// TakeQuestionAnswer returns and clears the completed answer the user gave.
func (c *Core) TakeQuestionAnswer() (QuestionResult, bool) {
	if !c.questionAnswerSet {
		return QuestionResult{}, false
	}
	res := c.questionAnswer
	c.questionAnswer = QuestionResult{}
	c.questionAnswerSet = false
	return res, true
}

func (c *Core) activeQuestion() (*QuestionInfo, *questionDraft) {
	if !c.question.active || len(c.question.list) == 0 {
		return nil, nil
	}
	idx := c.question.selected
	if idx < 0 || idx >= len(c.question.list) {
		idx = 0
		c.question.selected = 0
	}
	return &c.question.list[idx], &c.question.drafts[idx]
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
	q, d := c.activeQuestion()
	if q == nil || len(q.Fields) == 0 {
		return true
	}
	if d.field < 0 || d.field >= len(q.Fields) {
		d.field = 0
	}
	f := q.Fields[d.field]
	fd := &d.fields[d.field]
	d.errMsg = ""

	switch k {
	case "<Esc>":
		if fd.customEditing {
			fd.customEditing = false
			c.question.dirty = true
			return true
		}
		c.cancelActiveQuestion()
		return true
	case "<C-c>":
		c.cancelActiveQuestion()
		return true
	case "<C-n>":
		if len(c.question.list) > 1 {
			c.question.selected = (c.question.selected + 1) % len(c.question.list)
			c.question.dirty = true
		}
		return true
	case "<C-p>":
		if len(c.question.list) > 1 {
			c.question.selected = (c.question.selected + len(c.question.list) - 1) % len(c.question.list)
			c.question.dirty = true
		}
		return true
	case "<Tab>":
		if len(q.Fields) > 1 {
			fd.customEditing = false
			c.selectQuestionField(d, (d.field+1)%len(q.Fields))
			return true
		}
	case "<S-Tab>":
		if len(q.Fields) > 1 {
			fd.customEditing = false
			c.selectQuestionField(d, (d.field+len(q.Fields)-1)%len(q.Fields))
			return true
		}
	}

	if fd.customEditing {
		c.questionCustomKey(q, d, f, fd, k)
		c.question.dirty = true
		return true
	}

	switch f.Kind {
	case QuestionText, QuestionInteger, QuestionNumber:
		c.questionTextKey(q, d, fd, k)
	case QuestionMulti:
		c.questionMultiKey(q, d, f, fd, k)
	default: // QuestionSingle, QuestionBool
		c.questionSingleKey(q, d, f, fd, k)
	}
	c.question.dirty = true
	return true
}

func (c *Core) selectQuestionField(d *questionDraft, idx int) {
	if d.field >= 0 && d.field < len(d.fields) {
		d.fields[d.field].customEditing = false
	}
	d.field = idx
	d.scroll = 0
	d.errMsg = ""
	c.question.dirty = true
}

func (c *Core) questionCustomKey(q *QuestionInfo, d *questionDraft, f QuestionField, fd *questionFieldDraft, k string) {
	customIdx := len(f.Options)
	switch k {
	case "<CR>":
		s := strings.TrimSpace(fd.text)
		if f.Kind == QuestionSingle {
			fd.chosen = customIdx
			if s == "" && f.Required {
				d.errMsg = "enter a custom answer"
				return
			}
			fd.answered = s != ""
			fd.customEditing = false
			c.advanceOrSubmitQuestion(q, d)
			return
		}
		if s != "" {
			fd.customChecked = true
			fd.answered = true
		} else {
			fd.customChecked = false
		}
		fd.customEditing = false
		c.advanceOrSubmitQuestion(q, d)
	case "<BS>":
		if fd.text != "" {
			_, size := utf8.DecodeLastRuneInString(fd.text)
			fd.text = fd.text[:len(fd.text)-size]
		}
	case "<Up>":
		fd.customEditing = false
		if len(f.Options) > 0 {
			fd.cursor = len(f.Options) - 1
		}
	case "<Down>":
		fd.customEditing = false
		if f.optionCount() > 0 {
			fd.cursor = 0
		}
	case " ", "<Space>":
		fd.text += " "
	default:
		if utf8.RuneCountInString(k) == 1 && k != "" && k[0] >= 0x20 {
			fd.text += k
		}
	}
}

func (c *Core) questionSingleKey(q *QuestionInfo, d *questionDraft, f QuestionField, fd *questionFieldDraft, k string) {
	n := f.optionCount()
	customIdx := len(f.Options)
	hasCustom := f.hasCustom()
	switch k {
	case "j", "<Down>", "о", "О", "<Tab>":
		if n > 0 {
			fd.cursor = (fd.cursor + 1) % n
		}
	case "k", "<Up>", "л", "Л", "<S-Tab>":
		if n > 0 {
			fd.cursor = (fd.cursor + n - 1) % n
		}
	case "<Right>", "l", "д":
		if len(q.Fields) > 1 {
			c.selectQuestionField(d, (d.field+1)%len(q.Fields))
		}
	case "<Left>", "h", "р":
		if len(q.Fields) > 1 {
			c.selectQuestionField(d, (d.field+len(q.Fields)-1)%len(q.Fields))
		}
	case " ", "<Space>":
		if hasCustom && fd.cursor == customIdx {
			fd.chosen = customIdx
			fd.customEditing = true
			return
		}
		if n > 0 {
			fd.chosen = fd.cursor
			fd.answered = true
		}
	case "<CR>":
		if hasCustom && fd.cursor == customIdx {
			fd.chosen = customIdx
			if strings.TrimSpace(fd.text) == "" {
				fd.customEditing = true
				return
			}
			fd.answered = true
			c.advanceOrSubmitQuestion(q, d)
			return
		}
		if n > 0 {
			fd.chosen = fd.cursor
			fd.answered = true
		}
		c.advanceOrSubmitQuestion(q, d)
	case "y", "Y", "н", "Н":
		if f.Kind == QuestionBool && n >= 1 {
			fd.cursor = 0
			fd.chosen = 0
			fd.answered = true
			c.advanceOrSubmitQuestion(q, d)
		}
	case "n", "N", "т", "Т":
		if f.Kind == QuestionBool && n >= 2 {
			fd.cursor = 1
			fd.chosen = 1
			fd.answered = true
			c.advanceOrSubmitQuestion(q, d)
		}
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		idx := int(k[0] - '1')
		if idx < n {
			fd.cursor = idx
			fd.chosen = idx
			if hasCustom && idx == customIdx {
				fd.customEditing = true
				return
			}
			fd.answered = true
			c.advanceOrSubmitQuestion(q, d)
		}
	}
}

func (c *Core) questionMultiKey(q *QuestionInfo, d *questionDraft, f QuestionField, fd *questionFieldDraft, k string) {
	n := f.optionCount()
	customIdx := len(f.Options)
	hasCustom := f.hasCustom()
	switch k {
	case "j", "<Down>", "о", "О", "<Tab>":
		if n > 0 {
			fd.cursor = (fd.cursor + 1) % n
		}
	case "k", "<Up>", "л", "Л", "<S-Tab>":
		if n > 0 {
			fd.cursor = (fd.cursor + n - 1) % n
		}
	case "<Right>", "l", "д":
		if len(q.Fields) > 1 {
			c.selectQuestionField(d, (d.field+1)%len(q.Fields))
		}
	case "<Left>", "h", "р":
		if len(q.Fields) > 1 {
			c.selectQuestionField(d, (d.field+len(q.Fields)-1)%len(q.Fields))
		}
	case " ", "<Space>":
		if hasCustom && fd.cursor == customIdx {
			if fd.customChecked {
				fd.customChecked = false
			} else {
				fd.customChecked = true
				fd.customEditing = true
			}
			fd.answered = true
			return
		}
		if fd.cursor >= 0 && fd.cursor < len(fd.checked) {
			fd.checked[fd.cursor] = !fd.checked[fd.cursor]
			fd.answered = true
		}
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		idx := int(k[0] - '1')
		if hasCustom && idx == customIdx {
			fd.cursor = customIdx
			fd.customChecked = true
			fd.customEditing = true
			fd.answered = true
			return
		}
		if idx < len(fd.checked) {
			fd.cursor = idx
			fd.checked[idx] = !fd.checked[idx]
			fd.answered = true
		}
	case "<CR>":
		if hasCustom && fd.cursor == customIdx && !fd.customChecked && strings.TrimSpace(fd.text) == "" && multiCheckedCount(*fd) == 0 {
			fd.customChecked = true
			fd.customEditing = true
			return
		}
		fd.answered = true
		c.advanceOrSubmitQuestion(q, d)
	}
}

func (c *Core) questionTextKey(q *QuestionInfo, d *questionDraft, fd *questionFieldDraft, k string) {
	switch k {
	case "<CR>":
		fd.answered = true
		c.advanceOrSubmitQuestion(q, d)
	case "<BS>":
		if fd.text != "" {
			_, size := utf8.DecodeLastRuneInString(fd.text)
			fd.text = fd.text[:len(fd.text)-size]
		}
	case "<Up>":
		if len(q.Fields) > 1 {
			c.selectQuestionField(d, (d.field+len(q.Fields)-1)%len(q.Fields))
		}
	case "<Down>":
		if len(q.Fields) > 1 {
			c.selectQuestionField(d, (d.field+1)%len(q.Fields))
		}
	case " ", "<Space>":
		fd.text += " "
	default:
		if utf8.RuneCountInString(k) == 1 && k != "" && k[0] >= 0x20 {
			fd.text += k
		}
	}
}

func (c *Core) questionPaste(text string) {
	q, d := c.activeQuestion()
	if q == nil || d.field < 0 || d.field >= len(q.Fields) {
		return
	}
	f := q.Fields[d.field]
	fd := &d.fields[d.field]
	switch {
	case f.Kind == QuestionText || f.Kind == QuestionInteger || f.Kind == QuestionNumber:
		fd.text += singleLinePaste(text)
	case f.hasCustom() && (fd.customEditing || fd.cursor == len(f.Options)):
		fd.cursor = len(f.Options)
		if f.Kind == QuestionSingle {
			fd.chosen = len(f.Options)
		} else {
			fd.customChecked = true
		}
		fd.customEditing = true
		fd.text += singleLinePaste(text)
	default:
		return
	}
	d.errMsg = ""
	c.question.dirty = true
}

func (c *Core) advanceOrSubmitQuestion(q *QuestionInfo, d *questionDraft) {
	if d.field < len(q.Fields)-1 {
		if msg := validateQuestionField(q.Fields[d.field], d.fields[d.field]); msg != "" {
			d.errMsg = msg
			c.question.dirty = true
			return
		}
		c.selectQuestionField(d, d.field+1)
		return
	}
	c.submitActiveQuestion()
}

func (c *Core) submitActiveQuestion() {
	q, d := c.activeQuestion()
	if q == nil {
		return
	}
	// If the active single/bool field has cursor on a valid option and nothing
	// chosen yet, accept the highlighted option on submit.
	if d.field >= 0 && d.field < len(q.Fields) {
		af := q.Fields[d.field]
		afd := &d.fields[d.field]
		if af.hasCustom() && afd.customEditing {
			if af.Kind == QuestionSingle {
				afd.chosen = len(af.Options)
			} else {
				afd.customChecked = strings.TrimSpace(afd.text) != ""
			}
		} else if (af.Kind == QuestionSingle || af.Kind == QuestionBool) && afd.chosen < 0 && af.optionCount() > 0 {
			afd.chosen = afd.cursor
			afd.answered = true
		}
	}
	for i, f := range q.Fields {
		if msg := validateQuestionField(f, d.fields[i]); msg != "" {
			d.field = i
			d.scroll = 0
			d.errMsg = msg
			if f.hasCustom() && ((f.Kind == QuestionSingle && d.fields[i].chosen == len(f.Options)) ||
				(f.Kind == QuestionMulti && d.fields[i].customChecked && strings.TrimSpace(d.fields[i].text) == "")) {
				d.fields[i].customEditing = true
			}
			c.question.dirty = true
			return
		}
	}
	res := QuestionResult{
		ID:     q.ID,
		Index:  -1,
		Fields: make([]QuestionFieldAnswer, len(q.Fields)),
	}
	for i, f := range q.Fields {
		fd := d.fields[i]
		ans := QuestionFieldAnswer{Key: f.Key, Index: -1}
		switch f.Kind {
		case QuestionSingle:
			idx := fd.chosen
			if f.hasCustom() && idx == len(f.Options) {
				s := strings.TrimSpace(fd.text)
				ans.Index = -1
				ans.Value = s
				ans.Custom = s != ""
			} else if idx < 0 && !f.Required {
				ans.Index = -1
			} else if idx >= 0 && idx < len(f.Options) {
				ans.Index = idx
				ans.Value = f.Options[idx].Value
			}
		case QuestionBool:
			if fd.chosen == 0 {
				ans.Index = 0
				ans.Bool = true
				ans.Value = "true"
			} else if fd.chosen == 1 {
				ans.Index = 1
				ans.Bool = false
				ans.Value = "false"
			}
		case QuestionMulti:
			var vals []string
			for j, ok := range fd.checked {
				if ok && j < len(f.Options) {
					vals = append(vals, f.Options[j].Value)
				}
			}
			if f.hasCustom() && fd.customChecked {
				if s := strings.TrimSpace(fd.text); s != "" {
					vals = append(vals, s)
					ans.Custom = true
				}
			}
			ans.Values = vals
			ans.Value = strings.Join(vals, ", ")
		case QuestionText, QuestionInteger, QuestionNumber:
			ans.Value = strings.TrimSpace(fd.text)
		}
		res.Fields[i] = ans
	}
	if len(res.Fields) == 1 {
		res.Answer = res.Fields[0].Value
		res.Index = res.Fields[0].Index
		res.Custom = res.Fields[0].Custom
	}
	c.questionAnswer = res
	c.questionAnswerSet = true
	c.removeQuestion()
}

func multiCheckedCount(fd questionFieldDraft) int {
	count := 0
	for _, ok := range fd.checked {
		if ok {
			count++
		}
	}
	if fd.customChecked && strings.TrimSpace(fd.text) != "" {
		count++
	}
	return count
}

func validateQuestionField(f QuestionField, fd questionFieldDraft) string {
	switch f.Kind {
	case QuestionSingle:
		if f.hasCustom() && fd.chosen == len(f.Options) {
			if f.Required && strings.TrimSpace(fd.text) == "" {
				return "enter a custom answer"
			}
			return ""
		}
		if f.Required && (fd.chosen < 0 || fd.chosen >= len(f.Options)) {
			return "choose an option"
		}
	case QuestionBool:
		if f.Required && (fd.chosen < 0 || fd.chosen >= len(f.Options)) {
			return "choose an option"
		}
	case QuestionMulti:
		if f.hasCustom() && fd.customChecked && strings.TrimSpace(fd.text) == "" {
			return "enter a custom answer"
		}
		count := multiCheckedCount(fd)
		if f.HasMinItems && count < f.MinItems {
			return fmt.Sprintf("select at least %d option(s)", f.MinItems)
		}
		if f.Required && count == 0 {
			return "select at least 1 option"
		}
		if f.HasMaxItems && count > f.MaxItems {
			return fmt.Sprintf("select at most %d option(s)", f.MaxItems)
		}
	case QuestionText:
		if f.Required && strings.TrimSpace(fd.text) == "" {
			return "value is required"
		}
	case QuestionInteger:
		s := strings.TrimSpace(fd.text)
		if s == "" {
			if f.Required {
				return "integer value is required"
			}
			return ""
		}
		if _, err := strconv.ParseInt(s, 10, 64); err != nil {
			return "enter a valid integer"
		}
	case QuestionNumber:
		s := strings.TrimSpace(fd.text)
		if s == "" {
			if f.Required {
				return "numeric value is required"
			}
			return ""
		}
		if _, err := strconv.ParseFloat(s, 64); err != nil {
			return "enter a valid number"
		}
	}
	return ""
}

func (c *Core) cancelActiveQuestion() {
	q, _ := c.activeQuestion()
	if q == nil {
		return
	}
	c.questionAnswer = QuestionResult{ID: q.ID, Index: -1, Cancelled: true}
	c.questionAnswerSet = true
	c.removeQuestion()
}

func (c *Core) removeQuestion() {
	if len(c.question.list) == 0 {
		return
	}
	idx := c.question.selected
	c.question.list = append(c.question.list[:idx], c.question.list[idx+1:]...)
	c.question.drafts = append(c.question.drafts[:idx], c.question.drafts[idx+1:]...)
	c.question.active = len(c.question.list) > 0
	if c.question.selected >= len(c.question.list) {
		c.question.selected = max(len(c.question.list)-1, 0)
	}
	c.question.title = fmt.Sprintf(" Agent asks (%d) ", len(c.question.list))
	c.question.dirty = true
}

// questionMouse handles clicks and wheel events while the question modal is open.
func (c *Core) questionMouse(m Mouse) {
	q, d := c.activeQuestion()
	if q == nil {
		return
	}
	if c.question.dirty || c.question.layoutW != c.w || c.question.layoutH != c.h {
		c.rebuildQuestionLayout(c.w, c.h)
	}
	switch m.Action {
	case WheelUp:
		if d.scroll > 0 {
			d.scroll = max(d.scroll-wheelStep, 0)
			c.question.dirty = true
		}
		return
	case WheelDown:
		maxScroll := max(len(c.question.rows)-c.question.bodyH, 0)
		if d.scroll < maxScroll {
			d.scroll = min(d.scroll+wheelStep, maxScroll)
			c.question.dirty = true
		}
		return
	case Press:
	default:
		return
	}
	qs := &c.question
	if m.X < qs.boxX || m.X >= qs.boxX+qs.boxW || m.Y < qs.boxY || m.Y >= qs.boxY+qs.boxH {
		return
	}
	// Field tabs.
	for _, tab := range qs.tabs {
		if m.Y == tab.y && m.X >= tab.x1 && m.X < tab.x2 {
			c.selectQuestionField(d, tab.field)
			return
		}
	}
	// Footer buttons.
	for _, btn := range qs.buttons {
		if m.Y == btn.y && m.X >= btn.x1 && m.X < btn.x2 {
			switch btn.action {
			case qBtnPrev:
				c.selectQuestionField(d, (d.field+len(q.Fields)-1)%len(q.Fields))
			case qBtnNext:
				c.advanceOrSubmitQuestion(q, d)
			case qBtnSubmit:
				c.submitActiveQuestion()
			case qBtnCancel:
				c.cancelActiveQuestion()
			}
			return
		}
	}
	// Option rows.
	if m.Y >= qs.bodyY && m.Y < qs.bodyY+qs.bodyH {
		rowIdx := d.scroll + (m.Y - qs.bodyY)
		if rowIdx >= 0 && rowIdx < len(qs.rows) {
			optIdx := qs.rows[rowIdx].optionIdx
			if optIdx >= 0 && d.field >= 0 && d.field < len(q.Fields) {
				f := q.Fields[d.field]
				fd := &d.fields[d.field]
				d.errMsg = ""
				switch f.Kind {
				case QuestionSingle, QuestionBool:
					if f.hasCustom() && optIdx == len(f.Options) {
						fd.cursor = optIdx
						fd.chosen = optIdx
						fd.customEditing = true
						qs.dirty = true
						return
					}
					if optIdx < len(f.Options) {
						fd.customEditing = false
						fd.cursor = optIdx
						fd.chosen = optIdx
						fd.answered = true
						c.advanceOrSubmitQuestion(q, d)
					}
				case QuestionMulti:
					if f.hasCustom() && optIdx == len(f.Options) {
						fd.cursor = optIdx
						fd.customChecked = true
						fd.customEditing = true
						fd.answered = true
						qs.dirty = true
						return
					}
					if optIdx < len(fd.checked) {
						fd.customEditing = false
						fd.cursor = optIdx
						fd.checked[optIdx] = !fd.checked[optIdx]
						fd.answered = true
						qs.dirty = true
					}
				}
			}
		}
	}
}

func (c *Core) rebuildQuestionLayout(screenW, screenH int) {
	qs := &c.question
	qs.layoutW, qs.layoutH = screenW, screenH
	qs.dirty = false
	qs.header = qs.header[:0]
	qs.tabs = qs.tabs[:0]
	qs.rows = qs.rows[:0]
	qs.buttons = qs.buttons[:0]
	qs.hasCursor = false

	q, d := c.activeQuestion()
	if q == nil || len(q.Fields) == 0 {
		return
	}
	if d.field < 0 || d.field >= len(q.Fields) {
		d.field = 0
	}
	f := q.Fields[d.field]
	fd := &d.fields[d.field]

	// Determine modal width.
	maxW := max(screenW-4, 24)
	desiredW := max(ui.TextWidth(qs.title)+6, 46)
	headerPrompt := q.Agent + ": " + q.Question
	if q.Agent == "" {
		headerPrompt = q.Question
	}
	if w := ui.TextWidth(headerPrompt) + 6; w > desiredW {
		desiredW = w
	}
	if f.Label != "" {
		if w := ui.TextWidth(f.Label) + 6; w > desiredW {
			desiredW = w
		}
	}
	for _, o := range f.Options {
		label := o.Label
		if o.Description != "" {
			label += " — " + o.Description
		}
		if w := ui.TextWidth(label) + 14; w > desiredW {
			desiredW = w
		}
	}
	if f.hasCustom() {
		customLabel := "Other (type custom answer)"
		if fd.text != "" {
			customLabel = "Other: " + fd.text
		}
		if w := ui.TextWidth(customLabel) + 14; w > desiredW {
			desiredW = w
		}
	}
	qs.footer = questionFooterText(q, d, f, fd)
	if w := ui.TextWidth(qs.footer) + 4; w > desiredW {
		desiredW = w
	}
	width := min(desiredW, maxW)
	innerW := max(width-4, 16)

	// Wrap header prompt.
	qs.header = appendWrappedText(qs.header, headerPrompt, innerW)

	// Build content rows for the active field.
	if f.Label != "" && f.Label != q.Question {
		title := f.Label
		if f.Required {
			title += " *"
		}
		for _, ln := range wrapLines(title, innerW) {
			qs.rows = append(qs.rows, questionRenderRow{text: ln, optionIdx: -1, isHeader: true})
		}
	}
	if f.Description != "" {
		for _, ln := range wrapLines(f.Description, innerW) {
			qs.rows = append(qs.rows, questionRenderRow{text: ln, optionIdx: -1, isDesc: true})
		}
	}

	selectedFirstRow, selectedLastRow := -1, -1
	customInputRow := -1
	switch f.Kind {
	case QuestionSingle, QuestionBool:
		optW := max(innerW-8, 8)
		for i, o := range f.Options {
			selected := i == fd.cursor
			bullet := "○ "
			if fd.chosen == i || (len(q.Fields) == 1 && selected && fd.chosen < 0) {
				bullet = "● "
			}
			prefix := fmt.Sprintf("  %d. %s", i+1, bullet)
			if selected {
				prefix = fmt.Sprintf("▸ %d. %s", i+1, bullet)
			}
			text := o.Label
			if o.Description != "" {
				text += " — " + o.Description
			}
			wrapped := wrapLines(text, optW)
			for wi, ln := range wrapped {
				p := "        "
				if wi == 0 {
					p = prefix
				}
				if selected && selectedFirstRow < 0 {
					selectedFirstRow = len(qs.rows)
				}
				qs.rows = append(qs.rows, questionRenderRow{
					prefix:    p,
					text:      ln,
					optionIdx: i,
					selected:  selected,
				})
				if selected {
					selectedLastRow = len(qs.rows) - 1
				}
			}
		}
		if f.hasCustom() {
			i := len(f.Options)
			selected := i == fd.cursor || fd.customEditing
			bullet := "○ "
			if fd.chosen == i || fd.customEditing || (len(q.Fields) == 1 && selected && fd.chosen < 0) {
				bullet = "● "
			}
			prefix := fmt.Sprintf("  %d. %s", i+1, bullet)
			if selected {
				prefix = fmt.Sprintf("▸ %d. %s", i+1, bullet)
			}
			label := "Other (type custom answer)"
			if fd.customEditing {
				label = "Other:"
			} else if strings.TrimSpace(fd.text) != "" {
				label = "Other: " + fd.text
			}
			wrapped := wrapLines(label, optW)
			for wi, ln := range wrapped {
				p := "        "
				if wi == 0 {
					p = prefix
				}
				if selected && selectedFirstRow < 0 {
					selectedFirstRow = len(qs.rows)
				}
				qs.rows = append(qs.rows, questionRenderRow{
					prefix:    p,
					text:      ln,
					optionIdx: i,
					selected:  selected && !fd.customEditing,
				})
				if selected {
					selectedLastRow = len(qs.rows) - 1
				}
			}
			if fd.customEditing {
				customInputRow = len(qs.rows)
				qs.rows = append(qs.rows, questionRenderRow{
					prefix:    "› ",
					text:      fd.text,
					optionIdx: i,
					isInput:   true,
					selected:  true,
				})
				selectedLastRow = customInputRow
			}
		}
	case QuestionMulti:
		optW := max(innerW-10, 8)
		for i, o := range f.Options {
			selected := i == fd.cursor
			box := "[ ] "
			if i < len(fd.checked) && fd.checked[i] {
				box = "[x] "
			}
			prefix := fmt.Sprintf("  %d. %s", i+1, box)
			if selected {
				prefix = fmt.Sprintf("▸ %d. %s", i+1, box)
			}
			text := o.Label
			if o.Description != "" {
				text += " — " + o.Description
			}
			wrapped := wrapLines(text, optW)
			for wi, ln := range wrapped {
				p := "          "
				if wi == 0 {
					p = prefix
				}
				if selected && selectedFirstRow < 0 {
					selectedFirstRow = len(qs.rows)
				}
				qs.rows = append(qs.rows, questionRenderRow{
					prefix:    p,
					text:      ln,
					optionIdx: i,
					selected:  selected,
				})
				if selected {
					selectedLastRow = len(qs.rows) - 1
				}
			}
		}
		if f.hasCustom() {
			i := len(f.Options)
			selected := i == fd.cursor || fd.customEditing
			box := "[ ] "
			if fd.customChecked || fd.customEditing {
				box = "[x] "
			}
			prefix := fmt.Sprintf("  %d. %s", i+1, box)
			if selected {
				prefix = fmt.Sprintf("▸ %d. %s", i+1, box)
			}
			label := "Other (type custom answer)"
			if fd.customEditing {
				label = "Other:"
			} else if strings.TrimSpace(fd.text) != "" {
				label = "Other: " + fd.text
			}
			wrapped := wrapLines(label, optW)
			for wi, ln := range wrapped {
				p := "          "
				if wi == 0 {
					p = prefix
				}
				if selected && selectedFirstRow < 0 {
					selectedFirstRow = len(qs.rows)
				}
				qs.rows = append(qs.rows, questionRenderRow{
					prefix:    p,
					text:      ln,
					optionIdx: i,
					selected:  selected && !fd.customEditing,
				})
				if selected {
					selectedLastRow = len(qs.rows) - 1
				}
			}
			if fd.customEditing {
				customInputRow = len(qs.rows)
				qs.rows = append(qs.rows, questionRenderRow{
					prefix:    "› ",
					text:      fd.text,
					optionIdx: i,
					isInput:   true,
					selected:  true,
				})
				selectedLastRow = customInputRow
			}
		}
	case QuestionText, QuestionInteger, QuestionNumber:
		selectedFirstRow = len(qs.rows)
		qs.rows = append(qs.rows, questionRenderRow{
			prefix:    "› ",
			text:      fd.text,
			optionIdx: -1,
			isInput:   true,
			selected:  true,
		})
		selectedLastRow = selectedFirstRow
	}
	if d.errMsg != "" {
		qs.rows = append(qs.rows, questionRenderRow{
			text:      "! " + d.errMsg,
			optionIdx: -1,
			isError:   true,
		})
	}

	// Calculate modal height.
	hasTabs := len(q.Fields) > 1
	tabRows := 0
	if hasTabs {
		tabRows = 1
	}
	// Layout vertically:
	// row 0: title bar
	// rows 1..len(header): wrapped prompt
	// optional tab row (if multi-field)
	// blank spacer (1 row)
	// body rows
	// blank spacer (1 row)
	// button + hint footer (2 rows: buttons row + hint row, or 1 row if tight)
	overhead := 1 + len(qs.header) + tabRows + 1 + 2
	maxH := max(screenH-2, 6)
	bodyH := min(max(len(qs.rows), 1), max(maxH-overhead, 1))
	height := min(overhead+bodyH, maxH)
	bodyH = max(height-overhead, 1)

	x := max((screenW-width)/2, 0)
	y := max((screenH-height)/2, 0)
	qs.boxX, qs.boxY, qs.boxW, qs.boxH = x, y, width, height
	qs.bodyY = y + 1 + len(qs.header) + tabRows + 1
	qs.bodyH = bodyH

	// Keep active option visible inside scroll window.
	maxScroll := max(len(qs.rows)-bodyH, 0)
	if selectedFirstRow >= 0 {
		if selectedFirstRow < d.scroll {
			d.scroll = selectedFirstRow
		}
		if selectedLastRow >= d.scroll+bodyH {
			d.scroll = selectedLastRow - bodyH + 1
		}
	}
	d.scroll = min(max(d.scroll, 0), maxScroll)

	// Build tab hit boxes if multi-field.
	if hasTabs {
		ty := y + 1 + len(qs.header)
		tx := x + 2
		limit := x + width - 2
		for i, field := range q.Fields {
			name := field.Label
			if name == "" {
				name = field.Key
			}
			if name == "" {
				name = fmt.Sprintf("Q%d", i+1)
			}
			if ui.TextWidth(name) > 18 {
				name = truncateWidth(name, 17) + "…"
			}
			mark := ""
			if d.fields[i].answered {
				mark = " ✓"
			}
			label := fmt.Sprintf(" %d. %s%s ", i+1, name, mark)
			w := ui.TextWidth(label)
			if tx+w > limit && i > 0 {
				break
			}
			qs.tabs = append(qs.tabs, questionHitTab{
				x1:     tx,
				x2:     min(tx+w, limit),
				y:      ty,
				label:  label,
				field:  i,
				active: i == d.field,
			})
			tx += w + 1
		}
	}

	// Build footer buttons.
	btnY := y + height - 2
	bx := x + 2
	addBtn := func(label string, action uint8) {
		w := ui.TextWidth(label)
		if bx+w <= x+width-1 {
			qs.buttons = append(qs.buttons, questionHitButton{
				x1:     bx,
				x2:     bx + w,
				y:      btnY,
				label:  label,
				action: action,
			})
			bx += w + 2
		}
	}
	if len(q.Fields) > 1 {
		addBtn("[Prev]", qBtnPrev)
		if d.field < len(q.Fields)-1 {
			addBtn("[Next]", qBtnNext)
		}
		addBtn("[Submit]", qBtnSubmit)
	} else if f.Kind == QuestionMulti || f.Kind == QuestionText || f.Kind == QuestionInteger || f.Kind == QuestionNumber || fd.customEditing {
		addBtn("[Submit]", qBtnSubmit)
	}
	addBtn("[Cancel]", qBtnCancel)

	// Compute cursor position for text/number or custom Other input row.
	inputRow := -1
	if f.Kind == QuestionText || f.Kind == QuestionInteger || f.Kind == QuestionNumber {
		inputRow = selectedFirstRow
	} else if customInputRow >= 0 {
		inputRow = customInputRow
	}
	if inputRow >= 0 && inputRow >= d.scroll && inputRow < d.scroll+bodyH {
		qs.hasCursor = true
		qs.cursorY = qs.bodyY + (inputRow - d.scroll)
		textW := ui.TextWidth(fd.text)
		qs.cursorX = min(x+4+textW, x+width-2)
	}
}

func questionFooterText(q *QuestionInfo, d *questionDraft, f QuestionField, fd *questionFieldDraft) string {
	if fd != nil && fd.customEditing {
		if len(q.Fields) > 1 {
			return "Type answer · Tab field · Enter next/submit · Esc back"
		}
		return "Type answer · Enter submit · Esc back"
	}
	switch f.Kind {
	case QuestionMulti:
		if len(q.Fields) > 1 {
			return "↑/↓ move · Space/1..9 toggle · Tab field · Enter next/submit · Esc cancel"
		}
		return "↑/↓ move · Space/1..9 toggle · Enter submit · Esc cancel"
	case QuestionText, QuestionInteger, QuestionNumber:
		if len(q.Fields) > 1 {
			return "Type value · Tab field · Enter next/submit · Esc cancel"
		}
		return "Type value · Enter submit · Esc cancel"
	default:
		if len(q.Fields) > 1 {
			return "↑/↓ select · 1..9/Enter pick · Tab field · Esc cancel"
		}
		return "↑/↓ select · 1..9 pick · Enter confirm · Esc cancel"
	}
}

// renderQuestions draws the interactive question/form modal over the current
// screen. Steady-state frames do not allocate.
func (c *Core) renderQuestions(g *ui.Grid, cur ui.Cursor) ui.Cursor {
	if !c.question.active {
		return cur
	}
	qs := &c.question
	if qs.dirty || qs.layoutW != g.W || qs.layoutH != g.H {
		c.rebuildQuestionLayout(g.W, g.H)
	}
	x, y, width, height := qs.boxX, qs.boxY, qs.boxW, qs.boxH
	th := &c.theme

	g.Fill(x, y, width, height, ' ', th.Status)
	g.Fill(x, y, width, 1, ' ', th.ModeSel)
	g.Text(x+1, y, x+width, qs.title, th.ModeSel)

	for i, ln := range qs.header {
		g.Text(x+2, y+1+i, x+width-1, ln, th.Text)
	}

	for _, tab := range qs.tabs {
		st := th.StatusDim
		if tab.active {
			st = th.ModeNormal
		}
		g.Text(tab.x1, tab.y, tab.x2, tab.label, st)
	}

	d := &qs.drafts[qs.selected]
	for vis := 0; vis < qs.bodyH; vis++ {
		idx := d.scroll + vis
		if idx >= len(qs.rows) {
			break
		}
		row := qs.rows[idx]
		ry := qs.bodyY + vis
		switch {
		case row.isInput:
			g.Fill(x+2, ry, max(width-4, 1), 1, ' ', th.ChatInput)
			tx := g.Text(x+2, ry, x+width-2, row.prefix, th.ChatInput)
			g.Text(tx, ry, x+width-2, row.text, th.ChatInput)
		case row.isError:
			g.Text(x+2, ry, x+width-1, row.text, th.Error)
		case row.isHeader:
			st := th.Text
			st.Attr |= ui.Bold
			g.Text(x+2, ry, x+width-1, row.text, st)
		case row.isDesc:
			g.Text(x+2, ry, x+width-1, row.text, th.StatusDim)
		case row.selected:
			st := th.Selection
			st.Attr |= ui.Reverse
			g.Fill(x+1, ry, max(width-2, 0), 1, ' ', st)
			tx := g.Text(x+2, ry, x+width-1, row.prefix, st)
			g.Text(tx, ry, x+width-1, row.text, st)
		default:
			tx := g.Text(x+2, ry, x+width-1, row.prefix, th.Text)
			g.Text(tx, ry, x+width-1, row.text, th.Text)
		}
	}

	for _, btn := range qs.buttons {
		st := th.ModeNormal
		if btn.action == qBtnCancel {
			st = th.StatusDim
		}
		g.Text(btn.x1, btn.y, btn.x2, btn.label, st)
	}
	g.Text(x+2, y+height-1, x+width-1, qs.footer, th.StatusDim)

	if qs.hasCursor {
		return ui.Cursor{X: qs.cursorX, Y: qs.cursorY, Shape: ui.CursorBar}
	}
	return ui.Cursor{Shape: ui.CursorHidden}
}

func appendWrappedText(dst []string, s string, maxW int) []string {
	for _, line := range wrapLines(s, maxW) {
		dst = append(dst, line)
	}
	return dst
}

func wrapLines(s string, maxW int) []string {
	if maxW < 1 {
		maxW = 1
	}
	rawLines := strings.Split(s, "\n")
	var out []string
	for _, raw := range rawLines {
		if raw == "" {
			out = append(out, "")
			continue
		}
		for len(raw) > 0 {
			if ui.TextWidth(raw) <= maxW {
				out = append(out, raw)
				break
			}
			// Find break point at or before maxW (prefer whitespace).
			w, breakAt, lastSpace := 0, 0, -1
			for i, r := range raw {
				rw := ui.RuneWidth(r)
				if w+rw > maxW {
					break
				}
				w += rw
				breakAt = i + utf8.RuneLen(r)
				if r == ' ' || r == '\t' {
					lastSpace = i
				}
			}
			if breakAt == 0 {
				_, size := utf8.DecodeRuneInString(raw)
				breakAt = size
			}
			if lastSpace > 0 {
				out = append(out, strings.TrimRight(raw[:lastSpace], " \t"))
				raw = strings.TrimLeft(raw[lastSpace+1:], " \t")
			} else {
				out = append(out, raw[:breakAt])
				raw = raw[breakAt:]
			}
		}
	}
	return out
}

func truncateWidth(s string, maxW int) string {
	w := 0
	for i, r := range s {
		rw := ui.RuneWidth(r)
		if w+rw > maxW {
			return s[:i]
		}
		w += rw
	}
	return s
}
