package core

import (
	"fmt"
	"strings"
	"testing"
)

func TestMouseScrollPromptSavesFreeMode(t *testing.T) {
	var content strings.Builder
	for i := range 100 {
		fmt.Fprintf(&content, "line %d\n", i)
	}
	c, _ := newCore(t, content.String())
	c.cfg.MouseScroll = ""
	c.Mouse(Mouse{X: 10, Y: 2, Action: WheelDown})
	if !c.ScrollPromptActive() || c.top != 0 {
		t.Fatal("first wheel event did not open the scroll mode prompt")
	}
	g := renderCoreGrid(c)
	if got := gridText(g); !strings.Contains(got, "Mouse Scrolling") || !strings.Contains(got, "Free:") {
		t.Fatalf("scroll prompt is not visible:\n%s", got)
	}
	c.Key("<CR>")
	if c.ScrollPromptActive() || c.cfg.MouseScroll != "free" || c.top != wheelStep {
		t.Fatalf("free choice: active=%v mode=%q top=%d", c.ScrollPromptActive(), c.cfg.MouseScroll, c.top)
	}
	if mode, ok := c.TakeScrollSave(); !ok || mode != "free" {
		t.Fatalf("TakeScrollSave = (%q, %v)", mode, ok)
	}
	top := c.top
	c.Key("j")
	if c.top != top {
		t.Fatalf("free scroll returned to cursor: top %d -> %d", c.top, top)
	}
	c.Mouse(Mouse{X: 10, Y: 2, Action: Press})
	c.Key("j")
	if c.top == top {
		t.Fatal("clicking in the text did not restore cursor following")
	}
}

func TestMouseScrollPromptCursorMode(t *testing.T) {
	var content strings.Builder
	for i := range 100 {
		fmt.Fprintf(&content, "line %d\n", i)
	}
	c, _ := newCore(t, content.String())
	c.cfg.MouseScroll = ""
	c.Mouse(Mouse{X: 10, Y: 2, Action: WheelDown})
	c.Key("<Down>")
	c.Key("<CR>")
	if c.cfg.MouseScroll != "cursor" || c.top != wheelStep {
		t.Fatalf("cursor choice: mode=%q top=%d", c.cfg.MouseScroll, c.top)
	}
	c.Key("j")
	if c.top != 0 {
		t.Fatalf("cursor mode did not return to the cursor: top=%d", c.top)
	}
}

func TestSetMouseScrollMode(t *testing.T) {
	c, _ := newCore(t, "one\ntwo\n")
	keys(c, ":set scroll=free<CR>")
	if c.cfg.MouseScroll != "free" {
		t.Fatalf("mode = %q", c.cfg.MouseScroll)
	}
	if mode, ok := c.TakeScrollSave(); !ok || mode != "free" {
		t.Fatalf("TakeScrollSave = (%q, %v)", mode, ok)
	}
}
