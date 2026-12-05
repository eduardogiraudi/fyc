package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// longTranscript is a transcript that does not fit the region it is drawn in.
func longTranscript(rows, height int) *transcriptState {
	tr := &transcriptState{}
	for i := 0; i < rows; i++ {
		tr.Append(strings.Repeat("x", 4))
	}
	tr.View(height)
	return tr
}

// The thumb says how much of the conversation is on screen and moves with the
// window: bottom while following the live output, top once scrolled back.
func TestScrollBarFollowsTheWindow(t *testing.T) {
	tr := longTranscript(100, 10)
	start, size, ok := tr.ScrollBar()
	if !ok {
		t.Fatal("a transcript longer than the region draws no scrollbar")
	}
	if size != 1 {
		t.Fatalf("the thumb is %d rows for 100 rows in 10, want 1", size)
	}
	if start != 9 {
		t.Fatalf("following the live output puts the thumb at row %d, want the last one (9)", start)
	}
	tr.ScrollTop()
	if start, _, _ := tr.ScrollBar(); start != 0 {
		t.Fatalf("scrolled to the top the thumb sits at row %d, want 0", start)
	}
	tr.ScrollDown(50)
	if start, _, _ := tr.ScrollBar(); start <= 0 || start >= 9 {
		t.Fatalf("half way through the conversation the thumb is at row %d, want it in between", start)
	}
}

// A conversation that fits the region has nothing to scroll, and a bar whose
// thumb would cover everything would claim otherwise.
func TestScrollBarNeedsOverflow(t *testing.T) {
	tr := longTranscript(4, 10)
	if _, _, ok := tr.ScrollBar(); ok {
		t.Fatal("a transcript that fits the region draws a scrollbar")
	}
}

// Dragging the thumb puts the grabbed row under the pointer, and a press on the
// track centres the thumb there instead of jumping by a screenful.
func TestScrollToRow(t *testing.T) {
	tr := longTranscript(100, 10)
	tr.ScrollToRow(0, -1)
	if tr.offset != tr.maxOffset() {
		t.Fatalf("a press at the top of the track leaves offset %d, want the whole scrollback (%d)", tr.offset, tr.maxOffset())
	}
	tr.ScrollToRow(9, -1)
	if tr.offset != 0 {
		t.Fatalf("a press at the bottom of the track leaves offset %d, want 0", tr.offset)
	}
	// The thumb is at the bottom now: its first row is 9, so grabbing it one row
	// in and dropping it at row 0 scrolls up by exactly that row.
	tr.ScrollToRow(9, -1)
	grab, onThumb := tr.ThumbGrab(9)
	if !onThumb || grab != 0 {
		t.Fatalf("the thumb at the bottom reports grab %d/onThumb %v, want 0/true", grab, onThumb)
	}
	before := tr.offset
	tr.ScrollToRow(8, grab)
	if tr.offset == before {
		t.Fatalf("dragging the thumb one row up left offset at %d", tr.offset)
	}
}

// The frame draws the bar in its last column, and a press there scrolls the
// conversation instead of starting a selection over the rows the bar covers.
func TestScrollBarDragsWithTheMouse(t *testing.T) {
	forceTrueColor(t)
	m := clickableModel(t, 16)
	if m.hit == nil || !m.hit.barOK {
		t.Fatalf("the frame draws no scrollbar: %+v", m.hit)
	}
	rows := strings.Split(m.View(), "\n")
	for i := m.hit.barRow; i < m.hit.barRow+m.hit.barRows; i++ {
		plain := ansi.Strip(rows[i])
		if !strings.HasSuffix(plain, "█") && !strings.HasSuffix(plain, "│") {
			t.Fatalf("row %d of the scrollbar ends with %q", i, plain)
		}
	}
	// The rows under the bar are not padded to the full width any more: the
	// frame is still exactly as wide as the terminal.
	for i, row := range rows {
		if width := ansi.StringWidth(ansi.Strip(row)); width > m.width {
			t.Fatalf("row %d is %d cells wide, the terminal %d: %q", i, width, m.width, row)
		}
	}

	// A press at the top of the bar jumps to the oldest rows on screen and is
	// never the start of a drag-selection.
	bar := m.hit.barCol
	next, _ := m.Update(press(bar, m.hit.barRow))
	m = next.(chatModel)
	if m.transcript.selActive {
		t.Fatal("a press on the scrollbar started a text selection")
	}
	if m.transcript.offset != m.transcript.maxOffset() || m.transcript.offset == 0 {
		t.Fatalf("a press at the top of the bar left offset %d, want %d", m.transcript.offset, m.transcript.maxOffset())
	}

	// Dragging down to the last row comes back to the live output, and the
	// release copies nothing.
	bottom := m.hit.barRow + m.hit.barRows - 1
	next, _ = m.Update(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionMotion, X: bar, Y: bottom})
	m = next.(chatModel)
	if m.transcript.offset != 0 {
		t.Fatalf("dragging the bar to the bottom left offset %d, want the live output", m.transcript.offset)
	}
	next, cmd := m.Update(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease, X: bar, Y: bottom})
	m = next.(chatModel)
	if cmd != nil {
		t.Fatalf("the release of a scrollbar drag produced %T", cmd)
	}
	if m.scrollDrag {
		t.Fatal("the drag stayed active after the release")
	}
}

// A conversation that fits the screen has no bar, so the last column of its rows
// stays the content's own.
func TestShortTranscriptHasNoScrollBar(t *testing.T) {
	forceTrueColor(t)
	m := newChatModel(nil, nil, nil, nil)
	m.width, m.height = 60, 20
	m.enableAltScreen(nil)
	m.printCmd("only line")
	rows := strings.Split(m.View(), "\n")
	if m.hit.barOK {
		t.Fatal("a transcript that fits the screen drew a scrollbar")
	}
	if plain := ansi.Strip(rows[0]); strings.HasSuffix(plain, "█") || strings.HasSuffix(plain, "│") {
		t.Fatalf("the last column of a fitting transcript carries a bar: %q", plain)
	}
}
