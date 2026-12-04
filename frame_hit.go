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

// recordHit stores where the clickable parts of the frame landed: frame is the
// rows altScreenView is about to return, hintRow the row of the "rows below"
// hint and statusRow the row of the provider/mode line (-1 for either when the
// part is not on screen). inputRow is the first row of the input bar and
// inputRows how many rows it drew; inputRow can be negative when clipping hides
// its head.
func (m chatModel) recordHit(frame []string, hintRow, statusRow, inputRow, inputRows int) {
	if m.hit == nil {
		return
	}
	*m.hit = frameHit{inputRow: inputRow, inputRows: inputRows, inputOK: m.modal == nil}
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
