package ui

import "testing"

// DeleteRange is fed the cells a drag covered, so its job is to find the runes
// behind them: the prompt gutter is not text, and a range that ends inside a
// row deletes up to and including the cell the pointer stopped on.
func TestDeleteRangeSingleRow(t *testing.T) {
	m := newInputModel(nil, nil)
	m.width = 40
	m.setFullText("alpha bravo")
	gutter := len([]rune(m.promptPrefix()))

	m = m.DeleteRange(0, gutter, 0, gutter+4)
	if got := m.fullText(); got != " bravo" {
		t.Fatalf("text is %q, want %q", got, " bravo")
	}
	if m.row != 0 || m.col != 0 {
		t.Fatalf("cursor is at %d:%d, want 0:0", m.row, m.col)
	}
}

// A drag that starts on the prompt decoration starts at the first rune, and one
// that runs past the end of the text stops there instead of deleting nothing.
func TestDeleteRangeClampsToTheText(t *testing.T) {
	m := newInputModel(nil, nil)
	m.width = 40
	m.setFullText("alpha")
	gutter := len([]rune(m.promptPrefix()))

	if got := m.DeleteRange(0, 0, 0, gutter+2).fullText(); got != "ha" {
		t.Fatalf("a drag from the prompt left %q, want %q", got, "ha")
	}
	if rows := len(m.visualSpans()); rows != 1 {
		t.Fatalf("one line drew %d rows", rows)
	}
	m = newInputModel(nil, nil)
	m.width = 40
	m.setFullText("alpha")
	if got := m.DeleteRange(0, gutter, 3, 200).fullText(); got != "" {
		t.Fatalf("a drag past the last row left %q, want it empty", got)
	}
}

// Wrapped rows are one logical line: deleting across two of them joins what is
// left of the first with what is left of the second, exactly like the drag
// appears to cut.
func TestDeleteRangeAcrossWrappedRows(t *testing.T) {
	m := newInputModel(nil, nil)
	gutter := len([]rune(m.promptPrefix()))
	m.width = gutter + 10
	m.setFullText("0123456789abcdefghij")
	// Two full rows plus the virtual row the cursor lands on at an exact
	// boundary.
	if got := len(m.visualSpans()); got != 3 {
		t.Fatalf("the line drew %d rows, want 3", got)
	}

	m = m.DeleteRange(0, gutter+5, 1, gutter+3)
	if got := m.fullText(); got != "01234efghij" {
		t.Fatalf("text is %q, want %q", got, "01234efghij")
	}
	if m.row != 0 || m.col != 5 {
		t.Fatalf("cursor is at %d:%d, want 0:5", m.row, m.col)
	}
}

// A selection inside the suggestion window covers no text, so it must not eat
// the buffer: the search view draws other rows altogether.
func TestDeleteRangeInSearchKeepsTheDraft(t *testing.T) {
	m := newInputModel([]string{"alpha"}, nil)
	m.width = 40
	m.setFullText("bravo")
	m.searchActive = true
	if got := m.DeleteRange(0, 0, 0, 40).fullText(); got != "bravo" {
		t.Fatalf("the history search deleted %q", got)
	}
}
