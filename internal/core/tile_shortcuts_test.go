package core

import "testing"

func TestTileSlotNames(t *testing.T) {
	want := map[int]string{1: "Project", 2: "Problems", 3: "Git", 4: "Commit", 5: "Debug", 6: "Tests", 7: "Database", 8: "Chat", 9: "Agent"}
	for n, name := range want {
		if got := tileSlotName(n); got != name {
			t.Errorf("tileSlotName(%d) = %q, want %q", n, got, name)
		}
	}
	if tileSlotName(0) != "" || tileSlotName(10) != "" {
		t.Error("out-of-range slots should be unmapped")
	}
}

func TestSpaceDigitTogglesTile(t *testing.T) {
	cases := []struct {
		digit string
		id    string
	}{
		{"1", projectPanelID}, {"2", problemsPanelID}, {"5", debugPanelID}, {"6", testPanelID}, {"7", dbPanelID},
	}
	for _, km := range []string{"vim", "select"} {
		for _, tc := range cases {
			t.Run(km+"/"+tc.digit, func(t *testing.T) {
				c, _ := newCore(t, "package main\n")
				if err := c.SetKeys(km); err != nil {
					t.Fatal(err)
				}
				keys(c, " "+tc.digit)
				if c.terminalIndex(tc.id) < 0 || c.terminal.id != tc.id {
					t.Fatalf("hidden -> want %s focused, terminal=%q", tc.id, c.terminal.id)
				}
				c.FocusEditor()
				keys(c, " "+tc.digit)
				if c.terminal.id != tc.id {
					t.Fatalf("visible unfocused -> want %s focused, terminal=%q", tc.id, c.terminal.id)
				}
				// Leader fires from the editor, so focused->hidden is exercised
				// through the same toggleTileSlot leaderKey dispatches to.
				c.toggleTileSlot(int(tc.digit[0] - '0'))
				if c.terminalIndex(tc.id) >= 0 {
					t.Fatalf("focused -> want %s hidden", tc.id)
				}
			})
		}
	}
}

func TestSpace8WithoutChatIsGraceful(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, " 8")
	if len(c.terminals) != 0 {
		t.Fatalf("Space 8 without a chat opened panels: %+v", c.terminals)
	}
}
