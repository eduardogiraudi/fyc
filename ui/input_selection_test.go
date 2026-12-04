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

// A double click selects whole runes, so the cells WordAt reports are the ones
// the drawn row covers: a wide rune is two of them, and the prompt gutter is
// none.
func TestWordAtWideRunes(t *testing.T) {
	m := newInputModel(nil, nil)
	m.width = 40
	m.setFullText("日本 alpha")
	gutter := len([]rune(m.promptPrefix()))

	startRow, startCol, endRow, endCol, ok := m.WordAt(0, gutter+1)
	if !ok {
		t.Fatal("no word under the pointer")
	}
	if startRow != 0 || startCol != gutter {
		t.Fatalf("the word starts at %d:%d, want 0:%d", startRow, startCol, gutter)
	}
	if endRow != 0 || endCol != gutter+2 {
		t.Fatalf("the word ends at %d:%d, want 0:%d", endRow, endCol, gutter+2)
	}
}

// There is nothing to select past the end of the text or on blank cells, so a
// double click there is only a caret move.
func TestWordAtOutsideTheText(t *testing.T) {
	m := newInputModel(nil, nil)
	m.width = 40
	m.setFullText("alpha bravo")
	gutter := len([]rune(m.promptPrefix()))

	// The blank cell between the words and the padding past the text select
	// nothing.
	for _, col := range []int{gutter + 5, gutter + 20} {
		if _, _, _, _, ok := m.WordAt(0, col); ok {
			t.Fatalf("cell %d reported a word", col)
		}
	}
	// So does a row the suggestion window drew under the text.
	if _, _, _, _, ok := m.WordAt(1, gutter); ok {
		t.Fatal("a row below the buffer reported a word")
	}
	// The prompt decoration is not text either: a click there lands on the first
	// rune of the row, which is a word.
	if _, startCol, _, _, ok := m.WordAt(0, 0); !ok || startCol != gutter {
		t.Fatalf("a click on the prompt gave %d:%v, want cell %d", startCol, ok, gutter)
	}
}

// A triple click takes the whole logical line: every row the bar wrapped it into,
// and not the line under it.
func TestLineAtCoversTheWrappedLine(t *testing.T) {
	m := newInputModel(nil, nil)
	gutter := len([]rune(m.promptPrefix()))
	m.width = gutter + 10
	m.setFullText("0123456789abcdefghij\nnext")

	startRow, startCol, endRow, endCol, ok := m.LineAt(1)
	if !ok {
		t.Fatal("no line under the pointer")
	}
	if startRow != 0 || startCol != gutter {
		t.Fatalf("the line starts at %d:%d, want 0:%d", startRow, startCol, gutter)
	}
	if endRow != 1 || endCol != gutter+9 {
		t.Fatalf("the line ends at %d:%d, want 1:%d", endRow, endCol, gutter+9)
	}
	// The next line is a row of its own.
	if startRow, _, _, _, ok := m.LineAt(2); !ok || startRow != 2 {
		t.Fatalf("the second line starts at row %d:%v, want 2", startRow, ok)
	}
}

// An empty line has no cell to select, and a row past the buffer is the
// suggestion window: a triple click there selects nothing.
func TestLineAtWithoutText(t *testing.T) {
	m := newInputModel(nil, nil)
	m.width = 40
	if _, _, _, _, ok := m.LineAt(0); ok {
		t.Fatal("an empty line reported cells")
	}
	m.setFullText("alpha")
	if _, _, _, _, ok := m.LineAt(1); ok {
		t.Fatal("a row below the buffer reported cells")
	}
}
