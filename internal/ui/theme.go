package ui

// CursorShape is how the terminal cursor is drawn.
type CursorShape uint8

const (
	CursorHidden CursorShape = iota
	CursorBlock
	CursorBar
)

// Cursor is where the terminal cursor goes after a frame.
type Cursor struct {
	X, Y  int
	Shape CursorShape
}

// Theme is the set of styles the core paints with. Text uses the terminal's
// own colors so ezh fits light and dark terminals; accents use the 256-color
// palette, which every terminal ezh targets supports.
type Theme struct {
	Text, Gutter, GutterCur, Tilde                Style
	Selection, Cursor                             Style
	Status, StatusDim                             Style
	ModeNormal, ModeInsert, ModeSel               Style
	Message, Error                                Style
	DiagnosticError, DiagnosticWarn               Style
	DiagnosticInfo, DiagnosticHint                Style
	GitAdded, GitModified, GitDeleted, GitIgnored Style
	// Agent* mark the lines an agent changed relative to its baseline, in a
	// dedicated gutter column so they stay distinct from git signs.
	AgentAdded, AgentModified, AgentDeleted Style
	// Test* paint the IDEA-style gutter play buttons and test output status.
	TestRun, TestPass, TestFail, TestRunning Style
	ChatUser, ChatAgent, ChatThought         Style
	ChatTool, ChatPlan, ChatSystem           Style
	ChatHeading, ChatCode                    Style
	ChatInput                                Style
	// Syntax is indexed by syntax.Kind.
	Syntax [8]Style
}

// DefaultTheme returns the built-in theme.
func DefaultTheme() Theme {
	t := Theme{
		Gutter:          Style{Fg: Palette(240)},
		GutterCur:       Style{Fg: Palette(250), Attr: Bold},
		Tilde:           Style{Fg: Palette(238)},
		Selection:       Style{Bg: Palette(238)},
		Cursor:          Style{Attr: Reverse},
		Status:          Style{Fg: Palette(252), Bg: Palette(236)},
		StatusDim:       Style{Fg: Palette(245), Bg: Palette(236)},
		ModeNormal:      Style{Fg: Palette(235), Bg: Palette(110), Attr: Bold},
		ModeInsert:      Style{Fg: Palette(235), Bg: Palette(107), Attr: Bold},
		ModeSel:         Style{Fg: Palette(235), Bg: Palette(173), Attr: Bold},
		Error:           Style{Fg: Palette(167), Attr: Bold},
		DiagnosticError: Style{Fg: Palette(167), Attr: Underline},
		DiagnosticWarn:  Style{Fg: Palette(173), Attr: Underline},
		DiagnosticInfo:  Style{Fg: Palette(110), Attr: Underline},
		DiagnosticHint:  Style{Fg: Palette(245), Attr: Underline},
		GitAdded:        Style{Fg: Palette(107)},
		GitModified:     Style{Fg: Palette(173)},
		GitDeleted:      Style{Fg: Palette(167)},
		GitIgnored:      Style{Fg: Palette(240)},
		AgentAdded:      Style{Fg: Palette(171)},
		AgentModified:   Style{Fg: Palette(140)},
		AgentDeleted:    Style{Fg: Palette(132)},
		TestRun:         Style{Fg: Palette(114)},
		TestPass:        Style{Fg: Palette(114), Attr: Bold},
		TestFail:        Style{Fg: Palette(167), Attr: Bold},
		TestRunning:     Style{Fg: Palette(179), Attr: Bold},
		ChatUser:        Style{Fg: Palette(110), Attr: Bold},
		ChatAgent:       Style{Fg: Palette(114)},
		ChatThought:     Style{Fg: Palette(244), Attr: Italic},
		ChatTool:        Style{Fg: Palette(180)},
		ChatPlan:        Style{Fg: Palette(140)},
		ChatSystem:      Style{Fg: Palette(245), Attr: Dim},
		ChatHeading:     Style{Fg: Palette(140), Attr: Bold},
		ChatCode:        Style{Fg: Palette(180), Bg: Palette(236)},
		ChatInput:       Style{Fg: Palette(252), Bg: Palette(237)},
	}
	t.Syntax = [8]Style{
		{},                               // plain
		{Fg: Palette(244), Attr: Italic}, // comment
		{Fg: Palette(107)},               // string
		{Fg: Palette(173)},               // number
		{Fg: Palette(140)},               // keyword
		{Fg: Palette(73)},                // type
		{Fg: Palette(173)},               // constant
		{Fg: Palette(110)},               // function
	}
	return t
}
