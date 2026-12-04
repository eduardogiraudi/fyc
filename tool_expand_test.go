package main

import (
	"fmt"
	"strings"
	"testing"

	"fuckyourcli/types"
	"fuckyourcli/ui"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// expandableModel is an alt-screen chat holding one truncated tool result.
func expandableModel(t *testing.T, height int) chatModel {
	t.Helper()
	m := newChatModel(nil, nil, nil, nil)
	m.width, m.height = 80, height
	m.enableAltScreen(nil)
	m.transcript.Resize(m.width)
	m.transcript.AppendTool(ui.NewToolOutput("read file a.go", "one\ntwo\nthree\nfour", ""))
	m.View()
	return m
}

// clickRow presses the row carrying needle and returns the updated model. The
// row is found in the frame that is actually drawn, exactly like the pointer
// would: a control is only clickable where it is on screen.
func clickRow(t *testing.T, m chatModel, needle string) chatModel {
	t.Helper()
	row := rowOf(m.View(), needle)
	if row < 0 {
		t.Fatalf("no %q row in the frame:\n%s", needle, ansi.Strip(m.View()))
	}
	next, _ := m.Update(press(4, row))
	return next.(chatModel)
}

// rowOf returns the frame row containing needle, or -1.
func rowOf(view, needle string) int {
	for i, row := range strings.Split(ansi.Strip(view), "\n") {
		if strings.Contains(row, needle) {
			return i
		}
	}
	return -1
}

// A run of tool calls is one collapsed row, and it opens in two levels: the
// group lists the calls, and each call unfolds its own result.
func TestToolCallsAreGroupedAndExpandInTwoLevels(t *testing.T) {
	m := expandableModel(t, 20)
	view := ansi.Strip(m.View())
	if !strings.Contains(view, "❖ read 1 file · click to expand") {
		t.Fatalf("the run is not a collapsed group:\n%s", view)
	}
	for _, hidden := range []string{"one", "four", "more lines hidden"} {
		if strings.Contains(view, hidden) {
			t.Fatalf("%q is visible before the group is opened:\n%s", hidden, view)
		}
	}

	m = clickRow(t, m, "❖ read 1 file")
	view = ansi.Strip(m.View())
	if !strings.Contains(view, "☉ read file a.go · click to expand") {
		t.Fatalf("the opened group does not list the call:\n%s", view)
	}
	if strings.Contains(view, "one") {
		t.Fatalf("opening the group already showed the result:\n%s", view)
	}

	m = clickRow(t, m, "☉ read file a.go")
	view = ansi.Strip(m.View())
	if !strings.Contains(view, "one") || !strings.Contains(view, "more lines hidden") {
		t.Fatalf("the opened call does not show its result:\n%s", view)
	}
	if strings.Contains(view, "four") {
		t.Fatalf("the hidden rows are visible before the marker is clicked:\n%s", view)
	}

	m = clickRow(t, m, "more lines hidden")
	if m.transcript.selActive {
		t.Fatal("the click started a text selection instead of expanding")
	}
	view = ansi.Strip(m.View())
	if !strings.Contains(view, "four") || !strings.Contains(view, "collapse 2 lines") {
		t.Fatalf("the marker did not expand the result:\n%s", view)
	}

	m = clickRow(t, m, "collapse 2 lines")
	if view := ansi.Strip(m.View()); strings.Contains(view, "four") {
		t.Fatalf("the collapse row did not hide the result again:\n%s", view)
	}

	// Folding the call back leaves the group open and the result hidden.
	m = clickRow(t, m, "☉ read file a.go")
	if view := ansi.Strip(m.View()); strings.Contains(view, "more lines hidden") {
		t.Fatalf("folding the call kept its body on screen:\n%s", view)
	}
	// The group's own row closes everything at once.
	m = clickRow(t, m, "❖ read 1 file")
	if view := ansi.Strip(m.View()); strings.Contains(view, "read file a.go") {
		t.Fatalf("collapsing the group kept its entries:\n%s", view)
	}
}

// A row that is not a control keeps behaving like plain text: the press starts
// a drag selection.
func TestClickOnPlainTranscriptRowStillSelects(t *testing.T) {
	m := expandableModel(t, 20)
	m = clickRow(t, m, "❖ read 1 file")
	m = clickRow(t, m, "☉ read file a.go")
	row := rowOf(m.View(), "one")
	if row < 0 {
		t.Fatalf("the result row is not on screen:\n%s", ansi.Strip(m.View()))
	}
	next, _ := m.Update(press(4, row))
	m = next.(chatModel)
	if !m.transcript.selActive {
		t.Fatal("a press on plain output must start a selection")
	}
}

// A control row lights up under the pointer, and only its own row does.
func TestHoverHighlightsTheExpandableRow(t *testing.T) {
	forceTrueColor(t)
	m := expandableModel(t, 20)
	plain := m.View()
	marker := rowOf(m.View(), "click to expand")

	next, _ := m.Update(motion(4, marker))
	m = next.(chatModel)
	if !m.transcript.hoverActive {
		t.Fatal("the group row is not hovered")
	}
	hovered := m.View()
	if hovered == plain {
		t.Fatal("the group row did not change under the pointer")
	}
	if !strings.Contains(strings.Split(hovered, "\n")[marker], "38;2;255;255;255") {
		t.Fatalf("the group row is not white under the pointer: %q", strings.Split(hovered, "\n")[marker])
	}

	// Once open, an entry's own body row is plain: the highlight goes away.
	m = clickRow(t, m, "❖ read 1 file")
	m = clickRow(t, m, "☉ read file a.go")
	before := m.View()
	next, _ = m.Update(motion(4, rowOf(m.View(), "one")))
	m = next.(chatModel)
	if m.transcript.hoverActive {
		t.Fatal("a plain row stayed highlighted")
	}
	if m.View() != before {
		t.Fatal("the control kept its highlight after the pointer left")
	}
}

// The control is only the cells the hover highlight paints: the empty part of
// the row to its right neither highlights nor toggles.
func TestControlRowIsOnlyActiveOverItsText(t *testing.T) {
	m := expandableModel(t, 20)
	marker := rowOf(m.View(), "click to expand")
	if marker < 0 {
		t.Fatalf("no marker in the frame:\n%s", m.View())
	}
	width := ansi.StringWidth(strings.Split(ansi.Strip(m.View()), "\n")[marker])
	if width >= m.width-2 {
		t.Fatalf("marker row spans the whole line (%d cols), nothing to test", width)
	}

	next, _ := m.Update(motion(width+2, marker))
	m = next.(chatModel)
	if m.transcript.hoverActive {
		t.Fatal("the empty cells right of the marker are hovered")
	}
	next, _ = m.Update(press(width+2, marker))
	m = next.(chatModel)
	if strings.Contains(ansi.Strip(m.View()), "read file a.go") {
		t.Fatal("a click right of the summary expanded the group")
	}

	next, _ = m.Update(motion(width-1, marker))
	m = next.(chatModel)
	if !m.transcript.hoverActive {
		t.Fatal("the last cell of the summary is not hovered")
	}
	next, _ = m.Update(press(width-1, marker))
	m = next.(chatModel)
	if !strings.Contains(ansi.Strip(m.View()), "read file a.go") {
		t.Fatal("a click on the summary text did not expand the group")
	}
}

// A replayed tool result keeps the marker: the resumed chat shows the same
// clickable row the live one had.
func TestReplayedToolOutputStaysExpandable(t *testing.T) {
	var seed []ui.SeedBlock
	ui.SetPreProgramBlockSink(func(b ui.SeedBlock) { seed = append(seed, b) })
	defer ui.SetPreProgramBlockSink(nil)

	// At start-up the chat has no sink yet: the block must still reach the seed.
	s := &ChatSession{}
	writeSessionToolResult(s, types.Message{
		Role:       "tool",
		Name:       "read",
		Content:    "one\ntwo\nthree\nfour",
		ToolDetail: " first\n-second\n+TWO",
	}, types.ToolCall{Function: types.ToolCallFunction{Name: "read"}}, 80)

	if len(seed) != 1 || seed[0].Tool == nil {
		t.Fatalf("replay seed = %#v, want one expandable block", seed)
	}
	m := newChatModel(nil, nil, nil, nil)
	m.width, m.height = 80, 20
	m.enableAltScreenBlocks(seed)
	m.transcript.Resize(m.width)
	m.View()
	if view := ansi.Strip(m.View()); !strings.Contains(view, "❖ read 1 file") {
		t.Fatalf("the replayed call is not grouped:\n%s", view)
	}
	m = clickRow(t, m, "❖ read 1 file")
	m = clickRow(t, m, "read the file")
	view := ansi.Strip(m.View())
	for _, want := range []string{"more lines hidden", "show changed lines"} {
		if !strings.Contains(view, want) {
			t.Fatalf("replayed block is missing %q:\n%s", want, view)
		}
	}
}

// The live path keeps the whole result in the transcript, and the expansion
// survives a resize (the block is re-rendered, not frozen at the old width).
func TestLiveToolOutputStaysExpandableAcrossResize(t *testing.T) {
	m := newChatModel(nil, nil, nil, nil)
	m.width, m.height = 80, 24
	m.enableAltScreen(nil)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = next.(chatModel)
	next, _ = m.Update(ui.StreamToolOutputMsg{
		Label:  "patched file a.go",
		Result: "updated (+1 -1 lines)\nnew anchors:\nk7fwd§two",
		Detail: " first\n-second\n+TWO",
	})
	m = next.(chatModel)
	m = clickRow(t, m, "❖ edited 1 file")
	m = clickRow(t, m, "patched file a.go")
	if view := ansi.Strip(m.View()); !strings.Contains(view, "show changed lines") {
		t.Fatalf("live tool output lost its detail control:\n%s", view)
	}

	m = clickRow(t, m, "show changed lines")
	if view := ansi.Strip(m.View()); !strings.Contains(view, "+TWO") {
		t.Fatalf("the click did not show the changed lines:\n%s", view)
	}

	next, _ = m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	m = next.(chatModel)
	if view := ansi.Strip(m.View()); !strings.Contains(view, "+TWO") {
		t.Fatalf("the resize collapsed the open detail:\n%s", view)
	}
}

// Expanding a block the reader had scrolled back to must not jump the window:
// the revealed rows land where the clicked row was, and the rows above stay put.
func TestExpandingAScrolledBackBlockKeepsTheWindowInPlace(t *testing.T) {
	m := newChatModel(nil, nil, nil, nil)
	m.width, m.height = 80, 16
	m.enableAltScreen(nil)
	m.transcript.Resize(m.width)
	for i := 0; i < 5; i++ {
		m.printCmd(fmt.Sprintf("intro-%02d", i))
	}
	m.transcript.AppendTool(ui.NewToolOutput("read file a.go", "one\ntwo\nthree\nfour", ""))
	for i := 0; i < 40; i++ {
		m.printCmd(fmt.Sprintf("line-%02d", i))
	}
	m.View()
	// Scroll back until the group is on screen, in the middle of it.
	for i := 0; i < 60 && rowOf(m.View(), "❖ read 1 file") < 2; i++ {
		m.transcript.ScrollUp(1)
	}
	m = clickRow(t, m, "❖ read 1 file")
	marker := rowOf(m.View(), "read file a.go")
	if marker < 1 {
		t.Fatalf("the call row is not on screen (row %d):\n%s", marker, ansi.Strip(m.View()))
	}
	before := strings.Split(ansi.Strip(m.View()), "\n")

	next, _ := m.Update(press(4, marker))
	m = next.(chatModel)
	after := strings.Split(ansi.Strip(m.View()), "\n")

	if !strings.Contains(after[marker], "click to fold") || !strings.Contains(after[marker+1], "one") {
		t.Fatalf("the revealed rows did not open under the clicked one: %q / %q", after[marker], after[marker+1])
	}
	for i := 0; i < marker; i++ {
		if before[i] != after[i] {
			t.Fatalf("row %d moved: %q -> %q", i, before[i], after[i])
		}
	}
}

// A resize re-renders the group at the new width: the levels the reader opened
// stay open, and nothing is drawn wider than the terminal.
func TestGroupExpansionSurvivesResize(t *testing.T) {
	m := expandableModel(t, 24)
	m = clickRow(t, m, "❖ read 1 file")
	m = clickRow(t, m, "☉ read file a.go")
	if view := ansi.Strip(m.View()); !strings.Contains(view, "one") {
		t.Fatalf("the call did not unfold:\n%s", view)
	}

	next, _ := m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	m = next.(chatModel)
	view := m.View()
	for _, row := range strings.Split(view, "\n") {
		if w := ansi.StringWidth(row); w > 40 {
			t.Fatalf("row is %d cells wide after the resize: %q", w, ansi.Strip(row))
		}
	}
	plain := ansi.Strip(view)
	if !strings.Contains(plain, "click to fold") || !strings.Contains(plain, "one") {
		t.Fatalf("the resize collapsed what the reader had opened:\n%s", plain)
	}
}
