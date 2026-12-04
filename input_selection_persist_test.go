package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// inputLine is the typed text of one row of the prompt bar, without the prompt
// decoration and the trailing padding.
func inputLine(t *testing.T, m chatModel, row int) string {
	t.Helper()
	rows, _ := m.inputRows()
	if row >= len(rows) {
		t.Fatalf("the input bar drew %d row(s), wanted row %d", len(rows), row)
	}
	plain := ansi.Cut(ansi.Strip(rows[row]), inputGutter(t, m), 400)
	return strings.TrimRight(plain, " ")
}

// inputBuffer is the whole typed text of the prompt bar, row by row: an
// un-wrapped row is one line of it, a wrapped one continues the line above.
func inputBuffer(t *testing.T, m chatModel) string {
	t.Helper()
	rows, gutters := m.inputRows()
	out := make([]string, 0, len(rows))
	for i, row := range rows {
		out = append(out, strings.TrimRight(ansi.Cut(ansi.Strip(row), gutters[i], 400), " "))
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		// The bar always draws its empty second row; the buffer is the text.
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

// typedChat is a chat in alt-screen mode with `text` in the prompt bar.
func typedChat(t *testing.T, text string) chatModel {
	t.Helper()
	m := newChatModel(nil, nil, nil, nil)
	m.enableAltScreen(nil)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 12})
	m = next.(chatModel)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text)})
	m = next.(chatModel)
	m.View()
	return m
}

// selectCells drags over the input bar from one cell to another and releases.
func selectCells(t *testing.T, m chatModel, fromX, toX, toRow int) (chatModel, string) {
	t.Helper()
	return copyDrag(t, m,
		tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionPress, X: fromX, Y: m.hit.inputRow},
		tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionMotion, X: toX, Y: toRow},
	)
}

// The prompt bar's selection is the one selection that survives its own drag:
// it stays painted after the release, so the next key can act on it instead of
// the highlight vanishing the moment the button comes up.
func TestInputSelectionStaysAfterRelease(t *testing.T) {
	m := typedChat(t, "alpha bravo")
	gutter := inputGutter(t, m)
	m, copied := selectCells(t, m, gutter, gutter+4, m.hit.inputRow)
	if copied != "alpha" {
		t.Fatalf("copied %q, want %q", copied, "alpha")
	}
	if !m.inputSel.active {
		t.Fatal("the release dropped the input selection")
	}
	if !strings.Contains(m.View(), "alpha") {
		t.Fatal("the frame lost the selected text")
	}
}

// Backspace over that selection deletes exactly what is highlighted, and only
// that: the key does not also eat the cell before it.
func TestInputSelectionDeleteOnBackspace(t *testing.T) {
	m := typedChat(t, "alpha bravo")
	gutter := inputGutter(t, m)
	m, _ = selectCells(t, m, gutter, gutter+4, m.hit.inputRow)

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	m = next.(chatModel)
	if cmd != nil {
		t.Fatalf("the backspace produced a command")
	}
	if m.inputSel.active {
		t.Fatal("the deletion kept the selection")
	}
	if got, want := inputLine(t, m, 0), " bravo"; got != want {
		t.Fatalf("text is %q, want %q", got, want)
	}
}

// A typed rune replaces the selection, like in any editor: the text is deleted
// first and the rune lands where it started.
func TestInputSelectionReplacedByTyping(t *testing.T) {
	m := typedChat(t, "alpha bravo")
	gutter := inputGutter(t, m)
	m, _ = selectCells(t, m, gutter+6, gutter+10, m.hit.inputRow)

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	m = next.(chatModel)
	if got, want := inputLine(t, m, 0), "alpha x"; got != want {
		t.Fatalf("text is %q, want %q", got, want)
	}
}

// A key that only moves the cursor drops the highlight without deleting the
// text under it.
func TestInputSelectionDroppedByNavigation(t *testing.T) {
	m := typedChat(t, "alpha bravo")
	gutter := inputGutter(t, m)
	m, _ = selectCells(t, m, gutter, gutter+4, m.hit.inputRow)

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	m = next.(chatModel)
	if m.inputSel.active {
		t.Fatal("an arrow kept the input selection")
	}
	if got, want := inputLine(t, m, 0), "alpha bravo"; got != want {
		t.Fatalf("text is %q, want %q", got, want)
	}
}

// A drag across wrapped rows deletes across them, so selected text can be cut in
// one go however the terminal wrapped it.
func TestInputSelectionDeletesAcrossRows(t *testing.T) {
	m := typedChat(t, strings.Repeat("abcdefghij", 30))
	gutter := inputGutter(t, m)
	avail := 120 - gutter
	rows, _ := m.inputRows()
	if len(rows) < 2 {
		t.Fatalf("the text did not wrap: %d row(s) for %d cells", len(rows), avail)
	}
	// From the first cell of the first row to the second cell of the second.
	m, _ = selectCells(t, m, gutter, gutter+1, m.hit.inputRow+1)

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	m = next.(chatModel)
	text := strings.Repeat("abcdefghij", 30)
	if got, want := strings.ReplaceAll(inputBuffer(t, m), "\n", ""), text[avail+2:]; got != want {
		t.Fatalf("text is %q, want %q", got, want)
	}
}
