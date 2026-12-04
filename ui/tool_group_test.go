package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// rowWith returns the index of the row carrying needle, or -1.
func rowWith(rows []string, needle string) int {
	for i, row := range rows {
		if strings.Contains(ansi.Strip(row), needle) {
			return i
		}
	}
	return -1
}

func controlAt(controls []BlockControl, row int) (BlockControl, bool) {
	for _, c := range controls {
		if c.Row == row {
			return c, true
		}
	}
	return BlockControl{}, false
}

// The collapsed group is one row that says what the run did, in the order it did
// it, and the entries stay out of the transcript until it is opened.
func TestToolGroupSummarisesTheRun(t *testing.T) {
	g := NewToolGroup()
	g.Add(NewToolOutput("patched file a.go", "updated (+1 -0 lines)", ""))
	g.Add(NewToolOutput("patched file b.go", "updated (+0 -1 lines)", ""))
	g.Add(NewReasoningBlock("reasoned for 2.1s", "a thought"))
	g.Add(NewToolOutput("ran 'go build ./...'", "ok", ""))

	rows, controls := g.Rows(80)
	if len(rows) != 1 {
		t.Fatalf("collapsed group = %d rows, want exactly one:\n%s", len(rows), strings.Join(rows, "\n"))
	}
	view := ansi.Strip(rows[0])
	if !strings.Contains(view, "edited 2 files, thought, ran 1 command · click to expand") {
		t.Fatalf("summary = %q", view)
	}
	if len(controls) != 1 || controls[0].Row != 0 || controls[0].ID != ControlExpandResult {
		t.Fatalf("controls = %#v, want the summary row only", controls)
	}
	if controls[0].Width != ansi.StringWidth(rows[0]) {
		t.Fatalf("control spans %d of %d cells", controls[0].Width, ansi.StringWidth(rows[0]))
	}

	if !g.Toggle(controls[0].ID) {
		t.Fatal("the summary row did not open the group")
	}
	rows, controls = g.Rows(80)
	view = ansi.Strip(strings.Join(rows, "\n"))
	for _, want := range []string{"patched file a.go", "patched file b.go", "reasoned for 2.1s", "go build"} {
		if !strings.Contains(view, want) {
			t.Fatalf("the open list is missing %q:\n%s", want, ansi.Strip(strings.Join(rows, "\n")))
		}
	}
	if strings.Contains(view, "a thought") {
		t.Fatalf("opening the group unfolded a trace:\n%s", ansi.Strip(strings.Join(rows, "\n")))
	}
}

// A failed call is counted in the summary and keeps its own icon in the list.
func TestToolGroupCountsFailures(t *testing.T) {
	g := NewToolGroup()
	g.Add(NewToolOutput("failed to read a.go", "error: no such file", ""))
	rows, _ := g.Rows(80)
	view := ansi.Strip(rows[0])
	if !strings.Contains(view, "read 1 file, 1 failed") {
		t.Fatalf("summary = %q", view)
	}

	g.Toggle(ControlExpandResult)
	rows, _ = g.Rows(80)
	if row := rowWith(rows, "failed to read a.go"); row < 0 || !strings.Contains(ansi.Strip(rows[row]), "✗") {
		t.Fatalf("the failed call is not marked in the list:\n%s", ansi.Strip(strings.Join(rows, "\n")))
	}
}

// Every level keeps its own click target: the fold row, the call, and the
// controls the call issues itself (the changed-lines marker).
func TestToolGroupNestsTwoLevelsOfControls(t *testing.T) {
	tool := NewToolOutput("patched file a.go", "updated (+3 -1 lines)", " one\n-two\n+three")
	g := NewToolGroup()
	g.Add(tool)
	g.Add(NewToolOutput("ran 'true'", "", ""))
	if !g.Toggle(ControlExpandResult) {
		t.Fatal("the group did not open")
	}

	rows, controls := g.Rows(80)
	call := rowWith(rows, "patched file a.go")
	c, ok := controlAt(controls, call)
	if !ok || c.ID != groupChildStride+groupFoldOpen {
		t.Fatalf("the call row is not its own control: row %d, controls %#v", call, controls)
	}

	if !g.Toggle(c.ID) {
		t.Fatal("clicking the call did not unfold it")
	}
	rows, controls = g.Rows(80)
	detail := rowWith(rows, "show changed lines")
	c, ok = controlAt(controls, detail)
	if !ok || c.ID != groupChildStride+groupChildControl+ControlOpenDetail {
		t.Fatalf("the call's own control lost its id: row %d, controls %#v", detail, controls)
	}
	if !g.Toggle(c.ID) || !tool.detailOpen {
		t.Fatal("the call's own control did not reach the tool output")
	}
	rows, _ = g.Rows(80)
	if rowWith(rows, "+three") < 0 {
		t.Fatalf("the changed lines are not drawn:\n%s", ansi.Strip(strings.Join(rows, "\n")))
	}

	// The call row folds it back without touching the tool's own state.
	c, _ = controlAt(controls, rowWith(rows, "patched file a.go"))
	if !g.Toggle(c.ID) {
		t.Fatal("the call row did not fold the entry")
	}
	rows, _ = g.Rows(80)
	if rowWith(rows, "+three") >= 0 {
		t.Fatalf("folding the entry kept its body:\n%s", ansi.Strip(strings.Join(rows, "\n")))
	}
	if !tool.detailOpen {
		t.Fatal("folding the entry dropped the tool's own open state")
	}
}

// An entry with nothing to reveal is plain text, not a button that would open
// onto nothing.
func TestToolGroupDoesNotOfferAnEmptyUnfold(t *testing.T) {
	g := NewToolGroup()
	g.Add(NewToolOutput("ran 'true'", "  \n", ""))
	g.Toggle(ControlExpandResult)
	rows, controls := g.Rows(80)
	if row := rowWith(rows, "ran 'true'"); row < 0 || !strings.Contains(ansi.Strip(rows[row]), "ran 'true'") {
		t.Fatalf("the call is missing:\n%s", ansi.Strip(strings.Join(rows, "\n")))
	}
	if _, ok := controlAt(controls, rowWith(rows, "ran 'true'")); ok {
		t.Fatal("an empty call was drawn as a button")
	}
}

// The pointer highlight paints exactly the control row, and an entry's own
// control keeps its own highlight.
func TestToolGroupHoverPaintsTheHoveredRow(t *testing.T) {
	forceTrueColor(t)
	g := NewToolGroup()
	g.Add(NewToolOutput("patched file a.go", "updated (+3 -1 lines)", " one\n-two\n+three"))
	g.Toggle(ControlExpandResult)
	plain, _ := g.Rows(80)

	if !g.SetHover(groupChildStride + groupFoldOpen) {
		t.Fatal("hovering the call row changed nothing")
	}
	rows, _ := g.Rows(80)
	if rows[0] != plain[0] {
		t.Fatal("the summary row changed with the pointer on a call")
	}
	if rows[rowWith(rows, "patched file a.go")] == plain[rowWith(plain, "patched file a.go")] {
		t.Fatal("the hovered call row did not change")
	}
	if !strings.Contains(rows[rowWith(rows, "patched file a.go")], "38;2;255;255;255") {
		t.Fatalf("the hovered row is not white: %q", rows[rowWith(rows, "patched file a.go")])
	}
	// An entry's own control is painted by the entry: the highlight must reach it
	// and leave it again.
	g.Toggle(groupChildStride + groupFoldOpen)
	rows, controls := g.Rows(80)
	detail, ok := controlAt(controls, rowWith(rows, "show changed lines"))
	if !ok {
		t.Fatalf("no changed-lines control: %#v", controls)
	}
	if !g.SetHover(detail.ID) {
		t.Fatal("hovering the call's own control changed nothing")
	}
	rows, _ = g.Rows(80)
	if row := rowWith(rows, "show changed lines"); row < 0 || !strings.Contains(rows[row], "38;2;255;255;255") {
		t.Fatalf("the call's own control is not white: %q", rows[row])
	}
	if !g.SetHover(-1) {
		t.Fatal("clearing the hover reported no change")
	}
	rows, _ = g.Rows(80)
	if row := rowWith(rows, "show changed lines"); strings.Contains(rows[row], "38;2;255;255;255") {
		t.Fatalf("the call's own control kept its highlight: %q", rows[row])
	}
	if row := rowWith(rows, "patched file a.go"); row < 0 || strings.Contains(rows[row], "38;2;255;255;255") {
		t.Fatalf("the call row kept a highlight: %q", rows[row])
	}
}

// A summary longer than the frame wraps over rows instead of being cut, and only
// the last of them is the button.
func TestToolGroupWrapsTheSummary(t *testing.T) {
	g := NewToolGroup()
	for i := 0; i < 6; i++ {
		g.Add(NewToolOutput("patched file a.go", "updated (+1 -1 lines)", ""))
	}
	g.Add(NewReasoningBlock("reasoned for 12s", "a"))
	rows, controls := g.Rows(40)
	if len(rows) < 2 {
		t.Fatalf("the summary did not wrap:\n%s", ansi.Strip(strings.Join(rows, "\n")))
	}
	for _, row := range rows {
		if w := ansi.StringWidth(row); w > 40 {
			t.Fatalf("row is %d cells wide: %q", w, ansi.Strip(row))
		}
		if strings.Contains(row, "…") {
			t.Fatalf("the summary was truncated: %q", ansi.Strip(row))
		}
	}
	if len(controls) != 1 || controls[0].Row != len(rows)-1 {
		t.Fatalf("controls = %#v, want the last summary row only", controls)
	}
	if !strings.Contains(ansi.Strip(rows[len(rows)-1]), "click to expand") {
		t.Fatalf("the hint is not on the clickable row: %q", ansi.Strip(rows[len(rows)-1]))
	}
}

func TestClassifyToolLabel(t *testing.T) {
	cases := map[string]GroupKind{
		"read a.go":                     GroupRead,
		"read the file":                 GroupRead,
		"failed to read a.go":           GroupRead,
		"patched a.go":                  GroupEdit,
		"wrote a.go":                    GroupEdit,
		"moved a.go to b.go":            GroupEdit,
		"created dir/":                  GroupCreate,
		"deleted a.go":                  GroupDelete,
		"ran 'go test ./...'":           GroupCommand,
		"failed to run 'go test ./...'": GroupCommand,
		"searched for 'x' in .":         GroupSearch,
		"listed directory .":            GroupList,
		"ready to patch a.go":           GroupOther,
		"stopped process 42":            GroupOther,
		"spawned 2 subagents":           GroupOther,
	}
	for label, want := range cases {
		if got := classifyToolLabel(label); got != want {
			t.Errorf("classifyToolLabel(%q) = %v, want %v", label, got, want)
		}
	}
	if got := classifyToolLabel("2 tool calls"); got != GroupOther {
		t.Errorf("an empty label classified as %v", got)
	}
}

// The summary row and the closing row are two different buttons: pointing at one
// of them must leave the other alone.
func TestToolGroupHeadingAndCollapseHoverSeparately(t *testing.T) {
	forceTrueColor(t)
	g := NewToolGroup()
	g.Add(NewToolOutput("patched file a.go", "updated (+1 -1 lines)", ""))
	g.Toggle(ControlExpandResult)
	plain, _ := g.Rows(80)

	closeRow := rowWith(plain, "collapse")
	if closeRow < 0 {
		t.Fatalf("no collapse row:\n%s", ansi.Strip(strings.Join(plain, "\n")))
	}
	c, ok := controlAt(mustControls(t, g, 80), closeRow)
	if !ok {
		t.Fatalf("the collapse row is not a control:\n%s", ansi.Strip(strings.Join(plain, "\n")))
	}
	if c.ID == ControlCollapseResult {
		t.Fatal("the collapse row reuses the summary row's id")
	}

	g.SetHover(c.ID)
	rows, _ := g.Rows(80)
	if rows[0] != plain[0] {
		t.Fatalf("hovering the collapse row lit up the heading: %q", rows[0])
	}
	if !strings.Contains(rows[closeRow], "38;2;255;255;255") {
		t.Fatalf("the hovered collapse row is not white: %q", rows[closeRow])
	}

	g.SetHover(ControlCollapseResult)
	rows, _ = g.Rows(80)
	if !strings.Contains(rows[0], "38;2;255;255;255") {
		t.Fatalf("the hovered heading is not white: %q", rows[0])
	}
	if rows[closeRow] != plain[closeRow] {
		t.Fatalf("hovering the heading lit up the collapse row: %q", rows[closeRow])
	}
}

// An empty group draws nothing: a group exists only once it has collected a
// finished entry, so there is never a "running" row to place before one.
func TestEmptyToolGroupDrawsNothing(t *testing.T) {
	g := NewToolGroup()
	rows, controls := g.Rows(80)
	if len(rows) != 0 || len(controls) != 0 {
		t.Fatalf("an empty group = %v (%d controls)", rows, len(controls))
	}
}

func mustControls(t *testing.T, g *ToolGroup, width int) []BlockControl {
	t.Helper()
	_, controls := g.Rows(width)
	return controls
}
