package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// clickInput presses and releases on a cell of the prompt bar, the way a plain
// mouse click arrives: no motion event in between.
func clickInput(t *testing.T, m chatModel, x, row int) chatModel {
	t.Helper()
	y := m.hit.inputRow + row
	next, _ := m.Update(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionPress, X: x, Y: y})
	m = next.(chatModel)
	next, cmd := m.Update(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease, X: x, Y: y})
	m = next.(chatModel)
	if msg := runMsgs(cmd); msg != nil {
		next, _ = m.Update(msg)
		m = next.(chatModel)
	}
	return m
}

// typeText sends text through the input and redraws the frame, so the next click
// is matched against the rows that are on screen.
func typeText(t *testing.T, m chatModel, text string) chatModel {
	t.Helper()
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text)})
	m = next.(chatModel)
	m.View()
	return m
}

// A click places the caret: the press starts a drag selection, but with no drag
// it must also move the insertion point to the clicked cell instead of leaving
// it wherever the last keystroke put it.
func TestInputClickMovesCursor(t *testing.T) {
	m := typedChat(t, "alpha bravo")
	gutter := inputGutter(t, m)

	m = clickInput(t, m, gutter+6, 0)
	m = typeText(t, m, "X")
	if got, want := inputLine(t, m, 0), "alpha Xbravo"; got != want {
		t.Fatalf("text is %q, want %q", got, want)
	}
}

// A click past the end of the typed text lands after it, so the caret can be put
// at the end of a line without walking there with the arrows.
func TestInputClickPastTheTextLandsAtTheEnd(t *testing.T) {
	m := typedChat(t, "alpha bravo")
	gutter := inputGutter(t, m)

	m = clickInput(t, m, gutter+60, 0)
	m = typeText(t, m, "!")
	if got, want := inputLine(t, m, 0), "alpha bravo!"; got != want {
		t.Fatalf("text is %q, want %q", got, want)
	}
}

// A click on the prompt itself is a click on the first cell of the text, not on
// a column that does not exist.
func TestInputClickOnPromptStartsTheLine(t *testing.T) {
	m := typedChat(t, "alpha bravo")
	gutter := inputGutter(t, m)
	if gutter == 0 {
		t.Fatal("the input bar drew no prompt")
	}

	m = clickInput(t, m, 0, 0)
	m = typeText(t, m, "X")
	if got, want := inputLine(t, m, 0), "Xalpha bravo"; got != want {
		t.Fatalf("text is %q, want %q", got, want)
	}
}

// A click on the second line of a multi-line draft moves there: rows of the
// drawing map back to the buffer line they were wrapped from.
func TestInputClickOnASecondLine(t *testing.T) {
	m := typedChat(t, "alpha")
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlJ})
	m = next.(chatModel)
	m = typeText(t, m, "bravo")
	gutter := inputGutter(t, m)
	if m.hit.inputRows < 2 {
		t.Fatalf("the input drew %d row(s), want 2", m.hit.inputRows)
	}

	m = clickInput(t, m, gutter+2, 1)
	m = typeText(t, m, "X")
	if got, want := inputLine(t, m, 1), "brXavo"; got != want {
		t.Fatalf("second line is %q, want %q", got, want)
	}
}

// The click leaves no selection behind: the next key edits the text instead of
// deleting a range that was never dragged over.
func TestInputClickLeavesNoSelection(t *testing.T) {
	m := typedChat(t, "alpha bravo")
	gutter := inputGutter(t, m)

	m = clickInput(t, m, gutter+4, 0)
	if m.inputSel.active {
		t.Fatal("a click left an input selection")
	}
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	m = next.(chatModel)
	// The caret sits before the rune that was clicked ("alpha": cell 4 is the
	// last "a"), so backspace removes the one before it and not a range.
	if got, want := inputLine(t, m, 0), "alpa bravo"; got != want {
		t.Fatalf("text is %q, want %q", got, want)
	}
}

// A click on a hard-wrapped row lands inside the line the row was wrapped from,
// not in a made-up line of its own: the row-to-rune mapping is the same wrap the
// bar draws.
func TestInputClickOnAWrappedRow(t *testing.T) {
	const width = 40
	m := newChatModel(nil, nil, nil, nil)
	m.enableAltScreen(nil)
	next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 12})
	m = next.(chatModel)
	m.View()
	gutter := inputGutter(t, m)
	avail := width - gutter
	if avail < 5 {
		t.Fatalf("the prompt leaves %d cells for the text", avail)
	}
	text := strings.Repeat("abcdefghijklmnopqrstuvwxyz", 4)[:avail+5]
	m = typeText(t, m, text)
	if m.hit.inputRows < 2 {
		t.Fatalf("the input did not wrap: %d rows", m.hit.inputRows)
	}

	m = clickInput(t, m, gutter+2, 1)
	m = typeText(t, m, "X")
	want := text[:avail+2] + "X" + text[avail+2:]
	if got := strings.ReplaceAll(inputBuffer(t, m), "\n", ""); got != want {
		t.Fatalf("text is %q, want %q", got, want)
	}
}
