package server

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

func TestACPModelAndEffortDirectAndUsage(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	t.Setenv("EZH_TEST_ACP_CONFIG", "1")

	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 140, 26, "")

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "model: Gemini Neon")
	a := s.acpAgent(info.ID)

	sendKeys := func(text string) {
		for _, r := range text {
			notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: string(r)})
		}
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
	}

	// /usage reports current model and effort.
	sendKeys("/usage")
	waitForFrame(t, frames, "usage: idle")
	a.mu.Lock()
	tr1 := strings.Join(a.lines, "\n")
	a.mu.Unlock()
	if !strings.Contains(tr1, "model: Gemini Neon (effort: High)") {
		t.Fatalf("/usage transcript missing initial model/effort:\n%s", tr1)
	}

	// Direct /effort change via display name ("extra" -> xhigh).
	sendKeys("/effort extra")
	waitForFrame(t, frames, "effort: Extra")

	// Direct /model change via unique substring ("carbon" -> gemini-4-carbon),
	// which also drops xhigh and clamps effort back to High.
	sendKeys("/model carbon")
	waitForFrame(t, frames, "model: Gemini Carbon")

	// Now "extra" is no longer valid for Carbon.
	sendKeys("/effort extra")
	waitForFrame(t, frames, `effort: unknown "extra"`)

	// Switch effort to low.
	sendKeys("/effort low")
	waitForFrame(t, frames, "effort: Low")

	// Verify /usage reflects updated model and effort.
	sendKeys("/usage")
	waitForFrame(t, frames, "Gemini Carbon (effort: Low)")

	a.mu.Lock()
	tr2 := strings.Join(a.lines, "\n")
	model, effort := a.currentModelEffortLocked()
	a.mu.Unlock()
	if !strings.Contains(tr2, "model: Gemini Carbon (effort: Low)") {
		t.Fatalf("/usage transcript missing updated model/effort:\n%s", tr2)
	}
	if model != "Gemini Carbon" || effort != "Low" {
		t.Fatalf("final model/effort = (%q, %q), want (Gemini Carbon, Low)", model, effort)
	}

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: info.ID})
}

func TestACPModelAndEffortInteractivePicker(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	t.Setenv("EZH_TEST_ACP_CONFIG", "1")

	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 140, 26, "")

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "model: Gemini Neon")
	a := s.acpAgent(info.ID)

	sendKeys := func(text string) {
		for _, r := range text {
			notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: string(r)})
		}
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
	}

	// /model without arguments opens interactive selector.
	sendKeys("/model")
	waitForQuestions(t, s, 1)
	waitForFrame(t, frames, "Select model")
	// Pick option 3 (Claude Opus 5.5) and confirm.
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "3"})
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
	waitForQuestions(t, s, 0)
	waitForFrame(t, frames, "model: Claude Opus 5.5")

	// /effort without arguments opens selector; Esc cancels cleanly.
	sendKeys("/effort")
	waitForQuestions(t, s, 1)
	waitForFrame(t, frames, "Select reasoning effort")
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<Esc>"})
	waitForQuestions(t, s, 0)

	// Wait until busy clears after cancellation.
	deadline := time.Now().Add(2 * time.Second)
	for {
		a.mu.Lock()
		busy := a.busy
		a.mu.Unlock()
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("agent stayed busy after cancelling /effort picker")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Ambiguous query opens filtered picker.
	sendKeys("/model gemini")
	waitForQuestions(t, s, 1)
	waitForFrame(t, frames, `Select model matching "gemini"`)
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "2"})
	notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
	waitForQuestions(t, s, 0)
	waitForFrame(t, frames, "model: Gemini Carbon")

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: info.ID})
}

func TestACPModelLegacySetModelFallback(t *testing.T) {
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	t.Setenv("EZH_TEST_ACP_LEGACY_MODELS", "1")

	_, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()

	info, err := s.startACPAgent([]string{os.Args[0], "-test.run=TestACPServerHelperProcess"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	a := s.acpAgent(info.ID)

	a.prompt("/model pro")
	a.prompt("/effort high")

	a.mu.Lock()
	transcript := strings.Join(a.lines, "\n")
	model, effort := a.currentModelEffortLocked()
	a.mu.Unlock()

	if model != "Legacy Pro" || effort != "" {
		t.Fatalf("legacy model/effort = (%q, %q), want (Legacy Pro, \"\")", model, effort)
	}
	if !strings.Contains(transcript, "model: Legacy Pro") {
		t.Fatalf("missing switched legacy model in transcript:\n%s", transcript)
	}
	if !strings.Contains(transcript, "effort: not supported by this agent or model") {
		t.Fatalf("missing unsupported effort notice in transcript:\n%s", transcript)
	}
}
