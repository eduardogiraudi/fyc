package main

import (
	"fyc/ui"

	"github.com/charmbracelet/x/ansi"
)

// hoverTarget is the clickable part of the alt-screen frame under the pointer.
type hoverTarget int

const (
	hoverNone hoverTarget = iota
	// hoverMode is the "[Mode: manual/auto]" badge of the status bar: clicking
	// it toggles auto mode, exactly like ctrl+o.
	hoverMode
	// hoverScrollBack is the "N rows below" hint that appears while the reader
	// is away from the live output: clicking it jumps back to the bottom.
	hoverScrollBack
)

// frameHit is the geometry of the clickable parts of the last drawn frame.
// View runs on a copy of the model (Bubble Tea passes it around by value), so
// the geometry hangs off a pointer: a mouse event has to be matched against the
// rows the user is actually looking at, not against a re-computation that could
// disagree with them.
type frameHit struct {
	modeRow, modeCol, modeWidth int
	modeOK                      bool
	scrollRow, scrollWidth      int
	scrollOK                    bool
	inputRow                    int
	// inputRows is how many rows the input bar drew: a press inside them (and
	// not on a button) starts a selection of the typed text.
	inputRows int
	inputOK   bool
	// barRow/barRows are the frame rows the transcript scrollbar covers and
	// barCol its column: a press there drags the thumb, never selects text.
	barRow, barRows int
	barCol          int
	barOK           bool
}

// target reports what sits at a screen cell of the last frame.
func (h frameHit) target(x, y int) hoverTarget {
	if h.scrollOK && y == h.scrollRow && x >= 0 && x < h.scrollWidth {
		return hoverScrollBack
	}
	if h.modeOK && y == h.modeRow && x >= h.modeCol && x < h.modeCol+h.modeWidth {
		return hoverMode
	}
	return hoverNone
}

// hitAt is target on a model that may have no frame yet (or the inline REPL,
// which has no frame at all).
func (m chatModel) hitAt(x, y int) hoverTarget {
	if m.hit == nil {
		return hoverNone
	}
	return m.hit.target(x, y)
}

// scrollBarRow maps a screen cell to the row of the transcript the scrollbar
// covers there, or -1 when the pointer is not on the bar.
func (m chatModel) scrollBarRow(x, y int) int {
	if m.hit == nil || !m.hit.barOK || x != m.hit.barCol {
		return -1
	}
	if y < m.hit.barRow || y >= m.hit.barRow+m.hit.barRows {
		return -1
	}
	return y - m.hit.barRow
}

// scrollBarTarget is the row a drag of the scrollbar points at. It ignores the
// column on purpose: a drag that wanders off the one-cell bar keeps scrolling,
// and one that runs past its ends stops at the first or the last row.
func (m chatModel) scrollBarTarget(y int) int {
	row := y - m.hit.barRow
	if row < 0 {
		return 0
	}
	if row >= m.hit.barRows {
		return max(0, m.hit.barRows-1)
	}
	return row
}

// recordHit stores where the clickable parts of the frame landed: frame is the
// rows altScreenView is about to return, hintRow the row of the "rows below"
// hint and statusRow the row of the provider/mode line (-1 for either when the
// part is not on screen). inputRow is the first row of the input bar and
// inputRows how many rows it drew; inputRow can be negative when clipping hides
// its head. barRow/barRows are the first frame row of the scrollbar and how many
// rows it covers (barRows 0 when it is not drawn).
func (m chatModel) recordHit(frame []string, hintRow, statusRow, inputRow, inputRows, barRow, barRows int) {
	if m.hit == nil {
		return
	}
	*m.hit = frameHit{
		inputRow: inputRow, inputRows: inputRows, inputOK: m.modal == nil,
		barRow: barRow, barRows: barRows, barCol: m.width - 1,
		barOK: barRows > 0 && m.width > 1,
	}
	if hintRow >= 0 && hintRow < len(frame) {
		m.hit.scrollRow = hintRow
		m.hit.scrollWidth = ansi.StringWidth(frame[hintRow])
		m.hit.scrollOK = true
	}
	if statusRow < 0 || statusRow >= len(frame) {
		return
	}
	row := statusRow
	_, _, badge, ok := ui.SplitModeSegment(m.statsProviderInfo)
	if !ok {
		return
	}
	// The segment is drawn as "mode:x" at the end of the rule: the whole label
	// is the button, and it must fit the row or nothing would be clickable.
	badgeWidth := ansi.StringWidth(badge)
	if badgeWidth <= 0 || badgeWidth > ansi.StringWidth(ansi.Strip(frame[row])) {
		return
	}
	m.hit.modeRow = row
	m.hit.modeWidth = badgeWidth
	m.hit.modeCol = ansi.StringWidth(ansi.Strip(frame[row])) - badgeWidth
	m.hit.modeOK = true
}
