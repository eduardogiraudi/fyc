package ui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/muesli/reflow/ansi"
)

type ReasoningView struct {
	tracker ReasoningTracker
	frame   int
	width   int
	height  int
}

func NewReasoningView(width, height int) ReasoningView {
	if width <= 0 {
		width = 80
	}
	if height <= 0 {
		height = 7
	}
	return ReasoningView{width: width, height: height}
}

func (r *ReasoningView) Resize(width, height int) {
	if width <= 0 {
		width = 80
	}
	if height <= 0 {
		height = 7
	}
	r.width = width
	r.height = height
}

func (r *ReasoningView) Active() bool { return r.tracker.Active() }

func (r *ReasoningView) Append(delta string) tea.Cmd {
	if delta == "" {
		return nil
	}
	var cmd tea.Cmd
	if !r.tracker.Active() {
		cmd = ReasoningTickCmd()
	}
	r.tracker.Append(delta)
	return cmd
}

func (r *ReasoningView) Tick() tea.Cmd {
	if !r.tracker.Active() {
		return nil
	}
	r.frame++
	return ReasoningTickCmd()
}

// FinishTrace stops the reasoning and returns its "reasoned for Xs" label
// together with the text it accumulated, so the chat can keep the trace as an
// expandable block instead of throwing it away.
func (r *ReasoningView) FinishTrace() (label, text string) {
	if !r.tracker.Active() {
		return "", ""
	}
	text = r.tracker.Text()
	label = r.tracker.Finish()
	r.Clear()
	return label, text
}

func (r *ReasoningView) Clear() {
	r.tracker.Reset()
	r.frame = 0
}

// Label is the one-row "I am thinking" line: it is what the group of the run
// announces on its heading while the trace is being produced.
func (r *ReasoningView) Label() string {
	if !r.tracker.Active() {
		return ""
	}
	return fmt.Sprintf("%s %s", SpinnerFrame(r.frame), "I am thinking...")
}

func (r *ReasoningView) View() string {
	rows := r.Rows(r.width)
	if len(rows) == 0 {
		return ""
	}
	return strings.Join(rows, "\n")
}

// Rows is the whole live view: the "I am thinking" label and the trace.
func (r *ReasoningView) Rows(width int) []string {
	label := r.Label()
	if label == "" {
		return nil
	}
	return append([]string{label}, r.Trace(width)...)
}

// Trace is the text so far, wrapped to fit width and capped to the rows the frame
// has room for, each line behind the live view's vertical rule. The group of the
// run draws its own rule, so it takes TraceRows instead.
func (r *ReasoningView) Trace(width int) []string {
	lines := r.TraceRows(width)
	rows := make([]string, 0, len(lines))
	for _, line := range lines {
		rows = append(rows, GrayStyle.Render("│")+" "+DimStyle.Render(line))
	}
	return rows
}

// TraceRows is the text so far as plain lines, wrapped to fit width and capped to
// the rows the frame has room for.
func (r *ReasoningView) TraceRows(width int) []string {
	if !r.tracker.Active() {
		return nil
	}
	if width <= 0 {
		width = 80
	}
	contentWidth := width - 2
	if contentWidth < 20 {
		contentWidth = 20
	}
	lines := wrapANSIText(r.tracker.Text(), contentWidth)
	if len(lines) > r.height {
		lines = lines[len(lines)-r.height:]
	}
	return lines
}

type ReasoningTickMsg struct{}

type SpinnerTickMsg struct{}

type FlushTickMsg struct{}

func ReasoningTickCmd() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return ReasoningTickMsg{} })
}

func SpinnerTickCmd() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return SpinnerTickMsg{} })
}

func wrapANSIText(s string, width int) []string {
	if width <= 0 {
		width = 80
	}
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			out = append(out, "")
			continue
		}
		var current strings.Builder
		for _, word := range strings.Fields(line) {
			if current.Len() == 0 {
				if ansi.PrintableRuneWidth(word) <= width {
					current.WriteString(word)
					continue
				}
			} else if ansi.PrintableRuneWidth(current.String())+1+ansi.PrintableRuneWidth(word) <= width {
				current.WriteByte(' ')
				current.WriteString(word)
				continue
			} else {
				out = append(out, current.String())
				current.Reset()
				if ansi.PrintableRuneWidth(word) <= width {
					current.WriteString(word)
					continue
				}
			}
			for _, chunk := range hardWrapANSI(word, width) {
				if ansi.PrintableRuneWidth(chunk) == width {
					out = append(out, chunk)
				} else {
					current.WriteString(chunk)
				}
			}
		}
		if current.Len() > 0 {
			out = append(out, current.String())
		}
	}
	return out
}

func hardWrapANSI(s string, width int) []string {
	if width <= 0 || s == "" {
		return []string{s}
	}
	var out []string
	var b strings.Builder
	for _, rr := range s {
		candidate := b.String() + string(rr)
		if b.Len() > 0 && ansi.PrintableRuneWidth(candidate) > width {
			out = append(out, b.String())
			b.Reset()
		}
		b.WriteRune(rr)
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}
