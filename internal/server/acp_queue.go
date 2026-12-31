package server

import (
	"fmt"
	"strings"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/core"
)

// acpSteerStopTimeout bounds how long /steer waits for a cancelled turn to
// stop before giving up on an immediate dispatch. The steering message then
// stays at the front of the pipeline and goes out when the turn ends.
const acpSteerStopTimeout = 5 * time.Second

// handleChatPrompt routes one chat submission: /steer, /followup and /queue
// are queue commands; everything else runs as a prompt, or joins the
// follow-up queue while the agent is busy.
func (a *acpAgent) handleChatPrompt(text string) {
	if kind, body, ok := parseQueueCommand(text); ok {
		if kind == "steer" {
			go a.queueCommand(kind, body)
		} else {
			a.queueCommand(kind, body)
		}
		return
	}
	if isChatQueueControlCommand(text) {
		a.handleQueueControlCommand(text)
		return
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	busy := a.busy
	a.mu.Unlock()
	if !busy {
		go a.prompt(text)
		return
	}
	a.enqueueFollowUp(text)
}

// isChatQueueControlCommand reports whether text is a /queue command such as
// "/queue clear".
func isChatQueueControlCommand(text string) bool {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "/") {
		return false
	}
	name := trimmed[1:]
	if idx := strings.IndexAny(name, " \t\n"); idx >= 0 {
		name = name[:idx]
	}
	return strings.EqualFold(name, "queue")
}

// queueCommand runs /steer and /followup.
func (a *acpAgent) queueCommand(kind, body string) {
	if body == "" {
		label := "steer"
		if kind == "follow_up" {
			label = "followup"
		}
		a.line("usage: /" + label + " <message>")
		return
	}
	a.mu.Lock()
	closed := a.closed
	a.mu.Unlock()
	if closed {
		return
	}
	if kind == "steer" {
		a.steer(body)
		return
	}
	a.enqueueFollowUp(body)
}

// handleQueueControlCommand runs /queue clear, which drops the queued
// follow-ups without touching the active turn.
func (a *acpAgent) handleQueueControlCommand(text string) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "/"))
	sub := ""
	if idx := strings.IndexAny(trimmed, " \t\n"); idx >= 0 {
		sub = strings.TrimSpace(trimmed[idx+1:])
	}
	if !strings.EqualFold(sub, "clear") {
		a.line("usage: /queue clear")
		return
	}
	a.mu.Lock()
	n := len(a.queue)
	hadSteer := a.steerPending != ""
	a.queue = nil
	a.steerPending = ""
	a.mu.Unlock()
	if n == 0 && !hadSteer {
		a.line("queue: empty")
		return
	}
	switch {
	case n > 0 && hadSteer:
		a.line(fmt.Sprintf("queue: cleared %d message(s) and pending steer", n))
	case hadSteer:
		a.line("queue: cleared pending steer")
	default:
		a.line(fmt.Sprintf("queue: cleared %d message(s)", n))
	}
	a.syncQueue()
}

// enqueueFollowUp appends one message to the follow-up queue, echoes it as
// queued, and drains in case the agent went idle meanwhile.
func (a *acpAgent) enqueueFollowUp(text string) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.queue = append(a.queue, text)
	a.lines = append(a.lines, "you (queued): "+text)
	blank := a.replyNewline || strings.HasPrefix(strings.TrimSpace(text), "/")
	if blank {
		a.lines = append(a.lines, "")
	}
	a.mu.Unlock()
	id := a.id
	a.s.run(func(c *core.Core) {
		c.ChatLine(id, "you (queued): "+text)
		if blank {
			c.ChatLine(id, "")
		}
	})
	a.s.invalidateClients()
	a.syncQueue()
	a.drain()
}

// steer cancels the active turn and sends body as the next prompt, ahead of
// the queued follow-ups. The turn tail dispatches the steering message when
// the cancelled turn returns; if the agent ignores the cancel, the message
// waits at the front of the pipeline instead of racing a second prompt.
func (a *acpAgent) steer(body string) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	busy := a.busy
	a.steerPending = body
	a.mu.Unlock()
	a.line("you (steer): " + body)
	if !busy {
		a.drain()
		return
	}
	a.cli.Cancel()
	a.s.cancelApprovals(a.id)
	a.s.cancelQuestions(a.id)
	deadline := time.Now().Add(acpSteerStopTimeout)
	for {
		a.mu.Lock()
		// The turn tail clears steerPending when it picks the message up;
		// busy alone cannot signal that, because queued continuations keep
		// the turn slot claimed.
		sent := a.steerPending == "" || a.closed
		a.mu.Unlock()
		if sent {
			return
		}
		if time.Now().After(deadline) {
			a.line("steer: turn did not stop in time; message will send when it ends")
			return
		}
		if a.s.ctx != nil && a.s.ctx.Err() != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// popNextLocked returns the next message to send: a steer message jumps
// ahead of everything, then a pending question answer, then the follow-up
// queue in FIFO order. skipEcho reports whether the message was already
// echoed to the transcript when it was captured.
func (a *acpAgent) popNextLocked() (text string, skipEcho bool) {
	if a.steerPending != "" {
		text, a.steerPending = a.steerPending, ""
		return text, true
	}
	if a.pendingFollowUp != "" {
		text, a.pendingFollowUp = a.pendingFollowUp, ""
		return text, false
	}
	if len(a.queue) > 0 {
		text, a.queue = a.queue[0], a.queue[1:]
		return text, true
	}
	return "", false
}

// drain starts the next pending message when the agent is idle, claiming the
// turn under the lock so a concurrent submission cannot race it.
func (a *acpAgent) drain() {
	a.mu.Lock()
	if a.closed || a.busy {
		a.mu.Unlock()
		return
	}
	next, skipEcho := a.popNextLocked()
	if next == "" {
		a.mu.Unlock()
		return
	}
	a.busy = true
	a.mu.Unlock()
	a.syncQueue()
	go a.runPrompt(next, false, skipEcho, true)
}

// syncQueue pushes the follow-up queue length into the chat status line.
func (a *acpAgent) syncQueue() {
	a.mu.Lock()
	n := len(a.queue)
	a.mu.Unlock()
	id := a.id
	a.s.run(func(c *core.Core) { c.SetChatQueued(id, n) })
	a.s.invalidateClients()
}
