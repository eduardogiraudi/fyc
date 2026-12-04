package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// pressInput delivers one press on a cell of the prompt bar and its release.
func pressInput(t *testing.T, m chatModel, x, row int) chatModel {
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

// multiClickInput clicks a cell of the prompt bar `clicks` times in a row and
// returns what reached the clipboard, the way a chain of clicks arrives in a
// terminal.
func multiClickInput(t *testing.T, m chatModel, x, row, clicks int) (chatModel, string) {
	t.Helper()
	var copied []string
	old := copyText
	copyText = func(text string) (string, error) {
		copied = append(copied, text)
		return "test", nil
	}
	defer func() { copyText = old }()

	for i := 0; i < clicks; i++ {
		m = pressInput(t, m, x, row)
	}
	if len(copied) == 0 {
		return m, ""
	}
	return m, copied[len(copied)-1]
}

func doubleClickInput(t *testing.T, m chatModel, x, row int) (chatModel, string) {
	t.Helper()
	return multiClickInput(t, m, x, row, 2)
}

// A double click selects the word under the pointer instead of only moving the
// caret, and the release copies it like a drag's: the next key then replaces it.
func TestInputDoubleClickSelectsTheWord(t *testing.T) {
	m := typedChat(t, "alpha bravo")
	gutter := inputGutter(t, m)

	m, copied := doubleClickInput(t, m, gutter+7, 0)
	if copied != "bravo" {
		t.Fatalf("copied %q, want %q", copied, "bravo")
	}
	if !m.inputSel.active {
		t.Fatal("the double click left no selection")
	}
	m = typeText(t, m, "X")
	if got, want := inputLine(t, m, 0), "alpha X"; got != want {
		t.Fatalf("text is %q, want %q", got, want)
	}
}

// Punctuation is its own class, so a double click on it selects the run of
// separator characters and not the words around it.
func TestInputDoubleClickOnPunctuation(t *testing.T) {
	m := typedChat(t, "cmd --flag value")
	gutter := inputGutter(t, m)

	if _, copied := doubleClickInput(t, m, gutter+4, 0); copied != "--" {
		t.Fatalf("copied %q, want %q", copied, "--")
	}
}

// A click on whitespace is not on a word: it selects nothing and only moves the
// caret there.
func TestInputDoubleClickOnWhitespace(t *testing.T) {
	m := typedChat(t, "alpha bravo")
	gutter := inputGutter(t, m)

	m, copied := doubleClickInput(t, m, gutter+5, 0)
	if copied != "" {
		t.Fatalf("copied %q, want nothing", copied)
	}
	if m.inputSel.active {
		t.Fatal("a click on whitespace left a selection")
	}
	m = typeText(t, m, "X")
	if got, want := inputLine(t, m, 0), "alphaX bravo"; got != want {
		t.Fatalf("text is %q, want %q", got, want)
	}
}

// The interval is what makes it a double click: the same cell again after it has
// passed only moves the caret.
func TestInputDoubleClickNeedsTwoQuickPresses(t *testing.T) {
	m := typedChat(t, "alpha bravo")
	gutter := inputGutter(t, m)

	m = pressInput(t, m, gutter+7, 0)
	// Age the recorded press instead of sleeping: the second one then arrives
	// after the interval.
	m.lastClick.at = m.lastClick.at.Add(-2 * inputDoubleClickDelay)
	m = pressInput(t, m, gutter+7, 0)
	if m.inputSel.active {
		t.Fatal("a press after the interval selected a word")
	}
}

// A word cut by the wrap of the bar is still one word: the selection covers the
// end of one row and the start of the next, and one key deletes all of it.
func TestInputDoubleClickSelectsAWordAcrossAWrap(t *testing.T) {
	const width = 20
	m := newChatModel(nil, nil, nil, nil)
	m.enableAltScreen(nil)
	next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 12})
	m = next.(chatModel)
	gutter := inputGutter(t, m)
	avail := width - gutter
	// One word, longer than a row: the wrap cuts it in two.
	text := strings.Repeat("x", avail+5)
	m = typeText(t, m, text)
	if m.hit.inputRows < 2 {
		t.Fatalf("the input did not wrap: %d rows", m.hit.inputRows)
	}

	m, copied := doubleClickInput(t, m, gutter+2, 1)
	if !m.inputSel.active {
		t.Fatal("the double click left no selection")
	}
	start, end := m.inputSel.ends()
	if start.row != 0 || start.col != gutter {
		t.Fatalf("the selection starts at %d:%d, want 0:%d", start.row, start.col, gutter)
	}
	if end.row != 1 || end.col != gutter+4 {
		t.Fatalf("the selection ends at %d:%d, want 1:%d", end.row, end.col, gutter+4)
	}
	// Copied row by row, so a wrapped word comes back split at the wrap.
	if want := text[:avail] + "\n" + text[avail:]; copied != want {
		t.Fatalf("copied %q, want %q", copied, want)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	m = next.(chatModel)
	if got := inputBuffer(t, m); got != "" {
		t.Fatalf("text is %q, want it empty", got)
	}
}

// The press that starts the drag is unchanged: a single click on a word still
// only moves the caret, so typing inserts there instead of replacing the word.
func TestInputSingleClickDoesNotSelectAWord(t *testing.T) {
	m := typedChat(t, "alpha bravo")
	gutter := inputGutter(t, m)

	m = pressInput(t, m, gutter+7, 0)
	if m.inputSel.active {
		t.Fatal("a single click left a selection")
	}
	m = typeText(t, m, "X")
	if got, want := inputLine(t, m, 0), "alpha bXravo"; got != want {
		t.Fatalf("text is %q, want %q", got, want)
	}
}

// The pair only spans presses on the prompt bar: a click in the transcript in
// between must not make the next prompt click a double one.
func TestInputDoubleClickDoesNotPairAcrossTheTranscript(t *testing.T) {
	m := typedChat(t, "alpha bravo")
	gutter := inputGutter(t, m)

	m = pressInput(t, m, gutter+7, 0)
	// A press well above the input bar belongs to the transcript.
	next, _ := m.Update(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionPress, X: 1, Y: 0})
	m = next.(chatModel)
	m = pressInput(t, m, gutter+7, 0)
	if m.inputSel.active {
		t.Fatal("a click in the transcript paired with one on the input bar")
	}
}

// A third click grows the selection to the whole line under the pointer, the way
// a terminal selects everything up to the newline: the next key replaces all of
// it.
func TestInputTripleClickSelectsTheLine(t *testing.T) {
	m := typedChat(t, "alpha bravo")
	gutter := inputGutter(t, m)

	m, copied := multiClickInput(t, m, gutter+7, 0, 3)
	if copied != "alpha bravo" {
		t.Fatalf("copied %q, want %q", copied, "alpha bravo")
	}
	if !m.inputSel.active {
		t.Fatal("the triple click left no selection")
	}
	m = typeText(t, m, "Z")
	if got, want := inputLine(t, m, 0), "Z"; got != want {
		t.Fatalf("text is %q, want %q", got, want)
	}
}

// The line ends at the newline: a triple click on a multi-line draft selects the
// line under the pointer and leaves the others alone.
func TestInputTripleClickSelectsOnlyThatLine(t *testing.T) {
	m := typedChat(t, "alpha")
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlJ})
	m = next.(chatModel)
	m = typeText(t, m, "bravo")
	gutter := inputGutter(t, m)

	m, copied := multiClickInput(t, m, gutter+2, 1, 3)
	if copied != "bravo" {
		t.Fatalf("copied %q, want %q", copied, "bravo")
	}
	m = typeText(t, m, "Z")
	if got, want := inputBuffer(t, m), "alpha\nZ"; got != want {
		t.Fatalf("text is %q, want %q", got, want)
	}
}

// A line the bar wrapped is still one line: the triple click covers every row it
// drew, and one key deletes all of them.
func TestInputTripleClickSelectsAWholeWrappedLine(t *testing.T) {
	const width = 20
	m := newChatModel(nil, nil, nil, nil)
	m.enableAltScreen(nil)
	next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 12})
	m = next.(chatModel)
	gutter := inputGutter(t, m)
	avail := width - gutter
	m = typeText(t, m, strings.Repeat("x", avail+3))
	if m.hit.inputRows < 2 {
		t.Fatalf("the input did not wrap: %d rows", m.hit.inputRows)
	}

	m, copied := multiClickInput(t, m, gutter+1, 1, 3)
	if !m.inputSel.active {
		t.Fatal("the triple click left no selection")
	}
	start, end := m.inputSel.ends()
	if start.row != 0 || start.col != gutter {
		t.Fatalf("the selection starts at %d:%d, want 0:%d", start.row, start.col, gutter)
	}
	if end.row != 1 || end.col != gutter+2 {
		t.Fatalf("the selection ends at %d:%d, want 1:%d", end.row, end.col, gutter+2)
	}
	// Copied row by row like any other selection of the bar.
	if want := strings.Repeat("x", avail) + "\n" + "xxx"; copied != want {
		t.Fatalf("copied %q, want %q", copied, want)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	m = next.(chatModel)
	if got := inputBuffer(t, m); got != "" {
		t.Fatalf("text is %q, want it empty", got)
	}
}
