package ui

import (
	"fmt"
	"strings"

	xansi "github.com/charmbracelet/x/ansi"
)

// GroupKind is the bucket a tool group entry counts as in the group's summary
// row. The summary is built from these, never from the entry labels themselves:
// a turn with twelve calls still reads as one line.
type GroupKind int

const (
	GroupOther GroupKind = iota
	GroupRead
	GroupEdit
	GroupCreate
	GroupDelete
	GroupCommand
	GroupSearch
	GroupList
	GroupThought
)

// summary is how n entries of the kind read in the collapsed row.
func (k GroupKind) summary(n int) string {
	switch k {
	case GroupRead:
		return countLabel(n, "read 1 file", "read %d files")
	case GroupEdit:
		return countLabel(n, "edited 1 file", "edited %d files")
	case GroupCreate:
		return countLabel(n, "created 1 file", "created %d files")
	case GroupDelete:
		return countLabel(n, "deleted 1 file", "deleted %d files")
	case GroupCommand:
		return countLabel(n, "ran 1 command", "ran %d commands")
	case GroupSearch:
		return countLabel(n, "searched 1 time", "searched %d times")
	case GroupList:
		return countLabel(n, "listed 1 directory", "listed %d directories")
	case GroupThought:
		if n == 1 {
			return "thought"
		}
		return fmt.Sprintf("thought %d times", n)
	}
	return countLabel(n, "1 tool call", "%d tool calls")
}

func countLabel(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return fmt.Sprintf(many, n)
}

// classifyToolLabel maps a finished tool label (see tools.DescribeTool) to the
// bucket it counts as. The labels are the UI's own, so their verb identifies the
// call; a failure keeps the same bucket ("failed to read a.go" is a read) and an
// unrecognised label stays "other".
func classifyToolLabel(label string) GroupKind {
	text := strings.ToLower(strings.TrimSpace(stripControlSequences(label)))
	text = strings.TrimPrefix(text, "failed to ")
	has := func(prefixes ...string) bool {
		for _, p := range prefixes {
			if strings.HasPrefix(text, p) {
				return true
			}
		}
		return false
	}
	switch {
	// Both the past tense of a finished call and the -ing form the spinner shows
	// are matched, because a replayed or failed call can carry either.
	case has("read ", "reading "):
		return GroupRead
	case has("patched ", "patching ", "patch ", "wrote ", "writing ", "write ",
		"updated ", "updating ", "replaced ", "copied ", "copying ", "moved ", "moving ",
		"renamed ", "renaming "):
		return GroupEdit
	case has("created ", "creating ", "create "):
		return GroupCreate
	case has("deleted ", "deleting ", "delete "):
		return GroupDelete
	case has("ran ", "running ", "run "):
		return GroupCommand
	case has("searched ", "searching ", "search "):
		return GroupSearch
	case has("listed ", "listing ", "list "):
		return GroupList
	}
	return GroupOther
}

// ActivityLabel names what a live label is doing, without the arguments of the
// call it came from: the heading announces "running command" or "patching file",
// never the command line itself, which may be long and is not something the
// reader asked to see. An unrecognised label keeps its verb ("compacting").
func ActivityLabel(label string) string {
	switch classifyToolLabel(label) {
	case GroupRead:
		return "reading file"
	case GroupEdit:
		return "patching file"
	case GroupCreate:
		return "creating file"
	case GroupDelete:
		return "deleting file"
	case GroupCommand:
		return "running command"
	case GroupSearch:
		return "searching"
	case GroupList:
		return "listing directory"
	case GroupThought:
		return "reasoning"
	}
	if words := strings.Fields(stripControlSequences(label)); len(words) > 0 {
		return strings.ToLower(strings.Trim(words[0], "….…"))
	}
	return "working"
}

// ActivityReasoning is the heading's word while the model thinks: the trace is
// not a tool call, so ActivityLabel has no label to name it.
const ActivityReasoning = "reasoning"

// GroupItem is one entry of a tool group: a finished tool call or a reasoning
// trace. Head is the row the group list shows for it, Body what the entry
// unfolds once its head is clicked, and Toggle/SetHover address the entry's own
// controls with the ids it issues from Rows (the group renumbers them, so two
// entries can never collide).
type GroupItem interface {
	Head(width int) []string
	Body(width int) ([]string, []BlockControl)
	Toggle(id int) bool
	SetHover(id int) bool
	// Failed reports an entry whose call did not succeed.
	Failed() bool
	// Kind is the bucket the entry counts as in the summary row.
	Kind() GroupKind
	// Unfoldable reports whether the head hides anything: an entry with nothing
	// to reveal is not drawn as a button.
	Unfoldable() bool
}

// Control id layout inside a group. Entry i addresses its controls as
// (i+1)*groupChildStride + sub, where sub is either one of the fold ids below or
// groupChildControl + the id the entry's own Rows issued.
const (
	// groupIndent is how far an expanded group's entry list is drawn in.
	groupIndent = 2
	// groupChildStride keeps one entry's ids from colliding with the next one's.
	groupChildStride = 1000
	// groupChildControl is the offset of the entry's own control ids.
	groupChildControl = 100
	// groupFoldOpen/groupFoldClose unfold and fold one entry of the open list.
	groupFoldOpen  = 1
	groupFoldClose = 2
	// controlGroupClose is the open list's own "collapse" row. It is a different
	// id from the summary row's (ControlCollapseResult), so pointing at one of
	// them never lights up both.
	controlGroupClose = 2
)

// ToolGroup is one run of tool calls and reasoning traces collected into a
// single collapsed block: the run ends where the model writes text again, so the
// transcript keeps the conversation and folds the machine work in between.
//
// The block unfolds in two levels: the summary row opens the list of entries,
// and each entry opens its own output. Everything the entries own (the changed
// lines of a patch, a truncated result) stays reachable one level deeper.
type ToolGroup struct {
	entries  []groupEntry
	expanded bool
	// activity is what the run is doing right now — "running command", "I
	// am thinking..." — as one phrase. It is drawn on the summary row, so the
	// heading always says what is happening without anything of the run
	// appearing outside the group.
	activity string
	// live is the same work in progress seen from inside the open list: the
	// label the call announced, arguments included, because a reader who
	// unfolded the group is asking what exactly is running — the collapsed
	// heading is the only place that must stay a phrase.
	live string
	// thinking are the rows of the trace still being produced: the detail of an
	// activity that is a reasoning trace. They stay in the open list, so a
	// collapsed group shows its heading and nothing else.
	thinking []string
	// hovered/hoveredID are the control under the pointer: it is drawn white on
	// the hover background instead of grey.
	hovered   bool
	hoveredID int
}

type groupEntry struct {
	item GroupItem
	// folded is the entry's own state inside the open list: a group unfolds its
	// entries one at a time, without touching what the entry itself keeps open.
	folded bool
}

// NewToolGroup builds an empty, collapsed group.
func NewToolGroup() *ToolGroup { return &ToolGroup{} }

// SetActivity sets what the run is doing right now (empty clears it), in the two
// forms the group draws it: heading is the one-phrase version for the summary
// row, live is the row the open list shows for the same work. Both are plain —
// see ActivityLabel — and the group styles them.
func (g *ToolGroup) SetActivity(heading, live string) {
	if g == nil {
		return
	}
	g.activity, g.live = heading, live
}

// SetThinking sets the plain rows of the reasoning trace still being produced
// (nil clears them). Like the activity they belong to the run: they are drawn
// inside the open list, never beside it.
func (g *ToolGroup) SetThinking(rows []string) {
	if g == nil {
		return
	}
	g.thinking = rows
}

// Add appends a folded entry.
func (g *ToolGroup) Add(item GroupItem) {
	if g == nil || item == nil {
		return
	}
	g.entries = append(g.entries, groupEntry{item: item, folded: true})
}

// decode splits a control id into the entry it belongs to and the sub-id.
func (g *ToolGroup) decode(id int) (int, int, bool) {
	if id <= 0 || g == nil {
		return 0, 0, false
	}
	idx := id/groupChildStride - 1
	if idx < 0 || idx >= len(g.entries) {
		return 0, 0, false
	}
	return idx, id % groupChildStride, true
}

// ownsControl reports whether the row with this id is drawn by the group itself
// (its own two rows and the fold rows): an entry's own control row is painted by
// the entry, so the group must not paint it a second time.
func (g *ToolGroup) ownsControl(id int) bool {
	if id <= 1 {
		return true
	}
	_, sub, ok := g.decode(id)
	return !ok || sub < groupChildControl
}

// Toggle performs the control id and reports whether the display changed.
func (g *ToolGroup) Toggle(id int) bool {
	switch id {
	case ControlExpandResult:
		if g.expanded {
			return false
		}
		g.expanded = true
		return true
	case ControlCollapseResult, controlGroupClose:
		if !g.expanded {
			return false
		}
		g.expanded = false
		return true
	}
	idx, sub, ok := g.decode(id)
	if !ok {
		return false
	}
	entry := &g.entries[idx]
	switch sub {
	case groupFoldOpen:
		if !entry.folded {
			return false
		}
		entry.folded = false
		return true
	case groupFoldClose:
		if entry.folded {
			return false
		}
		entry.folded = true
		return true
	}
	return entry.item.Toggle(sub - groupChildControl)
}

// SetHover marks the control under the pointer (a negative id clears it) and
// reports whether the drawing changes.
func (g *ToolGroup) SetHover(id int) bool {
	if g.hovered == (id >= 0) && g.hoveredID == id {
		return false
	}
	// The previous highlight may have been one of an entry's own controls.
	if g.hovered {
		g.hoverEntry(g.hoveredID, false)
	}
	g.hovered, g.hoveredID = id >= 0, id
	if g.hovered {
		g.hoverEntry(id, true)
	}
	return true
}

// hoverEntry forwards the highlight of an entry's own control row to the entry,
// which is the only one that can paint it.
func (g *ToolGroup) hoverEntry(id int, hover bool) {
	idx, sub, ok := g.decode(id)
	if !ok || sub < groupChildControl {
		return
	}
	if !hover {
		g.entries[idx].item.SetHover(-1)
		return
	}
	g.entries[idx].item.SetHover(sub - groupChildControl)
}

// summaryText is the collapsed row: what the run did, in the order it did it.
func (g *ToolGroup) summaryText() string {
	var order []GroupKind
	counts := map[GroupKind]int{}
	failed := 0
	for _, entry := range g.entries {
		kind := entry.item.Kind()
		if counts[kind] == 0 {
			order = append(order, kind)
		}
		counts[kind]++
		if entry.item.Failed() {
			failed++
		}
	}
	parts := make([]string, 0, len(order)+1)
	for _, kind := range order {
		parts = append(parts, kind.summary(counts[kind]))
	}
	if failed > 0 {
		parts = append(parts, countLabel(failed, "1 failed", "%d failed"))
	}
	if len(parts) == 0 {
		return "tool calls"
	}
	return strings.Join(parts, ", ")
}

// groupRow is one rendered row of a group, before the hover highlight is applied
// and before the click targets are measured.
type groupRow struct {
	text string
	// plain is the same row without styles: a hovered control is drawn with one
	// style, so its own colours must not survive under the highlight.
	plain string
	// control is the id a click on this row performs, -1 for none.
	control int
}

// summaryRows draws the summary: one logical row, wrapped when the run did a lot,
// and only its last row carries the click. It closes the open list, and it opens
// the collapsed one.
func (g *ToolGroup) summaryRows(add func(text, plain string, control int), width int) {
	const expandHint = "click to expand"
	summary := stripControlSequences(g.summaryText())
	hint, control := expandHint, ControlExpandResult
	if g.expanded {
		hint, control = "", ControlCollapseResult
	}
	// What the run is doing right now, then the click hint: they trail the
	// summary on the same row, separated like the counts are. The activity comes
	// already styled (its spinner glyph has a colour of its own), so only the
	// plain mirror is stripped.
	var parts, plains []string
	if g.activity != "" {
		parts = append(parts, GrayStyle.Render(g.activity))
		plains = append(plains, g.activity)
	}
	if hint != "" {
		parts = append(parts, GrayStyle.Render(hint))
		plains = append(plains, hint)
	}
	trail, trailPlain := strings.Join(parts, " · "), strings.Join(plains, " · ")
	segments := wrapPlainByANSIWidth(summary, max(20, width-2))
	// Too long for the summary row: the trail takes a row of its own, which stays
	// part of the same button.
	// The icon ("❖ ") and the " · " before the trail are part of the row it lands
	// on, so they count towards the fit.
	const iconCols, sepCols = 2, 3
	wrapped := trailPlain != "" &&
		iconCols+xansi.StringWidth(segments[len(segments)-1])+sepCols+xansi.StringWidth(trailPlain) > width
	for i, segment := range segments {
		// Only the first row carries the icon, so a wrapped summary stays aligned
		// under the text it continues.
		text, plain := "  "+InfoStyle.Render(segment), "  "+segment
		if i == 0 {
			text, plain = OkStyle.Render("❖")+" "+InfoStyle.Render(segment), "❖ "+segment
		}
		switch {
		case i < len(segments)-1:
			add(text, plain, -1)
		case wrapped:
			// The trail owns a row of its own, and only that row is the button.
			add(text, plain, -1)
			add("  "+trail, "  "+trailPlain, control)
		case trail != "":
			add(text+" · "+trail, plain+" · "+trailPlain, control)
		default:
			add(text, plain, control)
		}
	}
}

// Rows renders the group: the summary row, and while it is open the list of
// finished entries plus the row that closes it again. Controls reports which
// returned rows a click can act on, exactly like ToolOutput does for its own
// rows.
func (g *ToolGroup) Rows(width int) ([]string, []BlockControl) {
	if width <= 0 {
		width = 80
	}
	if len(g.entries) == 0 {
		// Before the first entry the group is only the announcement of the call
		// that is running: one plain row, nothing to open.
		if g.activity == "" {
			return nil, nil
		}
		return clampLines([]string{GrayStyle.Render(g.activity)}, width), nil
	}

	var body []groupRow
	add := func(text, plain string, control int) {
		body = append(body, groupRow{text: text, plain: plain, control: control})
	}
	g.summaryRows(add, width)

	// Every row of the list hangs off the same vertical connector, drawn in the
	// same grey as the closing row; the closing row is the one that ends it.
	const barPlain = "│ "
	bar := GrayStyle.Render("│") + " "
	var extra []entryControl
	inner := max(20, width-xansi.StringWidth(barPlain))

	if g.expanded {
		for i, entry := range g.entries {
			base := (i + 1) * groupChildStride
			head := entry.item.Head(inner)
			if len(head) == 0 {
				head = []string{GrayStyle.Render("tool call")}
			}
			for row, line := range head {
				text, plain := bar+line, barPlain+stripControlSequences(line)
				// Only the last row of a wrapped label carries the click.
				control, hint := -1, ""
				if row == len(head)-1 {
					switch {
					case !entry.item.Unfoldable():
						// Nothing to reveal: a button would advertise an empty unfold.
					case entry.folded:
						control, hint = base+groupFoldOpen, " · click to expand"
					default:
						control, hint = base+groupFoldClose, " · click to fold"
					}
				}
				if hint != "" {
					text += GrayStyle.Render(hint)
					plain += hint
				}
				add(text, plain, control)
			}
			if entry.folded || !entry.item.Unfoldable() {
				continue
			}
			rows, controls := entry.item.Body(inner)
			start := len(body)
			for _, row := range rows {
				add(bar+row, barPlain+stripControlSequences(row), -1)
			}
			for _, c := range controls {
				extra = append(extra, entryControl{row: start + c.Row, id: base + groupChildControl + c.ID})
			}
		}
		// What is running right now is an entry too, only unfinished: it is
		// drawn last, with the label it announced and its trace underneath, so
		// an open group shows the work in progress and not just the results.
		if g.live != "" {
			add(bar+GrayStyle.Render(g.live), barPlain+g.live, -1)
		}
		for _, row := range g.thinking {
			add(bar+DimStyle.Render(row), barPlain+row, -1)
		}
		add(GrayStyle.Render("╰ ⋯ collapse"), "╰ ⋯ collapse", controlGroupClose)
	}
	return g.render(body, extra, width)
}

// entryControl is a control one of the entries issued itself: it is drawn by the
// entry, so only its row is remapped here.
type entryControl struct{ row, id int }

// render draws the rows, paints the hovered control row and reports the click
// targets clamped to what is actually on screen.
func (g *ToolGroup) render(body []groupRow, extra []entryControl, width int) ([]string, []BlockControl) {
	var controls []BlockControl
	rows := make([]string, 0, len(body))
	for i, row := range body {
		if row.control >= 0 {
			controls = append(controls, BlockControl{Row: i, ID: row.control})
		}
		// An entry's own control is painted by the entry itself.
		if row.control >= 0 && g.hovered && g.hoveredID == row.control && g.ownsControl(row.control) {
			rows = append(rows, ToolControlHoverStyle.Render(row.plain))
			continue
		}
		rows = append(rows, row.text)
	}
	for _, c := range extra {
		controls = append(controls, BlockControl{Row: c.row, ID: c.id})
	}
	rows = clampLines(rows, width)
	for i := range controls {
		if controls[i].Row < 0 || controls[i].Row >= len(rows) {
			continue
		}
		controls[i].Width = xansi.StringWidth(rows[controls[i].Row])
	}
	return rows, controls
}
