package main

import (
	"math"
	"strings"

	"fyc/ui"
)

// transcriptMaxLines bounds the transcript kept in memory. The alternate screen
// has no terminal scrollback to fall back on, so the app keeps its own — and a
// long session must not grow it without limit.
const transcriptMaxLines = 20000

// mouseScrollRows is how many rows one wheel notch moves. Three keeps the
// scrollback from crawling on high-resolution wheels while still feeling
// proportional to a terminal row.
const mouseScrollRows = 3

type transcriptBlock struct {
	rows   []string
	render func(int) string
	// expand is set on a block the alt-screen chat expands in place (a tool
	// result): controls are the rows of rows a click acts on.
	expand   expandable
	controls []ui.BlockControl
	// spaced marks a fold or a chat message: it is never glued to the block
	// before it (see gapBetween).
	spaced bool
}

// expandable is a transcript block whose rows change on a click or on hover.
// Toggle and SetHover report whether anything changed, so the transcript knows
// to re-render the block.
type expandable interface {
	Rows(width int) ([]string, []ui.BlockControl)
	Toggle(id int) bool
	SetHover(id int) bool
}

// transcriptState holds the completed output of the alt-screen chat: rendered
// blocks are appended here instead of being printed into the terminal
// scrollback (see chatModel.printCmd), and view returns the window of rows the
// user is looking at.
//
// The state hangs off a pointer because chatModel is copied by value on every
// Bubble Tea message: the accumulated rows and the scroll position are shared,
// the frame is not.
type transcriptState struct {
	lines  []string
	blocks []transcriptBlock
	width  int
	// offset is how many rows the window is scrolled up from the bottom; zero
	// follows the live output.
	offset int
	// height is the row budget of the last render, used to clamp the scroll.
	height int
	// viewStart is the transcript index drawn on the first screen row of the
	// last render: mouse coordinates are relative to it.
	viewStart int
	// selAnchor/selCursor are the two ends of a drag selection, as row (index
	// into lines) and display column. selActive reports whether one exists.
	selActive bool
	selAnchor cellPos
	selCursor cellPos
	// hoverBlock/hoverControl are the control under the pointer: the block
	// repaints that row white, so only it knows what is highlighted.
	hoverActive  bool
	hoverBlock   int
	hoverControl int
	// tail is the output still in progress (reasoning, tool, live text): it is
	// drawn after the last completed row and scrolls with it, but is not part
	// of lines until it completes.
	tail []string

	// turnStarts holds the block index where each turn after the first begins:
	// entry i is the boundary between turn i and turn i+1, so its length stays
	// one less than the history's turn count (see CloseTurn).
	turnStarts []int
	// turnEnd is where the turn that finished ended; turnClosed tells a real
	// position from the zero value of a fresh transcript. The end only becomes a
	// real boundary when the next turn starts on top of it.
	turnEnd    int
	turnClosed bool
	// preamble is how many leading blocks belong to no turn (the startup banner):
	// rewinding to the first turn keeps them.
	preamble int
	// openGroup is the group the chat is still collecting into: a tool call or a
	// reasoning trace appended while the model writes no text joins it, and the
	// first text block closes it (see closeGroup). Nil when nothing is open.
	openGroup *ui.ToolGroup
}

// cellPos is a position in the transcript: which row, and which column of it.
type cellPos struct {
	row int
	col int
}

// Append adds an already-rendered block whose rows do not need reflow.
func (t *transcriptState) Append(block string) {
	t.appendBlock(block, nil, false)
}

// AppendRendered retains the source so resizing never reflows truncated rows.
func (t *transcriptState) AppendRendered(render func(int) string, width int) {
	t.width = width
	t.appendBlock(render(width), render, false)
}

// AppendMessage is AppendRendered for a chat message (the echo of a submitted
// prompt): the transcript keeps one empty row between it and the conversation
// above and below it.
func (t *transcriptState) AppendMessage(render func(int) string, width int) {
	t.width = width
	t.appendBlock(render(width), render, true)
}

// gapBetween reports whether one empty row separates two blocks: a fold (the
// machine's work) and a chat message are never glued to the conversation around
// them, a block that already opens with an empty row needs no second one, and
// nothing precedes the first block.
//
// The gap belongs to the pair, so the incremental appends, a group growing in
// place, a click that expands a fold and a re-render after a resize all derive
// the same rows (see withGap and transcriptBlock.spaced).
func gapBetween(prevLast string, prevExists, prevSpaced bool, first string, spaced bool) bool {
	if !prevExists || !(prevSpaced || spaced) {
		return false
	}
	return strings.TrimSpace(prevLast) != "" && strings.TrimSpace(first) != ""
}

// withGap prefixes rows with the separator row gapBetween asks for, moving the
// controls down with them: a click is matched against the rows the frame draws,
// and the separator row is part of the block.
func withGap(rows []string, controls []ui.BlockControl, prevLast string, prevExists, prevSpaced bool, spaced bool) ([]string, []ui.BlockControl) {
	if len(rows) == 0 || !gapBetween(prevLast, prevExists, prevSpaced, rows[0], spaced) {
		return rows, controls
	}
	out := make([]string, 0, len(rows)+1)
	return append(append(out, ""), rows...), shiftControls(controls, 1)
}

// shiftControls moves every control down by n rows.
func shiftControls(controls []ui.BlockControl, n int) []ui.BlockControl {
	for i := range controls {
		controls[i].Row += n
	}
	return controls
}

// lastRow returns the last row of block i, and whether that block has one.
func (t *transcriptState) lastRow(i int) (string, bool) {
	if i < 0 || i >= len(t.blocks) || len(t.blocks[i].rows) == 0 {
		return "", false
	}
	rows := t.blocks[i].rows
	return rows[len(rows)-1], true
}

// tailSpacing describes the block already on screen, which decides the gap in
// front of the next one: its last row (if it has any) and whether it is spaced.
func (t *transcriptState) tailSpacing() (last string, exists, spaced bool) {
	n := len(t.blocks)
	if n == 0 {
		return "", false, false
	}
	last, exists = t.lastRow(n - 1)
	return last, exists, t.blocks[n-1].spaced
}

// gapForBlock is the spacing in front of block idx, derived from the block that
// precedes it.
func (t *transcriptState) gapForBlock(idx int) (string, bool, bool) {
	if idx <= 0 {
		return "", false, false
	}
	last, exists := t.lastRow(idx - 1)
	return last, exists, t.blocks[idx-1].spaced
}

func (t *transcriptState) appendBlock(block string, render func(int) string, chat bool) {
	// Text is what ends a run of tool calls: whatever comes after it belongs to
	// a new group.
	t.closeGroup()
	block = strings.TrimRight(block, "\n")
	if strings.TrimSpace(block) == "" {
		return
	}
	last, exists, prevSpaced := t.tailSpacing()
	rows, _ := withGap(strings.Split(block, "\n"), nil, last, exists, prevSpaced, chat)
	if t.offset > 0 {
		t.offset += len(rows)
	}
	t.blocks = append(t.blocks, transcriptBlock{rows: rows, render: render, spaced: chat})
	t.lines = append(t.lines, rows...)
	t.trim()
	t.clamp()
}

// AppendTool adds a tool result to the run the model is producing: consecutive
// tool calls and reasoning traces share one collapsed group, whose summary row
// says what the turn did (see ui.ToolGroup). The model's next text block ends the
// group.
func (t *transcriptState) AppendTool(tool *ui.ToolOutput) {
	if tool == nil {
		return
	}
	t.appendGroupItem(tool)
}

// AppendReasoning adds a finished reasoning trace to the same run, so the trace
// stays reachable inside the group instead of claiming a row of its own.
func (t *transcriptState) AppendReasoning(block *ui.ReasoningBlock) {
	if block == nil {
		return
	}
	t.appendGroupItem(block)
}

// SetActivity draws what the run is doing right now: heading on the summary row,
// live as the row the open list shows for the same work (see ui.ToolGroup). A
// call announced before any result opens the group, so the run is one block from
// its first moment; clearing it removes a group that never got an entry.
func (t *transcriptState) SetActivity(heading, live string) {
	if !t.groupOpen() {
		if heading == "" {
			return
		}
		t.openGroup = ui.NewToolGroup()
		t.blocks = append(t.blocks, transcriptBlock{expand: t.openGroup, spaced: true})
		if t.offset > 0 {
			t.offset++
		}
	}
	t.openGroup.SetActivity(heading, live)
	t.refreshOpenGroup()
}

// SetThinking draws the plain rows of the reasoning trace still being produced
// inside the open group. They belong to the run, so a collapsed group keeps them
// out of sight instead of leaving them on screen under its heading.
func (t *transcriptState) SetThinking(rows []string) {
	if !t.groupOpen() {
		return
	}
	t.openGroup.SetThinking(rows)
	t.refreshOpenGroup()
}

// GroupOpen reports whether a run is being collected, which is also where the
// work in progress is announced.
func (t *transcriptState) GroupOpen() bool { return t.groupOpen() }

// appendGroupItem collects a finished item into the open group, opening one on
// the last row of the transcript when there is none. Only finished work becomes
// an entry: what is running is the group's activity.
func (t *transcriptState) appendGroupItem(item ui.GroupItem) {
	if !t.groupOpen() {
		t.openGroup = ui.NewToolGroup()
		t.blocks = append(t.blocks, transcriptBlock{expand: t.openGroup, spaced: true})
	}
	t.openGroup.Add(item)
	t.refreshOpenGroup()
}

// refreshOpenGroup re-renders the group being collected in place. The group is
// the last block by construction, so growing it only rewrites the trailing rows.
func (t *transcriptState) refreshOpenGroup() {
	if !t.groupOpen() {
		return
	}
	idx := len(t.blocks) - 1
	old := len(t.blocks[idx].rows)
	rows, controls := t.openGroup.Rows(t.renderWidth())
	prevLast, prevExists, prevSpaced := t.gapForBlock(idx)
	rows, controls = withGap(rows, controls, prevLast, prevExists, prevSpaced, true)
	t.blocks[idx].rows, t.blocks[idx].controls = rows, controls
	// Its rows are the trailing lines, because it is the last block.
	t.lines = append(t.lines[:len(t.lines)-old], rows...)
	if t.offset > 0 {
		// A reader scrolled up keeps the rows they were looking at.
		t.offset += len(rows) - old
	}
	if len(rows) == 0 {
		// A group with nothing to say any more (no entry, nothing running) goes:
		// an interrupted call must not leave its announcement behind.
		t.blocks = t.blocks[:idx]
		t.openGroup = nil
	}
	t.trim()
	t.clamp()
}

// closeGroup ends the run: the next tool call starts a new one.
func (t *transcriptState) closeGroup() {
	t.openGroup = nil
}

// groupOpen reports whether the collected group survived the row cap: a group
// larger than the whole transcript is evicted like any other block, and a
// forgotten pointer would keep writing into rows that are no longer there.
func (t *transcriptState) groupOpen() bool {
	n := len(t.blocks)
	return t.openGroup != nil && n > 0 && t.blocks[n-1].expand == expandable(t.openGroup)
}

// renderWidth is the width blocks are rendered at: the terminal width once a
// block or a resize told us, and the historical default before that.
func (t *transcriptState) renderWidth() int {
	if t.width <= 0 {
		return 80
	}
	return t.width
}

// AppendExpandable adds any other block the alt-screen chat expands in place:
// it stands on its own, so it also ends the run of tool calls before it.
func (t *transcriptState) AppendExpandable(e expandable) {
	if e == nil {
		return
	}
	t.closeGroup()
	rows, controls := e.Rows(t.renderWidth())
	t.appendExpandable(rows, controls, e)
}

func (t *transcriptState) appendExpandable(rows []string, controls []ui.BlockControl, e expandable) {
	if len(rows) == 0 {
		return
	}
	last, exists, prevSpaced := t.tailSpacing()
	rows, controls = withGap(rows, controls, last, exists, prevSpaced, true)
	if t.offset > 0 {
		t.offset += len(rows)
	}
	t.blocks = append(t.blocks, transcriptBlock{rows: rows, expand: e, controls: controls, spaced: true})
	t.lines = append(t.lines, rows...)
	t.trim()
	t.clamp()
}

func (t *transcriptState) trim() {
	drop := len(t.lines) - transcriptMaxLines
	if drop <= 0 {
		return
	}
	t.lines = append([]string(nil), t.lines[drop:]...)
	t.selAnchor.row -= drop
	t.selCursor.row -= drop
	t.viewStart -= drop
	if t.selAnchor.row < 0 || t.selCursor.row < 0 {
		t.selActive = false
	}
	i := 0
	for i < len(t.blocks) && drop >= len(t.blocks[i].rows) {
		drop -= len(t.blocks[i].rows)
		i++
	}
	t.blocks = append([]transcriptBlock(nil), t.blocks[i:]...)
	if drop > 0 {
		// A partially evicted block becomes static: never resurrect its head.
		t.blocks[0] = transcriptBlock{
			rows:   append([]string(nil), t.blocks[0].rows[drop:]...),
			spaced: t.blocks[0].spaced,
		}
	}
	// The boundaries are block indices: evicting the head shifts every one of
	// them, and a boundary that sat in an evicted block collapses onto the first
	// surviving row (rewinding to it then retracts what is still on screen).
	for k := range t.turnStarts {
		t.turnStarts[k] = max(0, t.turnStarts[k]-i)
	}
	if t.turnClosed {
		t.turnEnd = max(0, t.turnEnd-i)
	}
	t.preamble = max(0, t.preamble-i)
	t.resetHover()
}

func (t *transcriptState) Resize(width int) {
	if width <= 0 || width == t.width {
		return
	}
	t.width = width
	t.resetHover()
	start := max(0, len(t.lines)-t.height-t.offset)
	oldRow, newStart := 0, 0
	lines := make([]string, 0, len(t.lines))
	blocks := append([]transcriptBlock(nil), t.blocks...)
	prevLast, prevExists, prevSpaced := "", false, false
	for i, block := range blocks {
		rows := block.rows
		switch {
		case block.expand != nil:
			rows, block.controls = block.expand.Rows(width)
			rows, block.controls = withGap(rows, block.controls, prevLast, prevExists, prevSpaced, block.spaced)
		case block.render != nil:
			rows = strings.Split(strings.TrimRight(block.render(width), "\n"), "\n")
			rows, _ = withGap(rows, nil, prevLast, prevExists, prevSpaced, block.spaced)
		}
		if start >= oldRow && start < oldRow+len(block.rows) {
			newStart = len(lines) + min(start-oldRow, len(rows)-1)
		}
		oldRow += len(block.rows)
		block.rows = rows
		blocks[i] = block
		lines = append(lines, rows...)
		if len(rows) > 0 {
			prevLast, prevExists, prevSpaced = rows[len(rows)-1], true, block.spaced
		}
	}
	t.blocks, t.lines = blocks, lines
	if t.offset > 0 {
		t.offset = max(0, len(lines)-t.height-newStart)
	}
	t.SelectionClear()
	t.viewStart = newStart
	t.trim()
	t.clamp()
}

func (t *transcriptState) Clone() *transcriptState {
	copy := *t
	// The group being collected stays behind: the snapshot must not grow with
	// the rows appended after it, and a rollback ends the run anyway.
	copy.openGroup = nil
	copy.lines = append([]string(nil), t.lines...)
	copy.blocks = append([]transcriptBlock(nil), t.blocks...)
	copy.turnStarts = append([]int(nil), t.turnStarts...)
	return &copy
}

// ScrollUp moves the window n rows towards the start of the transcript.
func (t *transcriptState) ScrollUp(n int) {
	t.offset += n
	t.clamp()
}

// ScrollDown moves the window n rows towards the live output.
func (t *transcriptState) ScrollDown(n int) {
	t.offset -= n
	t.clamp()
}

// ScrollTop shows the first row the window can hold.
func (t *transcriptState) ScrollTop() {
	t.offset = t.maxOffset()
}

// Follow jumps back to the live output.
func (t *transcriptState) Follow() {
	t.offset = 0
}

// ScrolledUp reports whether the reader is away from the live output.
func (t *transcriptState) ScrolledUp() bool {
	return t.offset > 0
}

// PageSize is how many rows pgup/pgdn move: one screen minus two rows of
// overlap, so the reader never loses the line they were on.
func (t *transcriptState) PageSize() int {
	if t.height <= 2 {
		return 1
	}
	return t.height - 2
}

// ScrollBar reports the thumb of the scrollbar for the region of the last render:
// the first row it covers, how many rows it spans, and whether the transcript
// overflows that region at all. A conversation that fits the screen gets no bar,
// because a full-length thumb says nothing.
func (t *transcriptState) ScrollBar() (start, size int, ok bool) {
	track := t.height
	total := len(t.lines) + len(t.tail)
	if track <= 0 || total <= track {
		return 0, 0, false
	}
	size = min(track, max(1, int(math.Round(float64(track)*float64(track)/float64(total)))))
	slack := track - size
	if slack <= 0 {
		// Everything is on screen at once, from any scroll position.
		return 0, size, true
	}
	progress := 1.0
	if maxOffset := total - track; maxOffset > 0 {
		progress = float64(maxOffset-max(0, t.offset)) / float64(maxOffset)
	}
	start = int(math.Round(progress * float64(slack)))
	return min(slack, max(0, start)), size, true
}

// ThumbGrab reports how many rows into the scrollbar thumb screen row y falls.
// A drag that starts on the thumb keeps that grab, so the bar does not jump
// under the pointer the way it would if every press re-centred it.
func (t *transcriptState) ThumbGrab(y int) (grab int, onThumb bool) {
	start, size, ok := t.ScrollBar()
	if !ok || y < start || y >= start+size {
		return 0, false
	}
	return y - start, true
}

// ScrollToRow moves the window to where the scrollbar is dragged: row y becomes
// row grab of the thumb, or its centre when grab is -1 (a press on the track).
func (t *transcriptState) ScrollToRow(y, grab int) {
	_, size, ok := t.ScrollBar()
	if !ok {
		return
	}
	track := t.height - size
	if track <= 0 {
		return
	}
	top := y - size/2
	if grab >= 0 {
		top = y - grab
	}
	top = min(track, max(0, top))
	maxOffset := t.maxOffset()
	if maxOffset <= 0 {
		return
	}
	t.offset = int(math.Round((1 - float64(top)/float64(track)) * float64(maxOffset)))
	t.clamp()
}

// View returns the rows to draw in a region h rows tall. It also records h, so
// scrolling clamps against the region the user can actually see.
func (t *transcriptState) View(h int) string {
	return t.ViewWithTail(h, nil)
}

// ViewWithTail is View with the in-progress output appended after the last
// completed row. The tail scrolls like the rest of the transcript; while the
// reader is scrolled up its growth is compensated so the rows on screen stay
// still.
func (t *transcriptState) ViewWithTail(h int, tail []string) string {
	tail = t.spaceTail(tail)
	if t.offset > 0 {
		t.offset = max(0, t.offset+len(tail)-len(t.tail))
	}
	t.tail = tail
	t.height = h
	t.clamp()
	total := len(t.lines) + len(tail)
	if h <= 0 || total == 0 {
		return ""
	}
	start := total - h - t.offset
	if start < 0 {
		start = 0
	}
	t.viewStart = start
	end := start + h
	if end > total {
		end = total
	}
	rows := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		switch {
		case i >= len(t.lines):
			rows = append(rows, tail[i-len(t.lines)])
		case t.selActive:
			rows = append(rows, t.highlighted(i))
		default:
			rows = append(rows, t.lines[i])
		}
	}
	return strings.Join(rows, "\n")
}

// spaceTail puts the empty row the last completed block asks for in front of the
// output still in progress: it is the next block, so it must not sit glued to a
// fold or a prompt and then jump down when it completes.
func (t *transcriptState) spaceTail(tail []string) []string {
	if len(tail) == 0 {
		return tail
	}
	last, exists, prevSpaced := t.tailSpacing()
	return withGapRows(tail, last, exists, prevSpaced)
}

// withGapRows is withGap without controls, for rows that own none.
func withGapRows(rows []string, prevLast string, prevExists, prevSpaced bool) []string {
	spaced, _ := withGap(rows, nil, prevLast, prevExists, prevSpaced, false)
	return spaced
}

func (t *transcriptState) maxOffset() int {
	if t.height <= 0 {
		return 0
	}
	if m := len(t.lines) + len(t.tail) - t.height; m > 0 {
		return m
	}
	return 0
}

func (t *transcriptState) clamp() {
	if max := t.maxOffset(); t.offset > max {
		t.offset = max
	}
	if t.offset < 0 {
		t.offset = 0
	}
}

// rowAt maps a screen row of the transcript region (0 = the first row drawn) to
// a transcript row, or -1 when that row is outside what the transcript drew.
func (t *transcriptState) rowAt(screenRow int) int {
	if screenRow < 0 || screenRow >= t.height {
		return -1
	}
	row := t.viewStart + screenRow
	if row < 0 || row >= len(t.lines) {
		return -1
	}
	return row
}

// ToggleAt flips the expandable control drawn on screen row y. It reports
// whether that row was a control: a click there is a button press, never the
// start of a text selection.
func (t *transcriptState) ToggleAt(x, y int) bool {
	row := t.rowAt(y)
	if row < 0 {
		return false
	}
	idx, offset, ok := t.blockAt(row)
	if !ok || t.blocks[idx].expand == nil {
		return false
	}
	id := -1
	for _, c := range t.blocks[idx].controls {
		if c.Row == offset && x >= 0 && x < c.Width {
			id = c.ID
			break
		}
	}
	if id < 0 {
		return false
	}
	if t.blocks[idx].expand.Toggle(id) {
		t.rerenderBlock(idx)
	}
	return true
}

// HoverAt highlights the control under the pointer and drops the highlight when
// the pointer is anywhere else on the transcript, including on the empty cells
// to the right of a control row.
func (t *transcriptState) HoverAt(x, y int) {
	idx, id, ok := t.controlUnder(x, y)
	if !ok {
		t.ClearHover()
		return
	}
	if t.hoverActive && t.hoverBlock == idx && t.hoverControl == id {
		return
	}
	t.ClearHover()
	t.hoverActive, t.hoverBlock, t.hoverControl = true, idx, id
	if t.blocks[idx].expand.SetHover(id) {
		t.redrawBlock(idx)
	}
}

// ClearHover drops the control highlight.
func (t *transcriptState) ClearHover() {
	if !t.hoverActive {
		return
	}
	idx := t.hoverBlock
	t.hoverActive = false
	if idx >= 0 && idx < len(t.blocks) && t.blocks[idx].expand != nil && t.blocks[idx].expand.SetHover(-1) {
		t.redrawBlock(idx)
	}
}

// resetHover forgets the highlight without redrawing: the block is about to be
// re-rendered from scratch anyway.
func (t *transcriptState) resetHover() {
	if t.hoverActive && t.hoverBlock >= 0 && t.hoverBlock < len(t.blocks) && t.blocks[t.hoverBlock].expand != nil {
		t.blocks[t.hoverBlock].expand.SetHover(-1)
	}
	t.hoverActive = false
	t.hoverBlock, t.hoverControl = 0, 0
}

// controlUnder maps a screen row of the transcript region to the block and the
// control drawn there.
func (t *transcriptState) controlUnder(x, y int) (int, int, bool) {
	row := t.rowAt(y)
	if row < 0 {
		return 0, 0, false
	}
	idx, offset, ok := t.blockAt(row)
	if !ok || t.blocks[idx].expand == nil {
		return 0, 0, false
	}
	for _, c := range t.blocks[idx].controls {
		if c.Row == offset && x >= 0 && x < c.Width {
			return idx, c.ID, true
		}
	}
	return 0, 0, false
}

// blockAt locates the block that owns transcript row and the row's offset in it.
func (t *transcriptState) blockAt(row int) (int, int, bool) {
	start := 0
	for i := range t.blocks {
		n := len(t.blocks[i].rows)
		if row >= start && row < start+n {
			return i, row - start, true
		}
		start += n
	}
	return 0, 0, false
}

// redrawBlock re-renders block idx in place and returns how many rows it gained
// (negative when it lost some).
func (t *transcriptState) redrawBlock(idx int) int {
	block := &t.blocks[idx]
	start := 0
	for i := 0; i < idx; i++ {
		start += len(t.blocks[i].rows)
	}
	old := len(block.rows)
	rows, controls := block.expand.Rows(t.width)
	prevLast, prevExists, prevSpaced := t.gapForBlock(idx)
	rows, controls = withGap(rows, controls, prevLast, prevExists, prevSpaced, block.spaced)
	block.rows, block.controls = rows, controls

	lines := make([]string, 0, len(t.lines)+len(rows)-old)
	lines = append(lines, t.lines[:start]...)
	lines = append(lines, rows...)
	lines = append(lines, t.lines[start+old:]...)
	t.lines = lines
	return len(rows) - old
}

// rerenderBlock redraws block idx after its expandable part changed, keeping
// the reader's window anchored on what it was showing.
func (t *transcriptState) rerenderBlock(idx int) {
	delta := t.redrawBlock(idx)
	t.SelectionClear()
	t.resetHover()
	// A reader who was scrolled up keeps the row they were looking at: the
	// revealed rows land where the clicked control was. A reader following the
	// live output keeps following it, so the expansion shows at the bottom.
	if delta != 0 && t.offset > 0 {
		t.offset = max(0, len(t.lines)-t.height-t.viewStart)
	}
	t.trim()
	t.clamp()
}

// SelectionStart begins a drag selection at a screen cell: y is the row of the
// frame the transcript occupies (0 = the first row drawn), x the column.
func (t *transcriptState) SelectionStart(y, x int) {
	pos := t.cellAt(y, x)
	t.selAnchor = pos
	t.selCursor = pos
	t.selActive = true
}

// SelectionExtend moves the loose end of the drag selection to a screen cell.
func (t *transcriptState) SelectionExtend(y, x int) {
	if !t.selActive {
		return
	}
	t.selCursor = t.cellAt(y, x)
}

// SelectionClear drops the selection: a drag that covered no text leaves
// nothing to copy, so the highlight goes away instead of staying behind.
func (t *transcriptState) SelectionClear() {
	t.selActive = false
}

// SelectionText is the plain text covered by the drag selection, one line per
// transcript row, without the styles and without trailing padding. It is empty
// when the drag covered no text at all.
func (t *transcriptState) SelectionText() string {
	if !t.selActive {
		return ""
	}
	start, end := t.selEnds()
	if start == end || start.row >= len(t.lines) {
		return ""
	}
	if end.row >= len(t.lines) {
		end.row = len(t.lines) - 1
	}

	// One empty string per row the selection touches (a row whose selection
	// starts past its end contributes nothing), so the rows keep their place in
	// the joined text.
	var out []string
	for row := start.row; row <= end.row; row++ {
		from, to, ok := t.selectionSpan(row)
		if !ok {
			continue
		}
		out = append(out, selectionRowText(t.lines[row], from, to))
	}
	text := strings.TrimRight(strings.Join(out, "\n"), "\n")
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return text
}

// cellAt maps a screen cell of the transcript region to a transcript position,
// clamped to the rows and columns that exist.
func (t *transcriptState) cellAt(y, x int) cellPos {
	row := t.viewStart + max(0, y)
	if row >= len(t.lines) {
		row = len(t.lines) - 1
	}
	if row < 0 {
		row = 0
	}
	if x < 0 {
		x = 0
	}
	return cellPos{row: row, col: x}
}

// highlighted draws row i, painting the part covered by the selection.
func (t *transcriptState) highlighted(i int) string {
	line := t.lines[i]
	if !t.selActive {
		return line
	}
	start, end := t.selEnds()
	if start == end {
		return line
	}
	from, to, ok := t.selectionSpan(i)
	if !ok {
		return line
	}
	return highlightSpan(line, from, to)
}

// selEnds returns the selection ordered top-to-bottom.
func (t *transcriptState) selEnds() (cellPos, cellPos) {
	start, end := t.selAnchor, t.selCursor
	if end.row < start.row || (end.row == start.row && end.col < start.col) {
		start, end = end, start
	}
	return start, end
}

// selectionSpan is the [from,to) column window of row i the selection covers;
// ok is false when the row is not part of it. The span itself is shared with the
// input bar's selection (see selectionSpan in input_selection.go), so both copy
// exactly the cells they highlight.
func (t *transcriptState) selectionSpan(i int) (int, int, bool) {
	if !t.selActive {
		return 0, 0, false
	}
	start, end := t.selEnds()
	return selectionSpan(start, end, i)
}
