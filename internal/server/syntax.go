package server

import "github.com/DmitriiTrifonov/ezh/internal/core"

// collectSyntax hands one buffer version to the background parser. A full
// queue drops the request; the next edit asks again.
func (s *Session) collectSyntax(c *core.Core) {
	req, ok := c.TakeSyntaxRequest()
	if !ok {
		return
	}
	select {
	case s.syntaxReqs <- req:
	default:
	}
}

// serveSyntax parses buffers off the core goroutine and installs the spans.
func (s *Session) serveSyntax() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case req := <-s.syntaxReqs:
			if req.Doc == nil {
				continue
			}
			lines, ok := req.Doc.Rebuild(req.Text)
			if !ok {
				continue
			}
			if !s.run(func(c *core.Core) {
				c.SetSyntaxSpans(req.Path, req.Version, lines)
			}) {
				return
			}
		}
	}
}
