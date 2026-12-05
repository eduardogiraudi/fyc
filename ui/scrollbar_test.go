package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// The bar is drawn over the content, so a row is never wider than the terminal
// and the frame keeps the width it was laid out with.
func TestDrawScrollBarKeepsTheRowWidth(t *testing.T) {
	forceTrueColor(t)
	rows := []string{
		"a plain row",
		TitleStyle.Render("an accented row that is far too long for the width"),
		"",
	}
	out := DrawScrollBar(rows, 20, 0, 1)
	if len(out) != len(rows) {
		t.Fatalf("the bar changed the number of rows: %d != %d", len(out), len(rows))
	}
	for i, row := range out {
		if width := DisplayWidth(row); width != 20 {
			t.Fatalf("row %d is %d cells wide, want 20: %q", i, width, row)
		}
	}
}

// The thumb marks where the reader is in the conversation and the track shows
// how much is left, so the two must never be confused with each other.
func TestDrawScrollBarThumbAndTrack(t *testing.T) {
	forceTrueColor(t)
	rows := make([]string, 6)
	out := DrawScrollBar(rows, 10, 2, 3)
	for i, row := range out {
		plain := ansi.Strip(row)
		want := scrollBarTrack
		if i >= 2 && i < 5 {
			want = scrollBarThumb
		}
		if !strings.HasSuffix(plain, want) {
			t.Fatalf("row %d ends with %q, want the %q cell", i, plain, want)
		}
	}
}

// The row's own style must not run into the bar: the content is closed before
// the empty cells, so a coloured transcript row cannot paint the thumb.
func TestDrawScrollBarClosesTheContentStyle(t *testing.T) {
	forceTrueColor(t)
	out := DrawScrollBar([]string{TitleStyle.Render("red")}, 12, 0, 1)
	row := out[0]
	bar := ScrollBarThumbStyle.Render(scrollBarThumb)
	if idx := strings.Index(row, bar); idx < 0 {
		t.Fatalf("the row carries no thumb: %q", row)
	} else if !strings.Contains(row[:idx], "\x1b[0m") {
		t.Fatalf("the content style is still open under the bar: %q", row)
	}
}

// A terminal too narrow for a bar (or no rows at all) is left untouched.
func TestDrawScrollBarNeedsRoom(t *testing.T) {
	forceTrueColor(t)
	rows := []string{"x"}
	if got := DrawScrollBar(rows, 1, 0, 1); got[0] != "x" {
		t.Fatalf("a one-cell-wide frame grew a bar: %q", got[0])
	}
	if got := DrawScrollBar(nil, 20, 0, 1); len(got) != 0 {
		t.Fatalf("an empty region grew a bar: %q", got)
	}
}
