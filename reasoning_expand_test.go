package main

import (
	"strings"
	"testing"

	"fuckyourcli/ui"

	"github.com/charmbracelet/x/ansi"
)

// The reasoning trace of a finished turn is a button: the group lists the
// thought, the thought unfolds the whole text, and collapsing puts it back.
func TestFinishedReasoningExpandsOnAClick(t *testing.T) {
	m := newChatModel(nil, nil, nil, nil)
	m.width, m.height = 80, 24
	m.enableAltScreen(nil)

	next, _ := m.Update(ui.StreamReasoningMsg{Delta: "first thought\nsecond thought\nthird thought"})
	m = next.(chatModel)
	next, _ = m.Update(ui.StreamTextMsg{Token: "answer"})
	m = next.(chatModel)

	view := ansi.Strip(m.View())
	if !strings.Contains(view, "❖ thought · click to expand") {
		t.Fatalf("the trace is not part of a collapsed group:\n%s", view)
	}
	if strings.Contains(view, "second thought") {
		t.Fatalf("the trace is already visible before the click:\n%s", view)
	}

	m = clickRow(t, m, "❖ thought")
	view = ansi.Strip(m.View())
	if !strings.Contains(view, "❖ reasoned for") || !strings.Contains(view, "click to expand") {
		t.Fatalf("the open group does not list the trace:\n%s", view)
	}
	if strings.Contains(view, "second thought") {
		t.Fatalf("opening the group already showed the trace:\n%s", view)
	}

	m = clickRow(t, m, "❖ reasoned for")
	if m.transcript.selActive {
		t.Fatal("the click started a text selection instead of expanding")
	}
	view = ansi.Strip(m.View())
	for _, want := range []string{"first thought", "second thought", "third thought"} {
		if !strings.Contains(view, want) {
			t.Fatalf("the unfolded trace is missing %q:\n%s", want, view)
		}
	}

	m = clickRow(t, m, "reasoned for")
	if view := ansi.Strip(m.View()); strings.Contains(view, "second thought") {
		t.Fatalf("the fold row did not hide the trace:\n%s", view)
	}
}
