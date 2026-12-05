package ui

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"
	xansi "github.com/charmbracelet/x/ansi"
)

// The sweep paints the generating hint: the message starts grey and turns into
// the CLI's orange as the slider passes over it, so a wait that lasts reads as
// work in progress instead of a still line.
const (
	sweepGrey   = "#4e4e4e" // xterm 239, the grey DimStyle renders text with
	sweepOrange = "#fc8403" // the CLI accent (TitleStyle, BarStyle, the spinner)
	sweepRamp   = 3         // cells of blend at the edge, so the slider glides
	sweepHold   = 8         // ticks the drained row rests before starting over
)

// SweepText renders text as the slider the generating hint shows: the cells the
// sweep has already crossed keep the CLI's orange, the ones ahead of it stay
// grey, and the edge between the two blends over a few cells. The second half of
// the cycle drains the colour from the left, because a row that snapped back to
// grey under the reader's eyes would read as a flicker rather than a loop.
// phase advances the sweep by one cell: pass a counter that ticks with the
// spinner.
func SweepText(text string, phase int) string {
	width := DisplayWidth(text)
	if width <= 0 {
		return text
	}
	if phase < 0 {
		phase = -phase
	}
	p := phase % (2*width + sweepHold)

	var b strings.Builder
	var run strings.Builder
	runColour := ""
	flush := func() {
		if run.Len() == 0 {
			return
		}
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(runColour)).Render(run.String()))
		run.Reset()
	}
	cell := 0
	for _, r := range text {
		fill := 0.0
		switch {
		case p < width:
			fill = sweepClamp01(float64(p-cell+sweepRamp) / sweepRamp)
		case p < 2*width:
			fill = sweepClamp01(float64(cell-(p-width)+sweepRamp) / sweepRamp)
		}
		colour := sweepColour(fill)
		if colour != runColour {
			flush()
			runColour = colour
		}
		run.WriteRune(r)
		cell += xansi.StringWidth(string(r))
	}
	flush()
	return b.String()
}

// sweepColour is the shade of a cell filled by fill (0 grey, 1 orange).
// Quantised to the ramp, so a row is a handful of SGR sequences and not one per
// character.
func sweepColour(fill float64) string {
	step := int(math.Round(fill * sweepRamp))
	switch {
	case step <= 0:
		return sweepGrey
	case step >= sweepRamp:
		return sweepOrange
	}
	return sweepMix(sweepGrey, sweepOrange, float64(step)/sweepRamp)
}

func sweepMix(from, to string, t float64) string {
	r1, g1, b1 := parseHex(from)
	r2, g2, b2 := parseHex(to)
	mix := func(a, b uint8) uint8 {
		return uint8(math.Round(float64(a) + (float64(b)-float64(a))*t))
	}
	return fmt.Sprintf("#%02x%02x%02x", mix(r1, r2), mix(g1, g2), mix(b1, b2))
}

func sweepClamp01(f float64) float64 {
	return math.Max(0, math.Min(1, f))
}
