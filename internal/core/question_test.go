package core

import (
	"reflect"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func TestQuestionSingleArrowAndEnter(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.SetQuestions([]QuestionInfo{{
		ID:       "q1",
		Agent:    "agy-acp-1",
		Question: "Which database?",
		Options:  []string{"sqlite", "postgres", "mysql"},
	}})
	c.Key("j")
	c.Key("<CR>")
	res, ok := c.TakeQuestionAnswer()
	if !ok {
		t.Fatal("expected question answer")
	}
	if res.ID != "q1" || res.Answer != "postgres" || res.Index != 1 || res.Cancelled {
		t.Fatalf("res = %+v", res)
	}
	if len(c.Questions()) != 0 {
		t.Fatalf("remaining questions = %+v", c.Questions())
	}
}

func TestQuestionSingleMouseClick(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.Resize(90, 20)
	c.SetQuestions([]QuestionInfo{{
		ID:       "q1",
		Agent:    "agy-acp-1",
		Question: "Choose storage",
		Fields: []QuestionField{{
			Key:      "storage",
			Kind:     QuestionSingle,
			Required: true,
			Options: []QuestionOption{
				{Value: "mem", Label: "In memory"},
				{Value: "disk", Label: "On disk"},
			},
		}},
	}})
	var g ui.Grid
	c.Render(&g)

	// Find the rendered row for option 1 ("On disk") and click it.
	rowY := -1
	for i, r := range c.question.rows {
		if r.optionIdx == 1 {
			rowY = c.question.bodyY + i
			break
		}
	}
	if rowY < 0 {
		t.Fatalf("option 1 row not found in layout: %+v", c.question.rows)
	}
	c.Mouse(Mouse{X: c.question.boxX + 4, Y: rowY, Action: Press})
	res, ok := c.TakeQuestionAnswer()
	if !ok || res.Answer != "disk" || res.Index != 1 || res.Cancelled {
		t.Fatalf("mouse click res = %+v, ok=%v", res, ok)
	}
}

func TestQuestionMultiSelectAndValidation(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.Resize(90, 20)
	c.SetQuestions([]QuestionInfo{{
		ID:       "q2",
		Agent:    "agy-acp-1",
		Question: "Enable features",
		Fields: []QuestionField{{
			Key:         "features",
			Label:       "Features",
			Kind:        QuestionMulti,
			Required:    true,
			MinItems:    2,
			HasMinItems: true,
			Options: []QuestionOption{
				{Value: "lint", Label: "Linter"},
				{Value: "test", Label: "Tests"},
				{Value: "docs", Label: "Docs"},
			},
		}},
	}})

	// Toggle only one item and try to submit -> must fail validation.
	c.Key(" ")
	c.Key("<CR>")
	if _, ok := c.TakeQuestionAnswer(); ok {
		t.Fatal("submitted with fewer than MinItems")
	}
	if !strings.Contains(c.question.drafts[0].errMsg, "at least 2") {
		t.Fatalf("errMsg = %q", c.question.drafts[0].errMsg)
	}

	// Toggle 3rd item with digit key and submit.
	c.Key("3")
	c.Key("<CR>")
	res, ok := c.TakeQuestionAnswer()
	if !ok || res.Cancelled {
		t.Fatalf("expected multi-select answer, ok=%v res=%+v", ok, res)
	}
	want := []string{"lint", "docs"}
	if len(res.Fields) != 1 || !reflect.DeepEqual(res.Fields[0].Values, want) {
		t.Fatalf("multi values = %+v, want %v", res.Fields, want)
	}
}

func TestQuestionMultiFieldFormAndPaste(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.Resize(100, 24)
	c.SetQuestions([]QuestionInfo{{
		ID:       "form1",
		Agent:    "agy-acp-1",
		Question: "Configure commit memory",
		Fields: []QuestionField{
			{
				Key:      "scope",
				Label:    "Scope",
				Kind:     QuestionSingle,
				Required: true,
				Options: []QuestionOption{
					{Value: "session", Label: "Session only"},
					{Value: "disk", Label: "Persist on disk"},
				},
			},
			{
				Key:      "confirm",
				Label:    "Auto prefill",
				Kind:     QuestionBool,
				Required: true,
				Default:  "false",
			},
			{
				Key:      "limit",
				Label:    "History limit",
				Kind:     QuestionInteger,
				Required: true,
			},
			{
				Key:      "note",
				Label:    "Note",
				Kind:     QuestionText,
				Required: false,
			},
		},
	}})

	// Q1: pick option 2 ("disk") -> advances to Q2.
	c.Key("2")
	if c.question.drafts[0].field != 1 {
		t.Fatalf("field after Q1 = %d, want 1", c.question.drafts[0].field)
	}
	// Q2: press 'y' -> selects true and advances to Q3.
	c.Key("y")
	if c.question.drafts[0].field != 2 {
		t.Fatalf("field after Q2 = %d, want 2", c.question.drafts[0].field)
	}
	// Q3: enter invalid integer first -> stays on Q3 with error.
	c.Key("a")
	c.Key("<CR>")
	if c.question.drafts[0].field != 2 || c.question.drafts[0].errMsg == "" {
		t.Fatalf("expected integer validation error, field=%d err=%q", c.question.drafts[0].field, c.question.drafts[0].errMsg)
	}
	c.Key("<BS>")
	c.Key("1")
	c.Key("0")
	c.Key("<CR>")
	if c.question.drafts[0].field != 3 {
		t.Fatalf("field after Q3 = %d, want 3", c.question.drafts[0].field)
	}
	// Q4: paste text and submit.
	c.PasteText("remember last")
	c.Key("<CR>")

	res, ok := c.TakeQuestionAnswer()
	if !ok || res.Cancelled {
		t.Fatalf("expected form submit, ok=%v res=%+v", ok, res)
	}
	if len(res.Fields) != 4 {
		t.Fatalf("fields = %+v", res.Fields)
	}
	if res.Fields[0].Value != "disk" || !res.Fields[1].Bool || res.Fields[2].Value != "10" || res.Fields[3].Value != "remember last" {
		t.Fatalf("unexpected form answers: %+v", res.Fields)
	}
}

func TestQuestionPreservesDraftOnQueueUpdateAndDetach(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	q1 := QuestionInfo{
		ID:       "q1",
		Agent:    "a1",
		Question: "First",
		Fields: []QuestionField{{
			Key:      "name",
			Label:    "Name",
			Kind:     QuestionText,
			Required: true,
		}},
	}
	q2 := QuestionInfo{
		ID:       "q2",
		Agent:    "a2",
		Question: "Second",
		Options:  []string{"one", "two"},
	}
	c.SetQuestions([]QuestionInfo{q1})
	c.Key("h")
	c.Key("i")

	// A second question arrives while the user is typing in q1.
	c.SetQuestions([]QuestionInfo{q1, q2})
	if c.question.drafts[0].fields[0].text != "hi" {
		t.Fatalf("draft text lost: %q", c.question.drafts[0].fields[0].text)
	}

	// Ctrl-q d detaches without cancelling.
	c.Key("<C-q>")
	c.Key("d")
	if !c.Detach() {
		t.Fatal("expected detach")
	}
	if _, ok := c.TakeQuestionAnswer(); ok {
		t.Fatal("detach must not cancel question")
	}
}

func TestRenderQuestionsDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "func main() {}\n")
	c.Resize(90, 24)
	c.SetQuestions([]QuestionInfo{{
		ID:       "q1",
		Agent:    "agy-acp-1",
		Question: "Pick a deployment strategy",
		Fields: []QuestionField{
			{
				Key:      "strategy",
				Label:    "Strategy",
				Kind:     QuestionSingle,
				Required: true,
				Options: []QuestionOption{
					{Value: "rolling", Label: "Rolling update", Description: "Zero downtime"},
					{Value: "recreate", Label: "Recreate", Description: "Faster cutover"},
				},
			},
			{
				Key:   "note",
				Label: "Notes",
				Kind:  QuestionText,
			},
		},
	}})
	var g ui.Grid
	c.Render(&g) // warm up layout cache
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("renderQuestions allocated %v times per frame", n)
	}

	// Also verify zero allocations while typing a custom "Other" answer.
	c.SetQuestions([]QuestionInfo{{
		ID:       "q2",
		Agent:    "agy-acp-1",
		Question: "Choose db",
		Options:  []string{"sqlite", "postgres"},
	}})
	c.Key("3")
	c.Key("d")
	c.Key("b")
	c.Render(&g) // warm up layout cache
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("renderQuestions (custom input) allocated %v times per frame", n)
	}
}

func TestQuestionSingleCustomAnswer(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.Resize(90, 20)
	c.SetQuestions([]QuestionInfo{{
		ID:       "q1",
		Agent:    "agy-acp-1",
		Question: "Which database?",
		Options:  []string{"sqlite", "postgres"},
	}})

	// Pressing digit 3 selects "Other" and opens the custom input without submitting.
	c.Key("3")
	if _, ok := c.TakeQuestionAnswer(); ok {
		t.Fatal("selecting Other must open input instead of submitting empty")
	}
	if !c.question.drafts[0].fields[0].customEditing {
		t.Fatal("expected customEditing to be active")
	}

	// Submitting empty text shows an error and keeps editing open.
	c.Key("<CR>")
	if _, ok := c.TakeQuestionAnswer(); ok {
		t.Fatal("submitted empty custom answer")
	}
	if !strings.Contains(c.question.drafts[0].errMsg, "custom answer") {
		t.Fatalf("errMsg = %q", c.question.drafts[0].errMsg)
	}

	// Esc exits custom input back to options; second Esc cancels the modal.
	c.Key("<Esc>")
	if c.question.drafts[0].fields[0].customEditing {
		t.Fatal("Esc should leave customEditing")
	}
	if _, ok := c.TakeQuestionAnswer(); ok {
		t.Fatal("first Esc while editing should not cancel modal")
	}

	// Click "Other" row with mouse, type text (including j/k/digits), and click [Submit].
	var g ui.Grid
	c.Render(&g)
	otherY := -1
	for i, r := range c.question.rows {
		if r.optionIdx == 2 {
			otherY = c.question.bodyY + i
			break
		}
	}
	if otherY < 0 {
		t.Fatalf("Other row not found: %+v", c.question.rows)
	}
	c.Mouse(Mouse{X: c.question.boxX + 4, Y: otherY, Action: Press})
	for _, r := range "duckdb 1j" {
		c.Key(string(r))
	}
	c.Key("<BS>") // remove trailing j
	c.Render(&g)
	if !c.question.hasCursor {
		t.Fatal("expected bar cursor in custom input")
	}
	var submitBtn *questionHitButton
	for i := range c.question.buttons {
		if c.question.buttons[i].action == qBtnSubmit {
			submitBtn = &c.question.buttons[i]
			break
		}
	}
	if submitBtn == nil {
		t.Fatalf("[Submit] button missing while editing custom answer: %+v", c.question.buttons)
	}
	c.Mouse(Mouse{X: submitBtn.x1 + 1, Y: submitBtn.y, Action: Press})

	res, ok := c.TakeQuestionAnswer()
	if !ok || res.Cancelled {
		t.Fatalf("expected custom answer, ok=%v res=%+v", ok, res)
	}
	if res.Answer != "duckdb 1" || res.Index != -1 || !res.Custom {
		t.Fatalf("res = %+v, want Answer=%q Index=-1 Custom=true", res, "duckdb 1")
	}
}

func TestQuestionMultiCustomAnswer(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.Resize(90, 20)
	c.SetQuestions([]QuestionInfo{{
		ID:       "q2",
		Agent:    "agy-acp-1",
		Question: "Enable checks",
		Fields: []QuestionField{{
			Key:         "checks",
			Kind:        QuestionMulti,
			Required:    true,
			AllowCustom: true,
			Options: []QuestionOption{
				{Value: "vet", Label: "Go vet"},
				{Value: "test", Label: "Go test"},
			},
		}},
	}})

	// Check option 1, then press 3 to add custom text and press Enter to submit.
	c.Key("1")
	c.Key("3")
	c.PasteText("race")
	c.Key("<CR>")

	res, ok := c.TakeQuestionAnswer()
	if !ok || res.Cancelled {
		t.Fatalf("expected multi custom answer, ok=%v res=%+v", ok, res)
	}
	want := []string{"vet", "race"}
	if len(res.Fields) != 1 || !reflect.DeepEqual(res.Fields[0].Values, want) || !res.Fields[0].Custom {
		t.Fatalf("fields = %+v, want values=%v custom=true", res.Fields, want)
	}
}
