package main

import (
	"fmt"
	"strings"
	"time"

	"fyc/config"
	"fyc/ui"

	tea "github.com/charmbracelet/bubbletea"
)

// generationDoneMsg ends a turn. startedTurn tells whether the submitted input
// actually opened one (a slash command prints but produces no turn): only a real
// turn closes a transcript boundary.
type generationDoneMsg struct{ startedTurn bool }

type chatModel struct {
	session *ChatSession
	sink    *ui.TerminalOutputSink
	input   ui.InputModel

	width  int
	height int

	generating            bool
	suppressGeneratingMsg bool
	quitting              bool

	reasoning ui.ReasoningView

	spinnerLabel string
	// toolRunning is the tool call currently executing, or empty: it keeps the
	// heading's placeholder up from the call's first moment, before the provider
	// starts its own spinner.
	toolRunning string
	// activeSpinnerLabel is the label of the tool call currently running. Unlike
	// spinnerLabel (what is drawn) it survives a pause/resume cycle: a permission
	// prompt releases the terminal and clears the transient lines, and on resume
	// the spinner is restored so a long tool (e.g. sh) stays visible while it runs.
	activeSpinnerLabel string
	spinnerFrame       int
	diffActive         bool
	diffAdd            int
	diffDel            int
	diffLabel          string

	textBuf string

	spinnerTickScheduled bool
	// cursorBlinkScheduled keeps one blink ticker alive at a time.
	cursorBlinkScheduled bool
	statsProviderInfo    string
	// statsMissText is the cache miss of the last request ("cache miss: 3.2k/48k"),
	// drawn next to the context gauge it belongs with. Empty when the provider
	// reported nothing about caching.
	statsMissText string
	statsHookText string
	// contextUsed/contextMax feed the context gauge drawn under the provider
	// line. Both are re-measured on every stats update (a finished turn, a
	// model switch, a settings change) instead of at render time: the estimate
	// walks the whole history, and View runs on every keystroke. A zero max
	// means the catalog does not document the window, and no gauge is drawn.
	contextUsed   int
	contextMax    int
	subagentPanel *ui.SubagentPanel

	// transcript is non-nil only in alt-screen mode (config alt_screen): the
	// completed output is kept here, in the running program, because the
	// alternate screen has no scrollback to hold it.
	transcript    *transcriptState
	streamAttempt *transcriptState

	// modal is an interactive screen (a permission selector, a settings menu, a
	// typed confirmation) hosted inside the frame instead of in a nested
	// program, which in alt-screen mode would drop the user out of the TUI. Nil
	// when the inline REPL runs it as a nested program or when nothing is open.
	modal tea.Model
	// modalReply hands the finished model back to the goroutine waiting for it
	// (see ui.runInApp); nil when no modal is open.
	modalReply chan tea.Model

	// copyNotice is the one-line confirmation of the last drag-selection copy,
	// empty when there is nothing to say.
	copyNotice    string
	copyNoticeErr bool

	// notice is the transient line above the input: the outcome of a command
	// run while the model was generating (see liveCommandDoneMsg). It never
	// reaches the transcript, which belongs to the turn in flight, and clears
	// itself after noticeTTL. noticeSeq tells a stale timer from the current
	// notice.
	notice    string
	noticeSeq uint64

	// inputSel is a drag selection inside the input bar. The transcript keeps
	// its own selection; the input rows are redrawn from the model on every
	// frame, so their selection is anchored in the rows that were drawn. It is
	// the one selection that survives its drag: the next key acts on it (see
	// applyInputSelection).
	inputSel rowsSelection
	// lastClick is the last press on the prompt bar and how many presses in a
	// row it continues: the second selects the word under the pointer and the
	// third the whole line (see selectClicks).
	lastClick inputClick

	// hit is the geometry of the clickable parts of the last frame (the mode
	// badge and the "rows below" hint). It hangs off a pointer because View
	// runs on a copy of the model: the mouse has to be matched against the rows
	// that are on screen. Nil in the inline REPL, which owns no frame.
	hit *frameHit

	// hover is the clickable part under the pointer: it is what highlights the
	// button and tells the user the part can be clicked.
	hover hoverTarget

	// scrollDrag is a drag of the transcript scrollbar in progress, and
	// scrollGrab how many rows into the thumb it started (-1 when the press
	// landed on the track): the thumb keeps that grab while it is dragged.
	scrollDrag bool
	scrollGrab int
}

func newChatModel(session *ChatSession, sink *ui.TerminalOutputSink, history []string, sp ui.SuggestionProvider) chatModel {
	m := chatModel{
		session:           session,
		sink:              sink,
		input:             ui.NewInputModel(history, sp),
		width:             80,
		height:            24,
		reasoning:         ui.NewReasoningView(80, 7),
		statsProviderInfo: currentProviderLine(),
	}
	m.refreshContextBar()
	return m
}

// refreshContextBar re-measures the context the next request would carry and
// the window the active model documents for it. It runs where the status rows
// are updated, never inside View: the estimate walks the whole history, and a
// resumed session has hundreds of messages in it.
func (m *chatModel) refreshContextBar() {
	m.contextUsed = contextTokens(m.session)
	m.contextMax = contextWindowTokens(config.Get())
}

// enableAltScreen switches the chat to the full-screen transcript: completed
// output goes into transcript instead of the terminal scrollback. seed holds the
// blocks printed before the program started (banner, tips, start-up notices),
// which the alternate screen would otherwise hide.
func (m *chatModel) enableAltScreen(seed []string, header ...func(int) string) {
	blocks := make([]ui.SeedBlock, 0, len(seed))
	for _, text := range seed {
		blocks = append(blocks, ui.SeedBlock{Text: text})
	}
	m.enableAltScreenBlocks(blocks, header...)
}

// enableAltScreenBlocks is enableAltScreen for a seed that mixes rendered text
// with expandable tool results (the replayed conversation).
func (m *chatModel) enableAltScreenBlocks(seed []ui.SeedBlock, header ...func(int) string) {
	m.transcript = &transcriptState{}
	m.hit = &frameHit{}
	for i, block := range seed {
		switch {
		case i == 0 && len(header) > 0:
			m.transcript.AppendRendered(header[0], m.width)
			m.transcript.preamble = len(m.transcript.blocks)
		case block.Turn:
			m.transcript.CloseTurn()
		case block.Tool != nil:
			m.transcript.AppendTool(block.Tool)
		case block.Prompt:
			text := block.Text
			m.transcript.AppendMessage(func(width int) string { return ui.WrapBlock(text, width) }, m.width)
		default:
			text := block.Text
			m.transcript.AppendRendered(func(width int) string { return ui.WrapBlock(text, width) }, m.width)
		}
	}
}

func (m chatModel) Init() tea.Cmd {
	// Start the status-bar hook once the program is running: sending to a
	// Program before Run panics, so main cannot do it before prog.Run().
	hook := func() tea.Msg {
		startStatusHook(m.session)
		return nil
	}
	return tea.Batch(hook, ui.CursorBlinkCmd())
}

func (m chatModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	// A hosted modal owns the keyboard and the mouse while it is open: only the
	// chat's own stream traffic (spinner, stats, hook lines) keeps flowing
	// underneath it.
	if cmd, handled := m.modalUpdate(msg); handled {
		return m, cmd
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.transcript != nil {
			m.transcript.Resize(msg.Width)
			if m.streamAttempt != nil {
				m.streamAttempt.Resize(msg.Width)
			}
		}
		// The rows of the input bar (and with them the cells of a selection in
		// it) belong to the frame that was drawn at the old width.
		m.inputSel.clear()
		m.reasoning.Resize(msg.Width, reasoningHeight(msg.Height))
		// The markdown singleton is created at whatever width was current when
		// it was first used: without this sync a resize keeps every rendered
		// line at the old width and they overflow the (now narrower) terminal.
		ui.GetStreamRenderer().SetWidth(msg.Width)
		updated, cmd := m.input.UpdateComponent(msg)
		m.input = updated
		cmds = append(cmds, cmd)
		if m.modal != nil {
			var modalCmd tea.Cmd
			m.modal, modalCmd = m.modal.Update(m.modalSize())
			cmds = append(cmds, m.wrapModalCmd(modalCmd))
		}

	case tea.KeyMsg:
		if m.input.HistorySearchActive() {
			m.inputSel.clear()
			updated, cmd := m.input.UpdateComponent(msg)
			m.input = updated
			return m, cmd
		}
		if msg.Type == tea.KeyCtrlC {
			if m.generating {
				// Interrupt the turn: cancelling its context aborts the provider
				// stream AND stops a tool that is running (e.g. sh), without
				// quitting the program. A turn that has not registered its
				// context yet (ProcessInput is still preparing the prompt) latches
				// the interrupt, so a ctrl+c before the first token still lands
				// instead of being dropped. Only an idle ctrl+c quits.
				m.session.interruptTurn()
				return m, nil
			}
			m.quitting = true
			return m, tea.Quit
		}
		if m.handleScrollKey(msg) {
			m.inputSel.clear()
			return m, nil
		}
		// A key is what consumes a drag selection of the input bar: it is the
		// one selection that outlives the drag, so the next keystroke acts on
		// what it covers (see applyInputSelection).
		if m.applyInputSelection(msg) {
			return m, nil
		}
		// Typing goes on while the model works: the input decides what a
		// submit is allowed to do (see InputSubmitMsg), so it is never
		// disabled.
		updated, cmd := m.input.UpdateComponent(msg)
		m.input = updated
		cmds = append(cmds, cmd)

	case tea.MouseMsg:
		// Alt-screen mode owns its scrollback, so the wheel normally belongs to
		// the transcript. Without mouse reporting the terminal would send arrow
		// keys instead and the input would walk its history. In the inline REPL
		// the terminal keeps the mouse for itself on purpose.
		if m.transcript == nil {
			break
		}
		// The suggestion window gets first refusal: its coordinates are relative
		// to the input origin recorded from the last actually drawn frame.
		inputMouse := msg.Button == tea.MouseButtonLeft ||
			msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown
		if msg.Action == tea.MouseActionPress && inputMouse && m.hit != nil && m.hit.inputOK {
			local := msg
			local.Y -= m.hit.inputRow
			updated, cmd, handled := m.input.UpdateMouse(local)
			if handled {
				m.input = updated
				return m, cmd
			}
		}
		// All-motion reporting delivers pointer moves with no button pressed:
		// that is what lets the status-bar parts behave like buttons.
		if msg.Action == tea.MouseActionMotion && msg.Button == tea.MouseButtonNone {
			if m.hit != nil && m.hit.inputOK {
				local := msg
				local.Y -= m.hit.inputRow
				m.input = m.input.UpdateHover(local)
			} else {
				m.input = m.input.ClearHover()
			}
			m.hover = m.hitAt(msg.X, msg.Y)
			// The expandable rows of the transcript are buttons too: hover is
			// what tells the user the marker can be clicked. The scrollbar is
			// drawn over the row, so nothing under it lights up.
			switch {
			case m.hover != hoverNone:
				m.transcript.ClearHover()
			case m.scrollBarRow(msg.X, msg.Y) >= 0:
				m.transcript.ClearHover()
			default:
				m.transcript.HoverAt(msg.X, msg.Y)
			}
			return m, nil
		}
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			m.transcript.ScrollUp(mouseScrollRows)
		case tea.MouseButtonWheelDown:
			m.transcript.ScrollDown(mouseScrollRows)
		}
		m.dropStaleHover()
		// A press that lands on a button is a click, not the start of a text
		// selection: the drag would otherwise highlight the status bar too.
		if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
			// A chain of clicks only goes on along presses on the same cell of
			// the prompt bar: any other press ends it.
			previousClick := m.lastClick
			m.lastClick.reset()
			switch m.hitAt(msg.X, msg.Y) {
			case hoverMode:
				return m, m.toggleAutoModeCmd()
			case hoverScrollBack:
				m.transcript.Follow()
				m.hover = hoverNone
				return m, nil
			}
			// A press on the scrollbar drags its thumb: it moves the window
			// instead of starting a text selection over the rows it covers.
			if row := m.scrollBarRow(msg.X, msg.Y); row >= 0 {
				m.transcript.SelectionClear()
				m.inputSel.clear()
				m.scrollDrag = true
				m.scrollGrab = -1
				if grab, onThumb := m.transcript.ThumbGrab(row); onThumb {
					m.scrollGrab = grab
				}
				m.transcript.ScrollToRow(row, m.scrollGrab)
				m.hover = hoverNone
				return m, nil
			}
			// A press on an expandable row is a button press, not the start of
			// a text selection: the toggle redraws the block in place.
			if m.transcript.ToggleAt(msg.X, msg.Y) {
				m.hover = hoverNone
				return m, nil
			}
			// The input bar is the one part of the frame the transcript does
			// not own: a press there starts a selection of the typed text
			// instead of a transcript row.
			if row := m.inputRowAt(msg.Y); row >= 0 {
				m.transcript.SelectionClear()
				cell, now := cellPos{row: row, col: msg.X}, time.Now()
				clicks := previousClick.next(cell, now)
				m.lastClick = inputClick{count: clicks, at: now, cell: cell}
				// A second press selects the word under the pointer and a third
				// one the whole line, the way a terminal does: the release copies
				// it like a drag's, and the selection stays painted for the next
				// key.
				if clicked, ok := m.selectClicks(row, msg.X, clicks); ok {
					return clicked, nil
				}
				m.inputSel.start(row, msg.X)
				// A click is also a caret move: the press starts the drag, but
				// with no drag it must leave the cursor where the pointer is.
				m.input = m.input.CursorAt(row, msg.X)
				return m, nil
			}
		}
		if msg.Button == tea.MouseButtonLeft || msg.Action == tea.MouseActionRelease {
			// A drag of the scrollbar keeps scrolling wherever the pointer
			// wanders: it is the bar's own gesture, never a text selection.
			if m.scrollDrag {
				switch msg.Action {
				case tea.MouseActionMotion:
					m.transcript.ScrollToRow(m.scrollBarTarget(msg.Y), m.scrollGrab)
				case tea.MouseActionRelease:
					m.scrollDrag = false
				}
				return m, nil
			}
			// A drag that began on the input bar stays there: its rows are
			// redrawn from the model on every frame and end where it does.
			if m.inputSel.active {
				switch msg.Action {
				case tea.MouseActionMotion:
					m.inputSel.extend(m.inputRowNear(msg.Y), msg.X)
				case tea.MouseActionRelease:
					rows, gutters := m.inputRows()
					text := m.inputSel.text(rows, gutters)
					if text == "" {
						// A press with no drag selects nothing: it only
						// dismisses whatever was selected before.
						m.inputSel.clear()
						break
					}
					// Unlike the transcript's, this selection survives the
					// release: it stays painted, and the next key acts on it —
					// select and delete in one go (applyInputSelection). The copy
					// is still taken, so a selection is not just a deletion.
					cmds = append(cmds, copySelectionCmd(text))
				}
				return m, tea.Sequence(nonNil(cmds)...)
			}
			switch msg.Action {
			case tea.MouseActionPress:
				m.inputSel.clear()
				m.transcript.SelectionStart(msg.Y, msg.X)
			case tea.MouseActionMotion:
				m.transcript.SelectionExtend(msg.Y, msg.X)
			case tea.MouseActionRelease:
				// The terminal has no clipboard of its own in alt screen, so a
				// selection is only useful if it is copied on release. The text
				// now lives in the clipboard, so the highlight goes away with it.
				text := m.transcript.SelectionText()
				m.transcript.SelectionClear()
				if text != "" {
					cmds = append(cmds, copySelectionCmd(text))
				}
			}
		}
		return m, tea.Sequence(nonNil(cmds)...)
	case ui.InputEnterIdleMsg:
		updated, cmd := m.input.UpdateComponent(msg)
		m.input = updated
		cmds = append(cmds, cmd)

	case ui.InputSubmitMsg:
		input := strings.TrimRight(msg.Value, "\n")
		if strings.TrimSpace(input) == "" {
			return m, nil
		}
		if m.generating {
			// The turn is still running, so only the commands that touch
			// display/behaviour state may run: they are dispatched beside it and
			// answer through the transient notice, because the transcript is
			// being written by the model. Everything else — a prompt, a mode, a
			// command that rewrites the conversation — waits, and the typed text
			// stays in the input.
			if !liveSlashCommand(input) {
				m.input = m.input.RetainDraft()
				return m, m.setNotice(noticeBlockedMsg(input), true)
			}
			m.input = m.input.ResetForNext()
			cmds = append(cmds, m.liveCommandCmd(strings.TrimSpace(input)))
			return m, tea.Sequence(nonNil(cmds)...)
		}
		if input == "exit" || input == "/exit" {
			m.quitting = true
			return m, tea.Quit
		}
		m.generating = true
		// The generating hint is animated (the spinner glyph and the colour
		// sweeping over it), and nothing else may be ticking yet: the first
		// token can be seconds away.
		cmds = append(cmds, m.scheduleSpinnerTick())
		// A ctrl+c that no turn consumed (a command that never started a turn)
		// must not abort this one: every submit begins with an empty latch.
		m.session.clearInterrupt()
		// A new turn is the reader's own action: jump back to the live output
		// instead of leaving them on the rows they had scrolled to.
		if m.transcript != nil {
			m.transcript.Follow()
		}
		// Whatever the previous turn left in the notice is stale: this submit
		// prints into the conversation like any other.
		m.notice = ""
		trimmed := strings.TrimSpace(input)
		m.suppressGeneratingMsg = trimmed == "/tools" || strings.HasPrefix(trimmed, "/tools ") ||
			trimmed == "/provider" || strings.HasPrefix(trimmed, "/provider ") ||
			trimmed == "/model" || strings.HasPrefix(trimmed, "/model ")
		m.input = m.input.ResetForNext()
		// The prompt and its rule are one block: the transcript separates blocks
		// with an empty row, so two blocks would put the rule on its own
		// paragraph instead of under the prompt.
		cmds = append(cmds, m.printMessageCmd(ui.RenderSubmittedPrompt(input)+"\n"+
			ui.SeparatorStyle.Render(strings.Repeat("─", max(20, m.width-1)))))
		cmds = append(cmds, func() tea.Msg {
			session := m.session
			session.ProcessInput(input)
			return generationDoneMsg{startedTurn: session.turnStarted}
		})

	case ui.InputCancelMsg:
		m.quitting = true
		return m, tea.Quit

	case generationDoneMsg:
		m.generating = false
		m.suppressGeneratingMsg = false
		m.streamAttempt = nil
		cmds = append(cmds, m.flushTextCmd())
		cmds = append(cmds, m.finishReasoningCmd())
		m.clearTransient()
		m.clearToolRunning()
		m.statsProviderInfo = currentProviderLine()
		// The boundary comes after the flush: the tail of the turn belongs to the
		// turn, and /undo has to retract it with the rest.
		if m.transcript != nil && msg.startedTurn {
			m.transcript.CloseTurn()
		}
		// Not every provider reports prompt tokens, and then no stats message
		// arrives at all: the gauge still has to follow the history it grew.
		m.refreshContextBar()

	case ui.StreamAttemptBeginMsg:
		supported := m.transcript != nil && m.streamAttempt == nil
		if supported {
			m.flushTextCmd()
			m.finishReasoningCmd()
			m.clearTransient()
			m.streamAttempt = m.transcript.Clone()
		}
		msg.Reply <- supported

	case ui.StreamAttemptRollbackMsg:
		restored := m.transcript != nil && m.streamAttempt != nil
		if restored {
			*m.transcript = *m.streamAttempt.Clone()
			m.transcript.SelectionClear()
			m.textBuf = ""
			m.reasoning = ui.NewReasoningView(m.width, reasoningHeight(m.height))
			m.clearLive()
			m.clearTransient()
			m.activeSpinnerLabel = ""
			m.copyNotice = ""
			m.hover = hoverNone
		}
		msg.Reply <- restored

	case ui.StreamAttemptEndMsg:
		m.streamAttempt = nil

	case ui.StreamTurnCloseMsg:
		// A replayed conversation (a session switch) closes its turns through the
		// sink, exactly like the live path does.
		if m.transcript != nil {
			m.transcript.CloseTurn()
		}

	case ui.StreamTurnAlignMsg:
		// Compaction summarized turns away: their boundaries must go with them, or
		// the next undo would cut at a position that no longer exists.
		if m.transcript != nil {
			m.transcript.AlignTurns(msg.Turns)
		}

	case ui.StreamTurnRewindMsg:
		// /undo asks the frame to retract the rows of the turns it is discarding.
		// The reply is synchronous: the command is blocked on it, and only this
		// frame knows what it drew.
		if m.transcript == nil {
			msg.Reply <- -1
			break
		}
		m.textBuf = ""
		m.clearTransient()
		m.finishReasoningCmd()
		m.reasoning = ui.NewReasoningView(m.width, reasoningHeight(m.height))
		m.clearLive()
		m.copyNotice = ""
		m.hover = hoverNone
		msg.Reply <- m.transcript.RewindTurns(msg.Turn)
		m.refreshContextBar()
	case ui.StreamResetMsg:
		cmds = append(cmds, m.flushTextCmd())
		cmds = append(cmds, m.finishReasoningCmd())
		m.clearTransient()

	case ui.StreamTextMsg:
		cmds = append(cmds, m.finishReasoningCmd())
		m.spinnerLabel = ""
		m.textBuf += msg.Token
		cmds = append(cmds, m.flushCompletedTextCmds()...)

	case ui.StreamReasoningMsg:
		cmd := m.reasoning.Append(msg.Delta)
		m.syncActivity()
		cmds = append(cmds, cmd)

	case ui.ReasoningTickMsg:
		m.spinnerFrame++ // the placeholder on the heading keeps moving
		cmds = append(cmds, m.reasoning.Tick())
		m.syncActivity()

	case ui.StreamToolStartMsg:
		// The call opens the group of the run, so it is one block from its first
		// moment to its last result; what it is doing stays a placeholder on the
		// heading (see syncActivity).
		m.toolRunning = msg.Label
		m.syncActivity()

	case ui.StreamSpinnerStartMsg:
		cmds = append(cmds, m.finishReasoningCmd())
		m.spinnerLabel = msg.Label
		m.activeSpinnerLabel = msg.Label
		m.syncActivity()
		cmds = append(cmds, m.scheduleSpinnerTick())

	case ui.StreamSpinnerStopMsg:
		m.spinnerLabel = ""
		m.activeSpinnerLabel = ""
		m.syncActivity()

	case ui.CursorBlinkMsg:
		// The input bar draws its own cursor, so the program blinks it.
		m.cursorBlinkScheduled = false
		m.input.Blink()
		cmds = append(cmds, m.scheduleCursorBlink())

	case ui.SpinnerTickMsg:
		m.spinnerTickScheduled = false
		m.syncActivity()
		if m.subagentPanel != nil {
			m.subagentPanel.Tick()
			cmds = append(cmds, m.scheduleSpinnerTick())
		} else if m.spinnerLabel != "" || m.diffActive || m.generating {
			// A turn in flight ticks too, even with no label of its own: the
			// generating hint animates for as long as it is on screen.
			m.spinnerFrame++
			cmds = append(cmds, m.scheduleSpinnerTick())
		}

	case ui.StreamDiffCraftMsg:
		cmds = append(cmds, m.finishReasoningCmd())
		m.spinnerLabel = ""
		m.diffActive = true
		m.diffAdd = msg.Add
		m.diffDel = msg.Del
		m.diffLabel = msg.Label
		m.syncActivity()
		cmds = append(cmds, m.scheduleSpinnerTick())

	case ui.StreamDiffCraftDoneMsg:
		// The patch being written is the work in progress: the counters go with
		// it, on the heading and in the open list.
		m.diffActive = false
		m.syncActivity()

	case ui.StreamToolOutputMsg:
		m.textBuf = strings.TrimRight(m.textBuf, "\n\r ")
		cmds = append(cmds, m.flushTextCmd())
		cmds = append(cmds, m.finishReasoningCmd())
		m.clearTransient()
		m.subagentPanel = nil
		m.clearToolRunning()
		if m.transcript != nil {
			// The transcript keeps the whole result: the marker row is a button
			// that expands what the inline REPL only truncates.
			m.transcript.AppendTool(ui.NewToolOutput(msg.Label, msg.Result, msg.Detail))
			break
		}
		cmds = append(cmds, m.printCmd(ui.FormatToolOutput(msg.Label, msg.Result, m.width, ui.ToolOutputRows)))

	case ui.StreamToolBlockMsg:
		// An already-formatted tool result (session replay): the transcript
		// keeps it expandable, the inline REPL prints it once.
		cmds = append(cmds, m.flushTextCmd())
		cmds = append(cmds, m.finishReasoningCmd())
		if msg.Tool == nil {
			break
		}
		m.clearToolRunning()
		if m.transcript != nil {
			m.transcript.AppendTool(msg.Tool)
			break
		}
		cmds = append(cmds, m.printCmd(ui.FormatToolOutput(msg.Tool.Label, msg.Tool.Result, m.width, ui.ToolOutputRows)))

	case ui.StreamInterruptMsg:
		cmds = append(cmds, m.flushTextCmd())
		cmds = append(cmds, m.finishReasoningCmd())
		m.clearTransient()
		m.clearToolRunning()
		cmds = append(cmds, m.printCmd(""))

	case ui.StreamNewlineMsg:
		m.textBuf += "\n"

	case ui.StreamStatsMsg:
		if msg.ProviderInfo != "" {
			m.statsProviderInfo = msg.ProviderInfo
		}
		if msg.TokenStats != "" {
			m.statsMissText = msg.TokenStats
		}
		// The stats arrive at the end of a turn and on every change of the
		// provider row (model switch, temperature, auto mode), which is exactly
		// when the gauge has to be re-measured.
		m.refreshContextBar()

	case ui.StreamHookLineMsg:
		// A background refresh of the status-bar hook: an empty text clears the
		// line (e.g. the hook was disabled), a non-empty one replaces it.
		m.statsHookText = msg.Text

	case ui.StreamFinalizeMsg:
		cmds = append(cmds, m.flushTextCmd())
		cmds = append(cmds, m.finishReasoningCmd())
		m.clearTransient()

	case ui.StreamPauseMsg:
		cmds = append(cmds, m.flushTextCmd())
		cmds = append(cmds, m.finishReasoningCmd())
		m.clearTransient()
		if msg.Ready != nil {
			cmds = append(cmds, func() tea.Msg {
				close(msg.Ready)
				return nil
			})
		}

	case ui.StreamPrintMsg:
		// A block that is already rendered (session replay): nothing may be
		// waiting in the markdown buffer, and the text must not be re-rendered.
		cmds = append(cmds, m.flushTextCmd())
		cmds = append(cmds, m.finishReasoningCmd())
		if strings.TrimSpace(msg.Text) != "" {
			if msg.Prompt {
				cmds = append(cmds, m.printMessageCmd(msg.Text))
			} else {
				cmds = append(cmds, m.printCmd(msg.Text))
			}
		}
	case ui.StreamResumeMsg:
		// A nested program (permission prompt, questionary, ...) released the
		// terminal and cleared the transient lines: if a tool is still running,
		// bring its spinner back so the wait stays visible while it executes.
		if m.activeSpinnerLabel != "" {
			m.spinnerLabel = m.activeSpinnerLabel
			cmds = append(cmds, m.scheduleSpinnerTick())
		}
	case ui.StreamSubagentPanelMsg:
		if p, ok := msg.Panel.(*ui.SubagentPanel); ok {
			m.subagentPanel = p
		}
	case clipboardCopiedMsg:
		switch {
		case msg.err != nil:
			m.copyNotice = "copy failed: " + msg.err.Error()
			m.copyNoticeErr = true
		case msg.source == "osc52":
			// OSC 52 is fire-and-forget: the write proves nothing, and VTE
			// terminals drop the sequence without a word, so this branch must
			// never read as a confirmation when the terminal cannot honour it.
			if !ui.OSC52TerminalSupport() {
				m.copyNotice = fmt.Sprintf("not copied: this terminal ignores OSC 52 (%d line(s))", msg.lines)
				m.copyNoticeErr = true
				break
			}
			m.copyNotice = fmt.Sprintf("copied %d line(s) via OSC 52 · unconfirmed", msg.lines)
			m.copyNoticeErr = false
		default:
			m.copyNotice = fmt.Sprintf("copied %d line(s) to the clipboard", msg.lines)
			m.copyNoticeErr = false
		}
		cmds = append(cmds, copyNoticeExpired())
	case copyNoticeExpiredMsg:
		m.copyNotice = ""
		m.copyNoticeErr = false
	case liveCommandDoneMsg:
		// A command that printed nothing (a dismissed menu) has nothing to say:
		// closing its prompt already is the feedback.
		if strings.TrimSpace(msg.text) == "" {
			break
		}
		cmds = append(cmds, m.setNotice(msg.text, false))
	case noticeExpiredMsg:
		if msg.seq == m.noticeSeq {
			m.notice = ""
		}
	case ui.StreamModelMsg:
		// An interactive screen asked for while the chat owns the terminal (a
		// permission confirmation, /tools, /sessions, a typed confirm): host it
		// in the frame instead of a nested program, which would leave the
		// alternate screen, and answer through the message's reply channel.
		m.modal = msg.Model
		if m.transcript != nil {
			m.modal = ui.WithMouseButtons(m.modal)
		}
		m.modalReply = msg.Reply
		var cmd tea.Cmd
		m.modal, cmd = m.modal.Update(m.modalSize())
		cmds = append(cmds, m.wrapModalCmd(cmd), m.wrapModalCmd(m.modal.Init()))
	case modalDoneMsg:
		if m.modalReply != nil {
			m.modalReply <- ui.WithoutMouseButtons(m.modal)
			m.modalReply = nil
		}
		m.modal = nil
	}
	return m, tea.Sequence(nonNil(cmds)...)
}

func (m chatModel) View() string {
	if m.quitting {
		return ""
	}
	if m.transcript != nil {
		return m.altScreenView()
	}
	// The view is the only thing Bubble Tea truncates for us; clamping it keeps
	// a stray over-wide part (a hook line, a panel row) from wrapping and
	// shifting the whole frame.
	return ui.ClampBlock(strings.TrimRight(strings.Join(m.liveParts(), "\n"), "\n"), m.width)
}

// liveParts is everything drawn below the completed output: in-progress
// reasoning, the live text tail, the status bar and the input. In the inline
// REPL it is the whole view (the transcript lives in the scrollback); in
// alt-screen mode it is the frame pinned to the bottom.
func (m chatModel) liveParts() []string {
	parts, _, _ := m.livePartsIndexed()
	return parts
}

// livePartsIndexed also reports which part is the status line (provider,
// temperature, mode), because the mode badge is clickable in alt-screen mode
// and its screen row has to be computed, and which part is the input. Both are
// -1 when not drawn.
func (m chatModel) livePartsIndexed() ([]string, int, int) {
	cur := m.currentOutputParts()
	rest, statusIdx, inputIdx := m.bottomPartsIndexed()
	if statusIdx >= 0 {
		statusIdx += len(cur)
	}
	if inputIdx >= 0 {
		inputIdx += len(cur)
	}
	return append(cur, rest...), statusIdx, inputIdx
}

// currentOutputParts is the output still being produced: reasoning, the
// subagent panel, spinners, the patch counter and the live text tail. In the
// inline REPL it is drawn above the status bar; in alt-screen mode it is not
// pinned to the input but appended to the scrolling transcript, so it never
// covers the history and never makes the first messages jump from the bottom.
// toolLine is a one-line spinner: the frame glyph and the label of the work in
// progress.
func (m chatModel) toolLine(label string) string {
	return fmt.Sprintf("%s %s", ui.SpinnerFrame(m.spinnerFrame), label)
}

func (m chatModel) currentOutputParts() []string {
	var parts []string
	// Once a run is collecting, its work in progress belongs to the group: the
	// heading carries a placeholder and the trace unfolds inside the list, so no
	// command line is ever drawn beside the group.
	grouped := m.transcript != nil && m.transcript.GroupOpen()
	if m.reasoning.Active() && !grouped {
		parts = append(parts, m.reasoning.View())
	}
	if m.subagentPanel != nil && !m.subagentPanel.AllDone() {
		parts = append(parts, m.subagentPanel.View(m.width))
	}
	if m.spinnerLabel != "" && !grouped {
		parts = append(parts, m.toolLine(m.spinnerLabel))
	}
	if m.diffActive && !grouped {
		label := m.diffLabel
		if label == "" {
			label = "patching file"
		}
		parts = append(parts, fmt.Sprintf("%s %s  %s  %s", ui.SpinnerFrame(m.spinnerFrame), label, ui.AddStyle.Render(fmt.Sprintf("+%d", m.diffAdd)), ui.DeleteStyle.Render(fmt.Sprintf("-%d", m.diffDel))))
	}
	if strings.TrimSpace(m.textBuf) != "" {
		lines := strings.Split(m.textBuf, "\n")
		visible := lines
		if len(lines) > 5 {
			visible = lines[len(lines)-5:]
		}
		tail := strings.Join(visible, "\n")
		parts = append(parts, ui.DimStyle.Render(tail))
	}
	return parts
}

// bottomPartsIndexed is what always stays pinned under the output: the
// generating hint, its notices, the input (or the open modal) bracketed by its
// two rules and, on the last row, the hook line, the token stats and the context
// gauge. It also reports which part is the status line and which one is the
// input (or modal), or -1.
func (m chatModel) bottomPartsIndexed() ([]string, int, int) {
	statusIdx, inputIdx := -1, -1
	var parts []string

	// The hint is only true while the input is the thing on screen: an open
	// modal owns enter and ctrl+c.
	if m.generating && !m.suppressGeneratingMsg && m.modal == nil {
		// Enter is not dead while the model works: the display/behaviour
		// commands still run (see liveSlashCommand), everything else waits.
		// The colour sweeps over the message with the spinner frame, so the
		// wait stays visibly alive even before the first token arrives.
		parts = append(parts, ui.SpinnerFrame(m.spinnerFrame)+" "+
			ui.SweepText("generating… /commands still run, ctrl+c to interrupt", m.spinnerFrame))
	}
	if m.copyNotice != "" {
		style := ui.DimStyle
		if m.copyNoticeErr {
			style = ui.DeleteStyle
		}
		parts = append(parts, style.Render(m.copyNotice))
	}
	if m.notice != "" {
		// The notice sits right above the input bar — just over the rule that
		// carries the provider values — as close as possible to the command it
		// reports, and goes away with its own timer.
		parts = append(parts, m.notice)
	}
	// The upper rule of the input bar carries the provider values at its end,
	// where it is interrupted: the row belongs to the input, not to the stats.
	if m.statsProviderInfo != "" {
		statusIdx = len(parts)
		parts = append(parts, m.providerStatusLine())
	}
	// An open modal takes the place of the input: same frame, no nested
	// program, so a confirmation or a menu never leaves the alt screen.
	inputIdx = len(parts)
	if m.modal != nil {
		parts = append(parts, ui.ClampBlock(m.modal.View(), m.width))
	} else {
		parts = append(parts, m.inputView())
	}
	// The input bar is bracketed: the rule under it is never interrupted, and
	// the last row carries the hook on the left, with the cache miss and the
	// context gauge pushed to the right edge. Each part is optional: the gauge
	// disappears when the catalog does not document the window (a bare context
	// figure takes its place), the cache miss when the provider reported
	// nothing about caching.
	parts = append(parts, ui.Rule(m.width))
	if row := ui.JoinRow(m.hookText(), m.contextStatusText(), m.width); row != "" {
		parts = append(parts, row)
	}
	return parts, statusIdx, inputIdx
}

// hookText is what the last row of the frame carries before the right-hand
// values: the custom status-bar hook line.
func (m chatModel) hookText() string {
	if m.statsHookText == "" {
		return ""
	}
	return ui.HookStyle.Render(m.statsHookText)
}

// contextStatusText is the right end of the last row: what the next request
// would carry — the gauge when the catalog documents the window, a bare figure
// when it does not, because a gauge without a maximum would be a lie and the row
// would otherwise be empty for every model the catalog does not describe — and
// then the cache miss of the last request, already styled by tokenStatsLine in
// the gauge's own text colour (the two belong to the same read-out).
func (m chatModel) contextStatusText() string {
	var parts []string
	right := ui.RenderContextBar(m.contextUsed, m.contextMax)
	if right == "" && m.contextUsed > 0 {
		right = ui.InfoStyle.Render("context " + ui.FormatTokenCount(m.contextUsed))
	}
	if right != "" {
		parts = append(parts, right)
	}
	if m.statsMissText != "" {
		parts = append(parts, m.statsMissText)
	}
	return strings.Join(parts, "  ")
}

// rowsBefore is how many rows the parts in front of idx occupy once joined.
func rowsBefore(parts []string, idx int) int {
	if idx <= 0 {
		return 0
	}
	prefix := strings.Join(parts[:idx], "\n")
	if prefix == "" {
		return 0
	}
	return strings.Count(prefix, "\n") + 1
}

// blockRows is how many rows the parts occupy once joined.
func blockRows(parts []string) int {
	if len(parts) == 0 {
		return 0
	}
	return strings.Count(strings.Join(parts, "\n"), "\n") + 1
}

// inputView draws the input bar, painting the drag selection over the rows it
// covers. The selection is anchored in the rendered rows, so it is applied to
// the same rendering the user dragged over, prompt gutter included.
func (m chatModel) inputView() string {
	rows, gutters := m.input.ViewRows()
	if !m.inputSel.active {
		return strings.Join(rows, "\n")
	}
	return strings.Join(m.inputSel.highlight(rows, gutters), "\n")
}

// inputRows is the input bar split into the rows it drew, with the prompt
// gutter of each: the coordinates of an input selection are rows of this
// rendering.
func (m chatModel) inputRows() ([]string, []int) {
	return m.input.ViewRows()
}

// selectClicks replaces the selection with what a multiple click on the prompt
// bar covers instead of starting a drag: the word under the pointer for a double
// click, the whole logical line — every row it was wrapped into, and nothing of
// the next line — from the third one on. ok is false when there is nothing to
// select there, and the press then starts a drag as usual.
func (m chatModel) selectClicks(row, col, clicks int) (chatModel, bool) {
	if clicks < 2 {
		return m, false
	}
	var startRow, startCol, endRow, endCol int
	var ok bool
	if clicks == 2 {
		startRow, startCol, endRow, endCol, ok = m.input.WordAt(row, col)
	} else {
		startRow, startCol, endRow, endCol, ok = m.input.LineAt(row)
	}
	if !ok {
		return m, false
	}
	m.inputSel.start(startRow, startCol)
	m.inputSel.extend(endRow, endCol)
	// The caret still goes where the pointer is, like a plain click.
	m.input = m.input.CursorAt(row, col)
	return m, true
}

// applyInputSelection consumes a drag selection of the input bar with a key
// press. Unlike the transcript's, it outlives its own drag, so it is the next
// keystroke that acts on it: a key that edits text deletes what is selected
// first — a typed rune then replaces it, while backspace and delete only remove
// it, so those are swallowed instead of eating one more cell. Every other key
// (navigation, enter, tab) drops the highlight and goes on as usual.
func (m *chatModel) applyInputSelection(key tea.KeyMsg) (consumed bool) {
	if !m.inputSel.active {
		return false
	}
	editing, consumed := true, false
	switch key.Type {
	case tea.KeyBackspace, tea.KeyDelete, tea.KeyCtrlK, tea.KeyCtrlU:
		consumed = true
	case tea.KeyRunes, tea.KeySpace:
	default:
		editing = false
	}
	if !editing {
		m.inputSel.clear()
		return false
	}
	start, end := m.inputSel.ends()
	m.input = m.input.DeleteRange(start.row, start.col, end.row, end.col)
	m.inputSel.clear()
	return consumed
}

// inputRowAt maps a screen row of the last frame to the row index of the input
// bar, or -1 when that row is not part of it (a transcript row, the status
// rows, a clipped head, or the input is hidden behind a modal).
func (m chatModel) inputRowAt(y int) int {
	if m.hit == nil || !m.hit.inputOK || m.hit.inputRow < 0 {
		return -1
	}
	if y < m.hit.inputRow || y >= m.hit.inputRow+m.hit.inputRows {
		return -1
	}
	return y - m.hit.inputRow
}

// inputRowNear clamps a screen row to the input bar: a drag that leaves it still
// ends on its first or last row.
func (m chatModel) inputRowNear(y int) int {
	if m.hit == nil || m.hit.inputRow < 0 {
		return 0
	}
	row := y - m.hit.inputRow
	rows, _ := m.inputRows()
	if last := len(rows) - 1; row > last {
		row = last
	}
	if row < 0 {
		row = 0
	}
	return row
}

// providerStatusLine draws the upper rule of the input bar with the
// provider/temperature/mode values at the end where the rule is interrupted. In
// alt-screen mode the mode segment is split off and drawn as a button: clicking
// it flips auto mode, and the highlight says so before the click.
func (m chatModel) providerStatusLine() string {
	if m.transcript == nil {
		return ui.StatusRule(ui.InfoStyle.Render(m.statsProviderInfo), m.width)
	}
	prefix, mode, badge, ok := ui.SplitModeSegment(m.statsProviderInfo)
	if !ok {
		return ui.StatusRule(ui.InfoStyle.Render(m.statsProviderInfo), m.width)
	}
	button := ui.HoverButton(badge, ui.ModeSegment(mode), m.hover == hoverMode)
	label := prefix + " " + button
	if ui.DisplayWidth(label) > m.width {
		// A narrow terminal keeps the one part of the row that is a button: the
		// rest would be cut into a fragment of a provider name.
		label = button
	}
	return ui.StatusRule(label, m.width)
}

// altScreenView lays out the full-screen frame: the transcript on top, the live
// area pinned to the bottom, and the free rows between them. The frame is
// clamped to exactly the terminal height, so the renderer never has to scroll
// the alt screen (which would shift the whole UI).
func (m chatModel) altScreenView() string {
	parts, statusIdx, inputIdx := m.bottomPartsIndexed()
	height := m.height
	if height <= 0 {
		height = 24
	}
	// The rows under the input (its lower rule and the gauge) are the first to
	// go when the frame is too short for the whole live area: the input itself
	// is the part that must stay on screen.
	for len(parts) > inputIdx+1 && blockRows(parts) > height {
		parts = parts[:len(parts)-1]
	}
	// The current output (reasoning, tools, streaming text) scrolls with the
	// transcript instead of being glued to the input bar.
	var tail []string
	if cur := m.currentOutputParts(); len(cur) > 0 {
		if block := ui.ClampBlock(strings.TrimRight(strings.Join(cur, "\n"), "\n"), m.width); block != "" {
			tail = strings.Split(block, "\n")
		}
	}
	live := ui.ClampBlock(strings.TrimRight(strings.Join(parts, "\n"), "\n"), m.width)
	liveRows := strings.Split(live, "\n")
	// Row of the status line inside the live area, computed with the same
	// joining rules: clamping never changes a line count, so the click target
	// lands on the badge that is actually drawn.
	statusInLive := -1
	if statusIdx >= 0 {
		statusInLive = rowsBefore(parts, statusIdx)
	}

	// Like the status row, the input origin comes from the rows of this frame:
	// the input is no longer the last part, its lower rule and the gauge hang
	// below it. It can become negative below when a long suggestion window is
	// clipped. The open modal takes the place of the input, so its origin is
	// measured exactly the same way.
	inputInLive, inputRows := -1, 0
	if inputIdx >= 0 {
		inputRows = strings.Count(strings.TrimRight(parts[inputIdx], "\n"), "\n") + 1
		inputInLive = rowsBefore(parts, inputIdx)
	}
	// Rows drawn under the input (its lower rule and the gauge hang below it):
	// a hosted view's viewport must stop above them, or a press is matched
	// against a row that belongs to no part of it.
	belowRows := 0
	if inputInLive >= 0 {
		belowRows = len(liveRows) - inputInLive - inputRows
	}

	budget := height - len(liveRows)
	indicator := ""
	if budget > 3 && m.transcript.ScrolledUp() {
		// The hint needs a row of its own, between the transcript and the input.
		budget--
		hint := fmt.Sprintf("↓ %d rows below · click or ctrl+end to follow", m.transcript.offset)
		indicator = ui.HoverButton(hint, ui.DimStyle.Render(hint), m.hover == hoverScrollBack)
	}

	var rows []string
	if budget > 0 {
		// Rows were clamped at the width they were rendered with: a terminal
		// that got narrower would otherwise soft-wrap them and the frame would
		// no longer match the screen.
		if body := ui.ClampBlock(m.transcript.ViewWithTail(budget, tail), m.width); body != "" {
			rows = append(rows, strings.Split(body, "\n")...)
		}
	}
	// The scrollbar rides on the transcript rows only: it is where a drag moves
	// through a conversation longer than the screen, so it must not extend over
	// the empty rows below nor over the input bar.
	barRow, barRows := 0, len(rows)
	if start, size, ok := m.transcript.ScrollBar(); ok && barRows > 0 {
		rows = ui.DrawScrollBar(rows, m.width, start, size)
	} else {
		barRows = 0
	}
	indicatorRows := 0
	if indicator != "" {
		indicatorRows = 1
	}
	if pad := height - len(rows) - len(liveRows) - indicatorRows; pad > 0 {
		rows = append(rows, make([]string, pad)...)
	}
	// Rows of the clickable parts, before the tail trim below can shift them.
	hintRow := -1
	if indicator != "" {
		hintRow = len(rows)
		rows = append(rows, indicator)
	}
	rows = append(rows, liveRows...)
	statusRow := -1
	if statusInLive >= 0 {
		statusRow = len(rows) - len(liveRows) + statusInLive
	}
	inputRow := -1
	if inputInLive >= 0 && m.modal == nil {
		inputRow = len(rows) - len(liveRows) + inputInLive
	}
	// A live area taller than the screen (a long suggestion list) still has to
	// show the input: keep the tail.
	if len(rows) > height {
		dropped := len(rows) - height
		rows = rows[len(rows)-height:]
		hintRow -= dropped
		statusRow -= dropped
		if inputInLive >= 0 {
			inputRow -= dropped
		}
		// The bar lives on the rows that survived the trim, and they start at
		// row -dropped of the frame.
		barRow = -dropped
		barRows = max(0, barRows-dropped)
	}
	// The mouse is matched against what was drawn, never against a
	// recomputation that could disagree with it.
	m.recordHit(rows, hintRow, statusRow, inputRow, inputRows, barRow, barRows)
	if m.modal != nil {
		bottom := height - belowRows
		ui.SetMouseViewport(m.modal, bottom-ui.MouseViewHeight(m.modal), bottom)
	}
	return strings.Join(rows, "\n")
}

// liveCommandDoneMsg carries the output of a command run while the model was
// generating: it becomes the transient notice above the input instead of a
// block in the transcript.
type liveCommandDoneMsg struct {
	text string
}

// noticeExpiredMsg clears the notice after noticeTTL. It carries the sequence
// number of the notice it was started for, so a stale timer never clears a
// newer one.
type noticeExpiredMsg struct{ seq uint64 }

// noticeTTL is how long the outcome of a live command stays on screen.
const noticeTTL = 10 * time.Second

func noticeExpired(seq uint64) tea.Cmd {
	return tea.Tick(noticeTTL, func(time.Time) tea.Msg { return noticeExpiredMsg{seq: seq} })
}

// clipboardCopiedMsg carries the outcome of a drag-selection copy.
type clipboardCopiedMsg struct {
	lines  int
	source string
	err    error
}

// copyNoticeExpiredMsg clears the copy confirmation after a few seconds.
type copyNoticeExpiredMsg struct{}

// copyNoticeTTL is how long the copy confirmation stays on screen.
const copyNoticeTTL = 3 * time.Second

// copyText is the clipboard writer; tests replace it to inspect what a drag
// selection hands over.
var copyText = ui.CopyToClipboard

func copySelectionCmd(text string) tea.Cmd {
	return func() tea.Msg {
		source, err := copyText(text)
		return clipboardCopiedMsg{lines: strings.Count(text, "\n") + 1, source: source, err: err}
	}
}

func copyNoticeExpired() tea.Cmd {
	return tea.Tick(copyNoticeTTL, func(time.Time) tea.Msg { return copyNoticeExpiredMsg{} })
}

// setNotice shows text above the input for noticeTTL and returns the timer that
// clears it. Every notice takes a fresh sequence number, so the timer of an
// older one cannot clear the text that replaced it.
func (m *chatModel) setNotice(text string, failed bool) tea.Cmd {
	if failed {
		text = ui.DeleteStyle.Render(text)
	}
	m.notice = ui.ClampBlock(text, m.width)
	m.noticeSeq++
	return noticeExpired(m.noticeSeq)
}

// noticeBlockedMsg explains why the typed command did not run while a
// generation is in flight. It is the one thing a blocked submit says: the text
// itself stays in the input, ready for when the turn ends.
func noticeBlockedMsg(input string) string {
	cmd := strings.TrimSpace(input)
	if i := strings.IndexAny(cmd, " \t\n"); i >= 0 {
		cmd = cmd[:i]
	}
	if strings.HasPrefix(cmd, "/") {
		return cmd + " is not available while the model is generating (ctrl+c to interrupt)"
	}
	return "wait for this turn to finish, or ctrl+c to interrupt"
}

// liveCommandCmd runs a command that the running generation does not block (see
// liveSlashCommand) beside it and hands its output back as a notice.
func (m *chatModel) liveCommandCmd(input string) tea.Cmd {
	session := m.session
	return func() tea.Msg {
		if session == nil {
			return nil
		}
		return liveCommandDoneMsg{text: session.runLiveCommand(input)}
	}
}

// modalDoneMsg reports that the hosted modal finished: its reply waits to be
// handed back and the frame goes back to the input.
type modalDoneMsg struct{}

// modalUpdate feeds msg to the hosted modal. It reports handled=false for the
// chat's own stream traffic, which keeps repainting the frame underneath, and
// for the window size, which the chat handles before forwarding it.
func (m *chatModel) modalUpdate(msg tea.Msg) (tea.Cmd, bool) {
	if m.modal == nil {
		return nil, false
	}
	if _, isSize := msg.(tea.WindowSizeMsg); isSize || isChatOwnedMsg(msg) {
		return nil, false
	}
	var cmd tea.Cmd
	m.modal, cmd = m.modal.Update(msg)
	return m.wrapModalCmd(cmd), true
}

// wrapModalCmd keeps the hosted modal from quitting the program: a tea.Quit it
// returns (the way every interactive screen signals "I am done") becomes a
// modalDoneMsg, so only the modal closes and the chat keeps running.
func (m *chatModel) wrapModalCmd(cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			wrapped := make(tea.BatchMsg, 0, len(batch))
			for _, c := range batch {
				if c != nil {
					wrapped = append(wrapped, m.wrapModalCmd(c))
				}
			}
			return wrapped
		}
		if _, quit := msg.(tea.QuitMsg); quit {
			return modalDoneMsg{}
		}
		return msg
	}
}

// modalSize is the room the frame can give to a hosted modal: the terminal,
// minus the status rows the chat keeps drawing below it.
func (m chatModel) modalSize() tea.WindowSizeMsg {
	height := m.height
	if height <= 0 {
		height = 24
	}
	return tea.WindowSizeMsg{Width: m.width, Height: max(4, height-2)}
}

// isChatOwnedMsg reports whether msg belongs to the chat itself and must not be
// forwarded to a hosted modal: the stream, the arrival of a new modal and a
// modal that finished.
func isChatOwnedMsg(msg tea.Msg) bool {
	switch msg.(type) {
	case modalDoneMsg, ui.StreamModelMsg, clipboardCopiedMsg, copyNoticeExpiredMsg,
		liveCommandDoneMsg, noticeExpiredMsg:
		return true
	}
	return isChatStreamMsg(msg)
}

// isChatStreamMsg reports whether msg belongs to the chat's own stream: those
// keep updating the frame even while a modal owns the keyboard.
func isChatStreamMsg(msg tea.Msg) bool {
	switch msg.(type) {
	case ui.StreamResetMsg, ui.StreamTextMsg, ui.StreamReasoningMsg, ui.ReasoningTickMsg,
		ui.StreamSpinnerStartMsg, ui.StreamSpinnerStopMsg, ui.SpinnerTickMsg,
		ui.StreamDiffCraftMsg, ui.StreamDiffCraftDoneMsg, ui.StreamToolOutputMsg,
		ui.StreamToolBlockMsg,
		ui.StreamInterruptMsg, ui.StreamNewlineMsg, ui.StreamStatsMsg,
		ui.StreamHookLineMsg, ui.StreamFinalizeMsg, ui.StreamPauseMsg,
		ui.StreamPrintMsg, ui.StreamResumeMsg, ui.StreamSubagentPanelMsg,
		ui.StreamAttemptBeginMsg, ui.StreamAttemptRollbackMsg, ui.StreamAttemptEndMsg,
		ui.StreamTurnCloseMsg, ui.StreamTurnAlignMsg, ui.StreamTurnRewindMsg,
		generationDoneMsg:
		return true
	}
	return false
}

func (m *chatModel) flushCompletedTextCmds() []tea.Cmd {
	boundary := ui.LastCompletedBlockBoundary(m.textBuf)
	if boundary <= 0 {
		return nil
	}

	completed := m.textBuf[:boundary]
	m.textBuf = m.textBuf[boundary:]

	if strings.TrimSpace(completed) == "" {
		return nil
	}

	rendered := ui.GetStreamRenderer().RenderMarkdown(completed)
	return []tea.Cmd{m.printCmd(strings.TrimRight(rendered, "\n"))}
}

func (m *chatModel) flushTextCmd() tea.Cmd {
	if m.textBuf == "" {
		return nil
	}
	text := m.textBuf
	m.textBuf = ""
	// Whitespace-only buffers (e.g. the blank separator queued between tool
	// calls) must not be flushed: rendering them would print a stray blank line.
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if strings.Contains(text, "\x1b[") {
		return m.printCmd(text)
	}
	rendered := ui.GetStreamRenderer().RenderMarkdown(text)
	return m.printCmd(strings.TrimRight(rendered, "\n"))
}

// finishReasoningCmd closes the reasoning trace. The alt-screen transcript keeps
// it inside the group of the run it belongs to, unfolded with a click; the inline
// REPL, which has no clickable rows, prints the summary only.
func (m *chatModel) finishReasoningCmd() tea.Cmd {
	label, trace := m.reasoning.FinishTrace()
	if m.transcript != nil {
		// The trace stops being work in progress: its rows become the entry, and
		// what is still running (if anything) keeps the heading's placeholder.
		m.transcript.SetThinking(nil)
		m.syncActivity()
	}
	if label == "" {
		return nil
	}
	if m.transcript != nil {
		m.transcript.AppendReasoning(ui.NewReasoningBlock(label, trace))
		return nil
	}
	return m.printCmd(fmt.Sprintf("%s %s", ui.OkStyle.Render("❖"), ui.InfoStyle.Render(label)))
}

func (m *chatModel) printCmd(s string) tea.Cmd {
	if m.transcript != nil {
		m.transcript.AppendRendered(func(width int) string { return ui.WrapBlock(s, width) }, m.width)
		return nil
	}
	return tea.Println(ui.ClampBlock(s, m.width))
}

// printMessageCmd is printCmd for a chat message (the echo of a submitted
// prompt): the transcript keeps one empty row between it and the conversation
// above and below it, the inline REPL prints it as usual.
func (m *chatModel) printMessageCmd(s string) tea.Cmd {
	if m.transcript != nil {
		m.transcript.AppendMessage(func(width int) string { return ui.WrapBlock(s, width) }, m.width)
		return nil
	}
	return tea.Println(ui.ClampBlock(s, m.width))
}

// handleScrollKey consumes the transcript navigation keys and reports whether
// the key belonged to them, so the input never sees it. In the inline REPL the
// terminal does the scrolling, so every key goes to the input.
func (m *chatModel) handleScrollKey(msg tea.KeyMsg) bool {
	if m.transcript == nil {
		return false
	}
	switch msg.Type {
	case tea.KeyPgUp:
		m.transcript.ScrollUp(m.transcript.PageSize())
	case tea.KeyPgDown:
		m.transcript.ScrollDown(m.transcript.PageSize())
	case tea.KeyShiftUp:
		m.transcript.ScrollUp(1)
	case tea.KeyShiftDown:
		m.transcript.ScrollDown(1)
	case tea.KeyCtrlHome:
		m.transcript.ScrollTop()
	case tea.KeyCtrlEnd:
		m.transcript.Follow()
	default:
		return false
	}
	return true
}

// syncActivity puts the work in progress on the group of the run: one phrase on
// its heading (see liveActivity), because the heading is a single row, and the
// call's own label inside the open list (see liveRow), where a reader who
// unfolded the group is asking what exactly is running. Nothing of the run is
// ever drawn beside the group; without a group (a turn that has not called a tool
// yet) the trace stays in the live tail, since there is no heading to put it on.
func (m *chatModel) syncActivity() {
	if m.transcript == nil {
		return
	}
	// Only a real call opens a group; work that is not a call (compaction, a
	// provider executing one itself) is announced only once the group exists.
	if !m.transcript.GroupOpen() && m.toolRunning == "" {
		return
	}
	m.transcript.SetActivity(m.liveActivity(), m.liveRow())
	if m.reasoning.Active() {
		m.transcript.SetThinking(m.reasoning.TraceRows(m.width - 2))
	}
}

// liveActivity names what the model is doing right now — "reasoning",
// "patching file", "running command" — in one phrase: the heading is a single row,
// so the call itself never appears there.
func (m chatModel) liveActivity() string {
	switch {
	case m.reasoning.Active():
		return ui.ActivityReasoning
	case m.diffActive:
		return ui.ActivityLabel(m.diffLabel)
	case m.spinnerLabel != "":
		return ui.ActivityLabel(m.spinnerLabel)
	case m.toolRunning != "":
		return ui.ActivityLabel(m.toolRunning)
	}
	return ""
}

// liveRow is the same work in progress as the open list draws it: the label the
// call announced, arguments included, with the spinner glyph that keeps it
// moving. The patch counters ride along, because they have nowhere else to go
// while the run is collected in a group (see currentOutputParts).
func (m chatModel) liveRow() string {
	frame := ui.SpinnerFrame(m.spinnerFrame)
	switch {
	case m.reasoning.Active():
		// The trace's own heading: the same line the live tail shows before a
		// group exists, so unfolding the run does not lose it.
		return m.reasoning.Label()
	case m.diffActive:
		label := m.diffLabel
		if label == "" {
			label = "patching file"
		}
		return fmt.Sprintf("%s %s  %s  %s", frame, label,
			ui.AddStyle.Render(fmt.Sprintf("+%d", m.diffAdd)),
			ui.DeleteStyle.Render(fmt.Sprintf("-%d", m.diffDel)))
	case m.spinnerLabel != "":
		return frame + " " + m.spinnerLabel
	case m.toolRunning != "":
		return frame + " " + m.toolRunning
	}
	return ""
}

// clearLive drops the work in progress from the group: nothing is running any
// more (the turn ended, it was interrupted, or the frame was rebuilt).
func (m *chatModel) clearLive() {
	m.toolRunning = ""
	if m.transcript != nil {
		m.transcript.SetThinking(nil)
		m.transcript.SetActivity("", "")
	}
}

// clearToolRunning drops the work in progress from the heading of the group. The
// result that follows takes it away too; this one also covers a turn that dies
// before its result arrives, and leaves no empty group behind.
func (m *chatModel) clearToolRunning() {
	m.toolRunning = ""
	if m.transcript != nil {
		m.transcript.SetThinking(nil)
		m.transcript.SetActivity("", "")
	}
}

func (m *chatModel) clearTransient() {
	m.spinnerLabel = ""
	m.diffActive = false
	m.diffAdd = 0
	m.diffDel = 0
	m.diffLabel = ""
}

func (m *chatModel) scheduleCursorBlink() tea.Cmd {
	if m.cursorBlinkScheduled {
		return nil
	}
	m.cursorBlinkScheduled = true
	return ui.CursorBlinkCmd()
}

func (m *chatModel) scheduleSpinnerTick() tea.Cmd {
	if m.spinnerTickScheduled {
		return nil
	}
	m.spinnerTickScheduled = true
	return ui.SpinnerTickCmd()
}

// dropStaleHover clears the pointer from a part that went away with the frame:
// the "rows below" hint disappears as soon as the reader returns to the live
// output.
func (m *chatModel) dropStaleHover() {
	if m.hover == hoverScrollBack && !m.transcript.ScrolledUp() {
		m.hover = hoverNone
	}
	// A press or a wheel turn means the pointer's hover is stale: the rows it
	// pointed at may not be there any more.
	m.transcript.ClearHover()
}

// toggleAutoModeCmd flips auto mode, the same session switch ctrl+o performs.
func (m *chatModel) toggleAutoModeCmd() tea.Cmd {
	return func() tea.Msg { return toggleAutoModeStats() }
}

func reasoningHeight(termHeight int) int {
	if termHeight <= 0 {
		return 7
	}
	h := termHeight / 3
	if h < 5 {
		h = 5
	}
	if h > 10 {
		h = 10
	}
	return h
}

func nonNil(cmds []tea.Cmd) []tea.Cmd {
	out := make([]tea.Cmd, 0, len(cmds))
	for _, cmd := range cmds {
		if cmd != nil {
			out = append(out, cmd)
		}
	}
	return out
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
