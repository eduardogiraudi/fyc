package main

import (
	"strings"
	"testing"

	"fyc/ui"

	"github.com/charmbracelet/x/ansi"
)

// The generating hint is not a still line: it carries the spinner glyph and its
// colour sweeps with the frame, so a turn that has not produced a token yet
// still reads as work in progress.
func TestGeneratingHintAnimates(t *testing.T) {
	forceTrueColor(t)
	m := generatingModel(t)

	frame := m.View()
	plain := ansi.Strip(frame)
	if !strings.Contains(plain, "generating… /commands still run") {
		t.Fatalf("the hint is missing from the frame:\n%s", plain)
	}
	glyph := ansi.Strip(ui.SpinnerFrame(m.spinnerFrame))
	if !strings.Contains(plain, glyph+" generating…") {
		t.Fatalf("the hint does not start with the spinner frame %q:\n%s", glyph, plain)
	}

	// A tick advances the spinner and keeps the animation alive for as long as
	// the turn is in flight, even with no tool or patch to show.
	next, cmd := m.Update(ui.SpinnerTickMsg{})
	m = next.(chatModel)
	if cmd == nil {
		t.Fatal("the hint stopped ticking while the turn is still running")
	}
	if m.spinnerFrame == 0 {
		t.Fatal("the tick did not advance the frame, so the hint cannot move")
	}
	if again := m.View(); again == frame {
		t.Fatalf("the hint did not change between two frames:\n%s", ansi.Strip(again))
	}
}

// Nothing animates once the turn is over: the hint is gone and the ticker stops
// with it instead of repainting the frame forever.
func TestGeneratingHintStopsWithTheTurn(t *testing.T) {
	forceTrueColor(t)
	m := generatingModel(t)
	m.generating = false

	next, cmd := m.Update(ui.SpinnerTickMsg{})
	m = next.(chatModel)
	if cmd != nil {
		t.Fatal("the chat keeps ticking with nothing left to animate")
	}
	if m.spinnerTickScheduled {
		t.Fatal("the tick stayed scheduled after the turn ended")
	}
	if plain := ansi.Strip(m.View()); strings.Contains(plain, "generating…") {
		t.Fatalf("the hint outlived the turn:\n%s", plain)
	}
}
