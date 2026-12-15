package core

import (
	"path/filepath"
	"strings"
	"unicode/utf8"
	"unsafe"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func (c *Core) isMarkdown() bool {
	switch filepath.Ext(c.doc.Name) {
	case ".md", ".MD", ".markdown", ".MARKDOWN", ".mdown", ".mkd":
		return true
	}
	return false
}

func (c *Core) toggleMarkdownPreview() {
	if !c.isMarkdown() {
		c.fail("Markdown preview is available only for .md files")
		return
	}
	c.markdownPreview = !c.markdownPreview
	c.markdownTop = 0
	c.leader = false
	c.km.Feed("<Esc>")
}

func (c *Core) markdownPreviewKey(k string) {
	if c.leader {
		c.leader = false
		c.leaderKey(k)
		return
	}
	switch k {
	case " ", "<Space>":
		c.leader = true
		c.info("leader: m Markdown source")
	case "<Esc>", "q":
		c.toggleMarkdownPreview()
	case "<Up>", "k":
		c.markdownTop = max(c.markdownTop-1, 0)
	case "<Down>", "j":
		c.markdownTop++
	case "<PgUp>", "<C-u>":
		c.markdownTop = max(c.markdownTop-c.textRows(), 0)
	case "<PgDn>", "<C-d>", "<C-f>":
		c.markdownTop += c.textRows()
	case ":":
		c.inCmd, c.cmd = true, c.cmd[:0]
	case "<C-q>":
		c.detachPrefix = true
		c.info("detach: Ctrl-q d (the session keeps running)")
	default:
		if c.detachPrefix {
			c.detachPrefix = false
			if k == "d" || k == "D" || k == "в" || k == "В" {
				c.detach = true
			}
		}
	}
}

func (c *Core) renderMarkdownPreview(g *ui.Grid, y0, rows int) {
	g.Fill(0, y0, g.W, rows, ' ', c.theme.Text)
	s := c.text()
	c.markdownTop = min(max(c.markdownTop, 0), max(edit.LastLine(s)-rows+1, 0))
	code := false
	for line := 0; line < c.markdownTop; line++ {
		text := c.markdownLine(s, line)
		trimmed := strings.TrimSpace(text)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			code = !code
		}
	}
	for line, y := c.markdownTop, y0; line <= edit.LastLine(s) && y < y0+rows; line, y = line+1, y+1 {
		text := c.markdownLine(s, line)
		trimmed := strings.TrimSpace(text)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			code = !code
			continue
		}
		x, base := 1, c.theme.Text
		if code {
			base = c.theme.ChatCode
		} else if trimmed == "" {
			continue
		} else if level := markdownHeadingLevel(text); level > 0 {
			text = strings.TrimSpace(text[level:])
			base = c.theme.ChatHeading
			base.Attr |= ui.Bold
			x += max(3-level, 0)
		} else if strings.HasPrefix(trimmed, ">") {
			text = strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
			g.Text(x, y, g.W, "│ ", c.theme.StatusDim)
			x += 2
			base = c.theme.StatusDim
		} else if markdownHorizontalRule(trimmed) {
			for ; x < g.W-1; x++ {
				g.Set(x, y, '─', c.theme.StatusDim)
			}
			continue
		} else if strings.HasPrefix(trimmed, "- [ ] ") || strings.HasPrefix(trimmed, "- [x] ") || strings.HasPrefix(trimmed, "- [X] ") {
			mark := "☐"
			if trimmed[2] != ' ' {
				mark = "☑"
			}
			g.Text(x, y, g.W, mark, c.theme.ChatPlan)
			x += 2
			text = trimmed[6:]
		} else if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ") {
			g.Text(x, y, g.W, "•", c.theme.ChatHeading)
			x += 2
			text = trimmed[2:]
		}
		c.drawMarkdownInline(g, x, y, text, base)
	}
}

func (c *Core) markdownLine(s edit.Text, line int) string {
	c.loadLine(s, line)
	return unsafe.String(unsafe.SliceData(c.line), len(c.line))
}

func markdownHeadingLevel(s string) int {
	level := 0
	for level < len(s) && level < 6 && s[level] == '#' {
		level++
	}
	if level > 0 && level < len(s) && s[level] == ' ' {
		return level
	}
	return 0
}

func markdownHorizontalRule(s string) bool {
	if len(s) < 3 {
		return false
	}
	for i := range s {
		if s[i] != '-' && s[i] != '*' && s[i] != '_' && s[i] != ' ' {
			return false
		}
	}
	return true
}

func (c *Core) drawMarkdownInline(g *ui.Grid, x, y int, text string, base ui.Style) {
	code, bold, italic := false, false, false
	for i := 0; i < len(text) && x < g.W; {
		size := 1
		switch {
		case text[i] == '`':
			code = !code
		case strings.HasPrefix(text[i:], "**") || strings.HasPrefix(text[i:], "__"):
			bold = !bold
			size = 2
		case text[i] == '*' || text[i] == '_':
			italic = !italic
		default:
			style := base
			if code {
				style = c.theme.ChatCode
			}
			if bold {
				style.Attr |= ui.Bold
			}
			if italic {
				style.Attr |= ui.Italic
			}
			_, size = utf8.DecodeRuneInString(text[i:])
			x = g.Text(x, y, g.W, text[i:i+size], style)
		}
		i += size
	}
}
