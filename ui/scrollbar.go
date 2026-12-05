package ui

import (
	"strings"

	xansi "github.com/charmbracelet/x/ansi"
)

// The scrollbar the alt-screen transcript draws in its last column: without it a
// conversation longer than the screen has no visible place to grab, and the
// terminal scrollback is not there to help (the alternate screen has none).
const (
	scrollBarThumb = "█"
	scrollBarTrack = "│"
)

// DrawScrollBar paints the vertical scrollbar in the last cell of rows: the thumb
// covers thumbSize rows starting at thumbStart, every other row carries the
// track. Rows are cut to width-1 first, because the bar is drawn over the content
// and not beside it: reserving a column for it would reflow the whole transcript
// the moment the conversation grew past the screen.
func DrawScrollBar(rows []string, width, thumbStart, thumbSize int) []string {
	if width <= 1 || len(rows) == 0 {
		return rows
	}
	out := make([]string, len(rows))
	for i, row := range rows {
		line := xansi.Truncate(row, width-1, "")
		cell := ScrollBarTrackStyle.Render(scrollBarTrack)
		if i >= thumbStart && i < thumbStart+thumbSize {
			cell = ScrollBarThumbStyle.Render(scrollBarThumb)
		}
		pad := max(0, width-1-DisplayWidth(line))
		// The content is closed before the padding: its own style must not paint
		// the empty cells or the bar.
		out[i] = line + "\x1b[0m" + strings.Repeat(" ", pad) + cell
	}
	return out
}
