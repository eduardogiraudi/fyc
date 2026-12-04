package main

import (
	"strings"
	"testing"

	"fuckyourcli/ui"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// groupModel is an alt-screen chat with nothing in it yet.
func groupModel(t *testing.T) chatModel {
	t.Helper()
	m := newChatModel(nil, nil, nil, nil)
	m.width, m.height = 80, 20
	m.enableAltScreen(nil)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	return next.(chatModel)
}

func (m chatModel) feed(t *testing.T, msgs ...tea.Msg) chatModel {
	t.Helper()
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		m = next.(chatModel)
	}
	return m
}

// What the run is doing right now is named on the heading of its group: a short
// phrase, never the command line, and never a line of its own beside the group.
func TestRunningCallIsAPlaceholderOnTheGroupHeading(t *testing.T) {
	m := groupModel(t)
	m = m.feed(t, ui.StreamToolStartMsg{Label: "running 'go build'"})
	view := ansi.Strip(m.View())
	if strings.Contains(view, "go build") || strings.Contains(view, "go test") {
		t.Fatalf("the command line leaked into the frame:\n%s", view)
	}
	if !strings.HasPrefix(view, "running command") {
		t.Fatalf("the call is not the heading of its group:\n%s", view)
	}
	if len(m.transcript.blocks) != 1 {
		t.Fatalf("the announcement took %d blocks", len(m.transcript.blocks))
	}

	// The result replaces the placeholder in the same block.
	m = m.feed(t, ui.StreamSpinnerStartMsg{Label: "running 'go build'"}, ui.StreamToolOutputMsg{Label: "ran 'go build'", Result: "ok"})
	view = ansi.Strip(m.View())
	if strings.Contains(view, "running command") {
		t.Fatalf("the group still says something is running:\n%s", view)
	}
	if !strings.Contains(view, "❖ ran 1 command · click to expand") {
		t.Fatalf("the result did not become the group's heading:\n%s", view)
	}
	if len(m.transcript.blocks) != 1 {
		t.Fatalf("the run took %d blocks", len(m.transcript.blocks))
	}

	// The next call puts the placeholder back on the same heading, which keeps
	// saying what the run has done so far.
	m = m.feed(t, ui.StreamToolStartMsg{Label: "patching a.go"}, ui.StreamSpinnerStartMsg{Label: "patching a.go"})
	view = ansi.Strip(m.View())
	lines := strings.Split(view, "\n")
	if !strings.Contains(lines[0], "ran 1 command") || !strings.Contains(lines[0], "patching file") {
		t.Fatalf("the running call is not on the group's heading:\n%s", view)
	}
	if strings.Contains(view, "a.go") {
		t.Fatalf("the call's arguments are drawn on the heading:\n%s", view)
	}
	if strings.Contains(view, "│ ") {
		t.Fatalf("a collapsed group listed its rows:\n%s", view)
	}

	m = m.feed(t, ui.StreamSpinnerStopMsg{}, ui.StreamToolOutputMsg{Label: "patched a.go", Result: "updated (+1 -1 lines)"})
	view = ansi.Strip(m.View())
	if !strings.Contains(view, "❖ ran 1 command, edited 1 file · click to expand") {
		t.Fatalf("the second result did not join the group:\n%s", view)
	}
	if len(m.transcript.blocks) != 1 {
		t.Fatalf("the run split into %d blocks", len(m.transcript.blocks))
	}
}

// A trace still being produced is work in progress too: the heading carries the
// placeholder and the trace unfolds inside the list, where it becomes a thought.
func TestLiveReasoningStaysInsideTheGroup(t *testing.T) {
	m := groupModel(t)
	m = m.feed(t, ui.StreamToolOutputMsg{Label: "ran 'go build'", Result: "ok"})
	m = m.feed(t, ui.StreamReasoningMsg{Delta: "first thought\nsecond thought"})

	view := ansi.Strip(m.View())
	lines := strings.Split(view, "\n")
	if !strings.Contains(lines[0], "ran 1 command") || !strings.Contains(lines[0], "reasoning") {
		t.Fatalf("the trace is not announced on the group's heading:\n%s", view)
	}
	for _, hidden := range []string{"I am thinking", "first thought", "second thought"} {
		if strings.Contains(view, hidden) {
			t.Fatalf("%q leaked out of the collapsed group:\n%s", hidden, view)
		}
	}

	m = clickRow(t, m, "❖ ran 1 command")
	view = ansi.Strip(m.View())
	row := rowOf(m.View(), "first thought")
	if row < 0 {
		t.Fatalf("the opened group does not show the live trace:\n%s", view)
	}
	if rowOf(m.View(), "collapse") < rowOf(m.View(), "second thought") {
		t.Fatalf("the live trace is not part of the open list:\n%s", view)
	}

	// Finished, the trace becomes the thought of the same run.
	m = clickRow(t, m, "❖ ran 1 command")
	m = m.feed(t, ui.StreamTextMsg{Token: "answer"})
	view = ansi.Strip(m.View())
	if strings.Contains(view, "second thought") || strings.Contains(view, "reasoning") {
		t.Fatalf("the finished trace is still drawn live:\n%s", view)
	}
	if !strings.Contains(view, "❖ ran 1 command, thought · click to expand") {
		t.Fatalf("the trace did not become a thought of the group:\n%s", view)
	}
}

// An interrupted turn takes its announcement away: nothing of the call that never
// finished survives, and no empty group is left behind.
func TestInterruptedCallLeavesNoPhantomRow(t *testing.T) {
	m := groupModel(t)
	m = m.feed(t, ui.StreamToolStartMsg{Label: "running 'sleep 100'"})
	if view := ansi.Strip(m.View()); !strings.Contains(view, "running command") {
		t.Fatalf("the call is not announced on the heading:\n%s", view)
	}
	m = m.feed(t, ui.StreamInterruptMsg{}, ui.StreamSpinnerStopMsg{})
	view := ansi.Strip(m.View())
	for _, gone := range []string{"sleep 100", "tool calls", "❖", "running command"} {
		if strings.Contains(view, gone) {
			t.Fatalf("%q survived the interruption:\n%s", gone, view)
		}
	}
	if len(m.transcript.blocks) != 0 {
		t.Fatalf("the interrupted call left a block: %d blocks", len(m.transcript.blocks))
	}
}

// An open group shows the work in progress too, not only the results: the call
// that is running is an entry of the list, with the label it announced, while the
// collapsed heading keeps its one phrase.
func TestOpenGroupShowsTheRunningCall(t *testing.T) {
	m := groupModel(t)
	m = m.feed(t, ui.StreamToolOutputMsg{Label: "ran 'go build'", Result: "ok"})
	m = clickRow(t, m, "❖ ran 1 command")
	m = m.feed(t, ui.StreamToolStartMsg{Label: "running 'go test ./...'"})

	view := ansi.Strip(m.View())
	live := rowOf(m.View(), "go test ./...")
	if live < 0 {
		t.Fatalf("the open group does not show what is running:\n%s", view)
	}
	if live < rowOf(m.View(), "ran 'go build'") {
		t.Fatalf("the running call is not last in the list:\n%s", view)
	}
	if rowOf(m.View(), "collapse") < live {
		t.Fatalf("the running call is outside the open list:\n%s", view)
	}

	// Folded, the run is a heading again: neither the call nor its arguments.
	m = clickRow(t, m, "❖ ran 1 command")
	view = ansi.Strip(m.View())
	if strings.Contains(view, "go test") {
		t.Fatalf("the collapsed group kept the running call:\n%s", view)
	}
	if !strings.Contains(view, "running command") {
		t.Fatalf("the collapsed group lost its heading:\n%s", view)
	}
}

// Unfolding the run also gives the live trace its heading back: the trace is
// announced by the "I am thinking" row, which only exists inside the open list
// once a group is collecting the run.
func TestOpenGroupKeepsTheThinkingHeading(t *testing.T) {
	m := groupModel(t)
	m = m.feed(t, ui.StreamToolOutputMsg{Label: "ran 'go build'", Result: "ok"})
	m = m.feed(t, ui.StreamReasoningMsg{Delta: "first thought\nsecond thought"})

	// Collapsed: nothing of the trace, not even its label.
	view := ansi.Strip(m.View())
	for _, hidden := range []string{"I am thinking", "first thought"} {
		if strings.Contains(view, hidden) {
			t.Fatalf("%q leaked out of the collapsed group:\n%s", hidden, view)
		}
	}

	m = clickRow(t, m, "❖ ran 1 command")
	view = ansi.Strip(m.View())
	label := rowOf(m.View(), "I am thinking...")
	if label < 0 {
		t.Fatalf("the open group lost the trace's heading:\n%s", view)
	}
	if trace := rowOf(m.View(), "first thought"); trace <= label {
		t.Fatalf("the trace is not under its heading:\n%s", view)
	}
	if rowOf(m.View(), "collapse") < rowOf(m.View(), "second thought") {
		t.Fatalf("the live trace is outside the open list:\n%s", view)
	}
}
