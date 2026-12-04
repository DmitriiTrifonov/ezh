package core

import "github.com/DmitriiTrifonov/ezh/internal/edit"

// Position is a 0-based line and UTF-8 byte column.
type Position struct {
	Line      int
	Character int
}

// Selection is the primary selection in the active editor.
type Selection struct {
	Text     string
	FilePath string
	Start    Position
	End      Position
	IsEmpty  bool
}

// Selection returns the current selection with an exclusive end offset. A
// collapsed cursor has empty text and equal start and end positions.
func (c *Core) Selection() Selection {
	s := c.text()
	sels := c.doc.ed.Sels()
	r := sels[len(sels)-1]
	start, end := r.Lo(), r.Hi()
	if !r.Collapsed() {
		end = edit.Next(s, end)
	}
	sl, sc, _ := s.Position(start)
	el, ec, _ := s.Position(end)
	return Selection{
		Text:     string(s.Slice(start, end)),
		FilePath: c.doc.Path,
		Start:    Position{Line: sl, Character: sc},
		End:      Position{Line: el, Character: ec},
		IsEmpty:  start == end,
	}
}
