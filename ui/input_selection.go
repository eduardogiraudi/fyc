package ui

import "github.com/charmbracelet/x/ansi"

// visualSpan is the slice of the buffer one row of ViewRows drew: row `line` of
// the buffer, runes [first,last). Rows of the suggestion window have no span,
// they are not text.
type visualSpan struct {
	line  int
	first int
	last  int
}

// visualSpans reports, in drawing order, which part of the buffer every row of
// the buffer covers, mirroring viewRows: the same hard wrap at the same width,
// including the virtual empty row a cursor lands on at an exact boundary. The
// history search draws its own rows instead of the buffer, so nothing there is
// text the user could delete.
func (m inputModel) visualSpans() []visualSpan {
	if m.searchActive {
		return nil
	}
	width := m.textWidth()
	var spans []visualSpan
	for r, line := range m.lines {
		wrapped, _, _ := wrapLine(line, m.col, width, r == m.row)
		for i := range wrapped {
			first := i * width
			spans = append(spans, visualSpan{line: r, first: first, last: min(first+width, len(line))})
		}
	}
	return spans
}

// textWidth is how many cells a row of the buffer leaves for the typed text.
func (m inputModel) textWidth() int {
	if w := m.width - len([]rune(m.promptPrefix())); w > 0 {
		return w
	}
	return 1
}

// DeleteRange removes the text a drag selection over ViewRows covers and leaves
// the cursor where it started. startRow/startCol and endRow/endCol are the
// ordered ends of the selection in display cells, the end column included (see
// selectionSpan). A drag that ran past the text — into the suggestion window —
// stops at the end of it, and a range with no rune in it changes nothing.
func (m inputModel) DeleteRange(startRow, startCol, endRow, endCol int) InputModel {
	spans := m.visualSpans()
	if len(spans) == 0 {
		return m
	}
	clamp := func(row int) int { return max(0, min(row, len(spans)-1)) }
	startRow, endRow = clamp(startRow), clamp(endRow)

	// The gutter is prompt decoration: a drag that starts on it starts at the
	// first rune of the row.
	gutter := len([]rune(m.promptPrefix()))
	first, last := spans[startRow], spans[endRow]
	startLine, startAt := first.line, first.first+cellOffset(m.lines[first.line][first.first:first.last], startCol-gutter)
	endLine, endAt := last.line, last.first+cellOffset(m.lines[last.line][last.first:last.last], endCol+1-gutter)
	if endLine < startLine || (endLine == startLine && endAt <= startAt) {
		return m
	}

	if startLine == endLine {
		line := m.lines[startLine]
		m.lines[startLine] = append(line[:startAt:startAt], line[endAt:]...)
	} else {
		merged := make([]rune, 0, startAt+len(m.lines[endLine])-endAt)
		merged = append(merged, m.lines[startLine][:startAt]...)
		merged = append(merged, m.lines[endLine][endAt:]...)
		m.lines = append(m.lines[:startLine], append([][]rune{merged}, m.lines[endLine+1:]...)...)
	}
	m.row, m.col = startLine, startAt
	return m.updateSuggestions()
}

// CursorAt moves the insertion point to the buffer position under a display
// cell of ViewRows: a click on the prompt bar places the caret instead of only
// starting a drag there. The cell is mapped back through visualSpans, the same
// wrap viewRows draws, and the prompt gutter is not text; a cell past the end of
// a row lands after its last rune, and a row past the last one clamps to it.
func (m inputModel) CursorAt(row, col int) InputModel {
	spans := m.visualSpans()
	if len(spans) == 0 {
		return m
	}
	row = max(0, min(row, len(spans)-1))
	gutter := len([]rune(m.promptPrefix()))
	span := spans[row]
	line := m.lines[span.line]
	m.row = span.line
	m.col = span.first + cellOffset(line[span.first:span.last], col-gutter)
	return m
}

// cellOffset is how many runes of chunk fall inside the first `cells` display
// cells; a cell in the middle of a wide rune counts the whole rune.
func cellOffset(chunk []rune, cells int) int {
	if cells <= 0 {
		return 0
	}
	width := 0
	for i, r := range chunk {
		w := ansi.StringWidth(string(r))
		if width+w > cells {
			return i
		}
		width += w
		if width == cells {
			return i + 1
		}
	}
	return len(chunk)
}
