package ui

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// sweepEscape is the SGR sequence the row carries for a palette colour. The
// comparison goes through lipgloss, which is what renders the row: it converts
// the hex by its own table, so the bytes must be the ones it produces.
func sweepEscape(hex string) string {
	prefix, _, _ := strings.Cut(lipgloss.NewStyle().Foreground(lipgloss.Color(hex)).Render("x"), "x")
	return prefix
}

// cellEscape is the colour the row paints one cell with: walking the row and
// keeping the last foreground sequence seen, so the answer is the sequence that
// is in effect on that character.
func cellEscape(row string, cell int) string {
	colour := ""
	col := 0
	for i := 0; i < len(row); {
		if row[i] == 0x1b {
			end := strings.IndexByte(row[i:], 'm')
			if end < 0 {
				break
			}
			if seq := row[i : i+end+1]; strings.HasPrefix(seq, "\x1b[38;2;") {
				colour = seq
			}
			i += end + 1
			continue
		}
		r, size := utf8.DecodeRuneInString(row[i:])
		w := ansi.StringWidth(string(r))
		if cell >= col && cell < col+w {
			return colour
		}
		col += w
		i += size
	}
	return ""
}

// The sweep must never change what the row says: it only recolours it.
func TestSweepTextKeepsTheMessageAndItsWidth(t *testing.T) {
	forceTrueColor(t)
	const message = "generating… /commands still run, ctrl+c to interrupt"
	for phase := 0; phase < 3*DisplayWidth(message); phase++ {
		got := SweepText(message, phase)
		if plain := ansi.Strip(got); plain != message {
			t.Fatalf("phase %d changed the text to %q", phase, plain)
		}
		if width := DisplayWidth(got); width != DisplayWidth(message) {
			t.Fatalf("phase %d changed the width to %d", phase, width)
		}
	}
}

// The colour is a slider: it fills the row from the left, holds it full, drains
// it and rests grey before starting over.
func TestSweepTextFillsThenDrains(t *testing.T) {
	forceTrueColor(t)
	const message = "generating…"
	width := DisplayWidth(message)
	orange := sweepEscape(sweepOrange)
	grey := sweepEscape(sweepGrey)

	if got := cellEscape(SweepText(message, 0), width-1); got != grey {
		t.Fatalf("the sweep starts with the row already painted to its end: %q", got)
	}
	if got := SweepText(message, width-1); !strings.Contains(got, orange) || strings.Contains(got, grey) {
		t.Fatalf("the row is not fully painted at the end of the fill: %q", got)
	}
	if got := SweepText(message, width); !strings.Contains(got, orange) || strings.Contains(got, grey) {
		t.Fatalf("the drain starts by making the row jump: %q", got)
	}
	if got := SweepText(message, 2*width+1); strings.Contains(got, orange) {
		t.Fatalf("the row does not rest grey before the next sweep: %q", got)
	}
}

// Every cell is painted when the slider reaches it, and no cell is painted
// before: the colour travels along the message instead of lighting it up whole.
func TestSweepTextPaintsEachCellInTurn(t *testing.T) {
	forceTrueColor(t)
	const message = "ctrl+c to interrupt"
	width := DisplayWidth(message)
	orange := sweepEscape(sweepOrange)
	for cell := 0; cell < width; cell++ {
		if got := cellEscape(SweepText(message, cell), cell); got != orange {
			t.Fatalf("cell %d is painted %q when the slider reaches it, want the accent", cell, got)
		}
	}
	if got := cellEscape(SweepText(message, 1), width-1); got == orange {
		t.Fatalf("the slider painted a cell it has not reached yet: %q", got)
	}
}

// A wide rune is one cell of the slider per column it occupies, so the sweep
// stays aligned on a message that carries one.
func TestSweepTextCountsWideRunes(t *testing.T) {
	forceTrueColor(t)
	const message = "generating… 日本語"
	if plain := ansi.Strip(SweepText(message, 5)); plain != message {
		t.Fatalf("the sweep rewrote the wide runes to %q", plain)
	}
	if got, want := DisplayWidth(SweepText(message, 5)), DisplayWidth(message); got != want {
		t.Fatalf("the sweep changed the width: %d != %d", got, want)
	}
}
