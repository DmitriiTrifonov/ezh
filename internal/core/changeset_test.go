package core

import (
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/buffer"
)

// agentEdit applies text on behalf of an agent and records a proposed
// changeset, the way the server does for a propose-mode MCP agent.
func agentEdit(t *testing.T, c *Core, path, agent, text string) {
	t.Helper()
	base, version := c.BufferText()
	if _, err := c.EditAt(version, 0, len(base), text, buffer.Author(3)); err != nil {
		t.Fatal(err)
	}
	info := c.BufferInfo()
	c.NoteAgentEdit(agent, path, base, version, info.Version)
}

func TestChangesetAcceptHunks(t *testing.T) {
	c, path := newCore(t, "a\nb\nc\n")
	agentEdit(t, c, path, "kimi", "a\nB\nc\nd\n")
	if !c.ChangesetPending("kimi") {
		t.Fatal("changeset was not recorded")
	}
	if _, err := c.OpenChangeset("kimi"); err != nil {
		t.Fatal(err)
	}
	if id, active := c.ActiveReview(); !active || id != "changeset:kimi" {
		t.Fatalf("review id %q active=%v", id, active)
	}
	if got := len(c.review.hunks); got != 2 {
		t.Fatalf("hunks = %d, want 2", got)
	}
	c.ReviewKey("y")
	if !c.ChangesetPending("kimi") {
		t.Fatal("changeset resolved before the second hunk was accepted")
	}
	if got := text(c); got != "a\nB\nc\nd\n" {
		t.Fatalf("accept changed the buffer: %q", got)
	}
	c.ReviewKey("y")
	if _, ok := c.ActiveReview(); ok {
		t.Fatal("review is still open after accepting every hunk")
	}
	if c.ChangesetPending("kimi") {
		t.Fatal("changeset is still pending")
	}
	if agentName, resolvedPath, ok := c.TakeChangesetResolved(); !ok || agentName != "kimi" || resolvedPath != path {
		t.Fatalf("resolved = %q %q %v", agentName, resolvedPath, ok)
	}
}

func TestChangesetRejectHunk(t *testing.T) {
	c, path := newCore(t, "a\nb\nc\n")
	agentEdit(t, c, path, "kimi", "a\nB\nc\nD\n")
	if _, err := c.OpenChangeset("kimi"); err != nil {
		t.Fatal(err)
	}
	c.ReviewKey("n")
	if got := text(c); got != "a\nb\nc\nD\n" {
		t.Fatalf("one reject should restore only the selected hunk, got %q", got)
	}
	if !c.ChangesetPending("kimi") {
		t.Fatal("changeset resolved after one of two hunks")
	}
	c.ReviewKey("n")
	if got := text(c); got != "a\nb\nc\n" {
		t.Fatalf("reverting all hunks: %q", got)
	}
	if _, ok := c.ActiveReview(); ok {
		t.Fatal("review is still open after reverting every hunk")
	}
}

func TestChangesetRejectAllAndClose(t *testing.T) {
	c, path := newCore(t, "a\nb\n")
	agentEdit(t, c, path, "mcp", "x\ny\n")
	if _, err := c.OpenChangeset(""); err != nil {
		t.Fatal(err)
	}
	c.ReviewKey("N")
	if got := text(c); got != "a\nb\n" {
		t.Fatalf("revert all: %q", got)
	}
	if c.ChangesetPending("mcp") {
		t.Fatal("changeset survived revert all")
	}

	agentEdit(t, c, path, "mcp", "a\nB\n")
	if _, err := c.OpenChangeset("mcp"); err != nil {
		t.Fatal(err)
	}
	c.ReviewKey("q")
	if got := text(c); got != "a\nB\n" {
		t.Fatalf("closing without a decision changed the buffer: %q", got)
	}
	if !c.ChangesetPending("mcp") {
		t.Fatal("closing the review discarded the changeset")
	}
}

func TestChangesetRejectStale(t *testing.T) {
	c, path := newCore(t, "a\n")
	agentEdit(t, c, path, "kimi", "b\n")
	if _, err := c.OpenChangeset("kimi"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.EditAt(c.versionOf(path), 0, 1, "Z", AuthorUser); err != nil {
		t.Fatal(err)
	}
	c.ReviewKey("n")
	if !strings.Contains(c.review.status, "changed while the review was open") {
		t.Fatalf("stale reject status: %q", c.review.status)
	}
	if got := text(c); got != "Z\n" {
		t.Fatalf("stale reject changed the buffer to %q", got)
	}
}
