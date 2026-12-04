package ui

import (
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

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

// WordAt reports the display cells the word under one cell of ViewRows covers,
// the end column included (see selectionSpan), so a double click can select
// exactly the cells a drag over that word would. The cells are the rendering's
// own, prompt gutter included; ok is false when there is no word under the
// pointer — a blank cell, the padding after the text, or a row of the suggestion
// window, which draws no text of the buffer. A cell on the prompt decoration
// belongs to the first rune of its row, the same way CursorAt reads it.
//
// The word is the run of runes of the same class the caret motions already use
// (isWordRune: neither space nor punctuation), so a path stays whole but its
// separators can be picked on their own, and a run stops at whitespace.
func (m inputModel) WordAt(row, col int) (startRow, startCol, endRow, endCol int, ok bool) {
	spans := m.visualSpans()
	if row < 0 || row >= len(spans) {
		// Rows past the buffer are the suggestion window, which draws no text.
		return 0, 0, 0, 0, false
	}
	span := spans[row]
	line := m.lines[span.line]
	gutter := len([]rune(m.promptPrefix()))
	at := span.first + cellOffset(line[span.first:span.last], col-gutter)
	if at >= len(line) || unicode.IsSpace(line[at]) {
		return 0, 0, 0, 0, false
	}
	word := isWordRune(line[at])
	first := at
	for first > 0 && !unicode.IsSpace(line[first-1]) && isWordRune(line[first-1]) == word {
		first--
	}
	last := at + 1
	for last < len(line) && !unicode.IsSpace(line[last]) && isWordRune(line[last]) == word {
		last++
	}

	startRow, startCol, ok = m.cellOf(spans, span.line, first)
	if !ok {
		return 0, 0, 0, 0, false
	}
	endRow, endCol, ok = m.cellOf(spans, span.line, last-1)
	if !ok {
		return 0, 0, 0, 0, false
	}
	return startRow, startCol, endRow, endCol, true
}

// LineAt reports the display cells the whole logical line under a row of
// ViewRows covers, the end column included and the line's newline excluded, so a
// triple click selects what a terminal selects: every row the line was wrapped
// into, and nothing of the line under it. ok is false for the rows past the
// buffer (the suggestion window) and for an empty line, which has no cell to
// select.
func (m inputModel) LineAt(row int) (startRow, startCol, endRow, endCol int, ok bool) {
	spans := m.visualSpans()
	if row < 0 || row >= len(spans) {
		return 0, 0, 0, 0, false
	}
	line := spans[row].line
	if len(m.lines[line]) == 0 {
		return 0, 0, 0, 0, false
	}
	// The virtual empty row a cursor lands on at an exact wrap boundary drew no
	// text, so the line ends on the last row that did.
	first, last := -1, -1
	for i, span := range spans {
		if span.line != line || span.last <= span.first {
			continue
		}
		if first < 0 {
			first = i
		}
		last = i
	}
	if last < 0 {
		return 0, 0, 0, 0, false
	}
	gutter := len([]rune(m.promptPrefix()))
	tail := spans[last]
	return first, gutter, last,
		gutter + ansi.StringWidth(string(m.lines[line][tail.first:tail.last])) - 1, true
}

// cellOf maps a rune of one buffer line back to the display row of ViewRows that
// drew it and the cell it starts at, gutter included.
func (m inputModel) cellOf(spans []visualSpan, line, at int) (row, col int, ok bool) {
	gutter := len([]rune(m.promptPrefix()))
	for i, span := range spans {
		if span.line != line || at < span.first || at >= span.last {
			continue
		}
		return i, gutter + ansi.StringWidth(string(m.lines[line][span.first:at])), true
	}
	return 0, 0, false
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
