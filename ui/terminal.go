package ui

import (
	"fmt"
	"math"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"
)

func AnimateSpinner(label string, done <-chan struct{}, wg *sync.WaitGroup, doneLabel string) {
	defer wg.Done()
	i := 0
	first := true
	var lastNumLines int

	for {
		select {
		case <-done:
			if !first {
				if lastNumLines > 1 {
					CursorUp(lastNumLines - 1)
				}
				fmt.Print("\r")
			}
			ClearToEOS()
			if doneLabel != "" {
				fmt.Printf("\033[38;5;208;1m☉\033[0m %s\n", doneLabel)
			}
			return
		default:
			width, _, err := term.GetSize(int(os.Stdout.Fd()))
			if err != nil || width <= 0 {
				width = 80
			}

			// Calculate how many lines the spinner + label occupy
			// spinnerFrames have a visible length of 7 characters
			spinnerVisibleLen := 7
			fullText := strings.Repeat(" ", spinnerVisibleLen) + " " + label
			numLines := CountLines(fullText, width)

			if first {
				//fmt.Print("\n")
			} else {
				if lastNumLines > 1 {
					CursorUp(lastNumLines - 1)
				}
				fmt.Print("\r")
				ClearToEOS()
			}

			fmt.Printf("%s %s", spinnerFrames[i%len(spinnerFrames)], label)
			lastNumLines = numLines
			time.Sleep(100 * time.Millisecond)
			i++
			first = false
		}
	}
}

var spinnerFrames = []string{
	"\033[38;2;252;132;3m☉\033[0m", // The sun (focus / start of processing)
	"\033[38;2;252;132;3m◇\033[0m", // Empty diamond
	"\033[38;2;252;132;3m❖\033[0m", // Diamond with internal detail
	"\033[38;2;252;132;3m◆\033[0m", // Full diamond (maximum intensity)
	"\033[38;2;252;132;3m❖\033[0m", // Return to diamond with detail
	"\033[38;2;252;132;3m◇\033[0m", // Return to empty diamond
}

// SpinnerFrame returns the spinner frame for a given index.
func SpinnerFrame(frame int) string {
	return spinnerFrames[frame%len(spinnerFrames)]
}

func FormatDuration(d time.Duration) string {
	seconds := int(d.Round(time.Second).Seconds())
	if seconds < 1 {
		seconds = 1
	}
	if seconds < 60 {
		unit := "seconds"
		if seconds == 1 {
			unit = "second"
		}
		return fmt.Sprintf("%d %s", seconds, unit)
	}
	minutes := seconds / 60
	remainingSeconds := seconds % 60
	minuteUnit := "minutes"
	if minutes == 1 {
		minuteUnit = "minute"
	}
	if remainingSeconds == 0 {
		return fmt.Sprintf("%d %s", minutes, minuteUnit)
	}
	secondUnit := "seconds"
	if remainingSeconds == 1 {
		secondUnit = "second"
	}
	return fmt.Sprintf("%d %s %d %s", minutes, minuteUnit, remainingSeconds, secondUnit)
}

// PrintToolOutput renders a tool call for the non-Tea fallback. It shares the
// line builder with FormatToolOutput, so both paths are clamped to the
// terminal width.
func PrintToolOutput(label, res string) {
	width, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || width <= 0 {
		width = 80
	}
	for _, line := range toolOutputLines(label, res, width, 2) {
		fmt.Println(line)
	}
}

type Suggestion struct {
	Name        string
	Description string
}

func CountLines(s string, termWidth int) int {
	if termWidth < 20 {
		termWidth = 20
	}
	lines := strings.Split(s, "\n")
	total := 0
	for _, l := range lines {
		runeLen := len([]rune(l))
		if termWidth > 0 && runeLen > termWidth {
			total += (runeLen + termWidth - 1) / termWidth
		} else {
			total++
		}
	}
	return total
}

// contextBarCells is the width of the gauge; the row also carries the
// percentage and the two figures, so it stays well inside a narrow terminal.
const contextBarCells = 8

// RenderContextBar draws the context-window gauge that sits under the input
// bar: how much of the model's prompt window the next request would occupy.
// It returns "" when the window is unknown (max <= 0), because a bar without a
// maximum would be a lie, and when nothing is used yet.
func RenderContextBar(used, max int) string {
	if max <= 0 || used <= 0 {
		return ""
	}
	ratio := float64(used) / float64(max)
	if ratio > 1 {
		ratio = 1
	}
	filled := int(math.Round(ratio * contextBarCells))
	if filled > contextBarCells {
		filled = contextBarCells
	}
	fill := BarStyle
	switch {
	case ratio >= 0.85:
		fill = BarFullStyle
	case ratio >= 0.6:
		fill = BarWarnStyle
	}
	bar := fill.Render(strings.Repeat("█", filled)) +
		GrayStyle.Render(strings.Repeat("░", contextBarCells-filled))
	return fmt.Sprintf("%s %s %s",
		bar,
		fill.Render(fmt.Sprintf("%d%%", int(math.Round(ratio*100)))),
		InfoStyle.Render(FormatTokenCount(used)+"/"+FormatTokenCount(max)),
	)
}

// ruleRune draws the rules that bracket the input bar.
const ruleRune = "─"

// Rule draws a horizontal rule filling width cells.
func Rule(width int) string {
	if width <= 0 {
		return ""
	}
	return SeparatorStyle.Render(strings.Repeat(ruleRune, width))
}

// JoinRow puts left and right on one width-cells row, right pushed to the edge
// and left cut with an ellipsis when the two do not fit: the figure at the edge
// is the one the user reads first.
func JoinRow(left, right string, width int) string {
	switch {
	case left == "" && right == "":
		return ""
	case right == "":
		return left
	case left == "":
		return RightAlign(right, width)
	}
	if width > 0 {
		if room := width - DisplayWidth(right) - 1; DisplayWidth(left) > room {
			if room < 1 {
				return RightAlign(right, width)
			}
			left = clampLine(left, room)
		}
	}
	pad := 1
	if width > 0 {
		pad = max(1, width-DisplayWidth(left)-DisplayWidth(right))
	}
	return left + strings.Repeat(" ", pad) + right
}

// RightAlign pushes line to the right edge of a width-cells row.
func RightAlign(line string, width int) string {
	if width <= 0 {
		return line
	}
	pad := width - DisplayWidth(line)
	if pad <= 0 {
		return line
	}
	return strings.Repeat(" ", pad) + line
}

// StatusRule right-aligns label at the end of a rule filling width, so the rule
// is interrupted exactly where the values begin.
func StatusRule(label string, width int) string {
	if width <= 0 {
		return label
	}
	cells := width - DisplayWidth(label) - 1
	if cells < 0 {
		// The values are wider than the row: the mode segment at the end is the
		// part worth keeping, so the head is cut instead of overflowing.
		total := DisplayWidth(label)
		return ansi.Cut(label, total-width, total)
	}
	if cells == 0 {
		return " " + label
	}
	return SeparatorStyle.Render(strings.Repeat(ruleRune, cells)) + " " + label
}

// FormatTokenCount shortens a token figure for the status rows: 812, 53.7k,
// 128k, 1.2M. One decimal is kept only when it says something.
func FormatTokenCount(n int) string {
	if n <= 0 {
		return "0"
	}
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	unit, div := "k", 1000.0
	if n >= 1000000 {
		unit, div = "M", 1000000.0
	}
	s := fmt.Sprintf("%.1f", float64(n)/div)
	s = strings.TrimSuffix(s, ".0")
	return s + unit
}

// RenderProviderInfo returns the status values drawn at the right end of the
// input bar's upper rule: provider [type] (model), the temperature and the
// auto/manual mode. An empty temperature means no temperature is sent at all,
// so the segment is left out instead of being advertised.
func RenderProviderInfo(providerInfo, temperature, mode string) string {
	parts := []string{InfoStyle.Render(providerInfo)}
	if temperature != "" {
		parts = append(parts, DimStyle.Render("temp:")+InfoStyle.Render(temperature))
	}
	parts = append(parts, ModeSegment(mode))
	return strings.Join(parts, " ")
}

// ModeSegment renders the trailing "[mode:x]" part of RenderProviderInfo. The
// alt-screen chat draws it on its own: in that mode it is a button.
func ModeSegment(mode string) string {
	return InfoStyle.Render("[mode:") + TitleStyle.Render(mode) + InfoStyle.Render("]")
}

// SplitModeSegment separates the mode segment from a status line built by
// RenderProviderInfo: prefix is everything in front of it, mode the bare label
// and badge the segment without styling (a hover repaints it on its own).
// Splitting by display columns keeps the prefix byte-exact even when a provider
// name contains wide runes.
func SplitModeSegment(line string) (prefix, mode, badge string, ok bool) {
	const marker = "[mode:"
	plain := ansi.Strip(line)
	idx := strings.LastIndex(plain, marker)
	if idx < 0 || !strings.HasSuffix(plain, "]") {
		return line, "", "", false
	}
	mode = plain[idx+len(marker) : len(plain)-1]
	if mode == "" || strings.ContainsAny(mode, " \t") {
		return line, "", "", false
	}
	badge = plain[idx:]
	col := ansi.StringWidth(plain[:idx])
	return strings.TrimRight(ansi.Cut(line, 0, col), " "), mode, badge, true
}

// TipsBlock returns the start-up hints as one rendered block: the caller draws
// it itself (the alt-screen chat transcript seeds it into the view).
func TipsBlock(altScreen bool) string {
	modeHint := "ctrl+o or /auto"
	if altScreen {
		modeHint = "ctrl+o, /auto or a click on the mode badge"
	}
	return TipStyle.Render("Type /help for commands  •  exit to quit  •  enter to send  •  /sub on to enable subagents spawning") + "\n" +
		TipStyle.Render(modeHint+" to enable/disable auto mode") + "\n" +
		TipStyle.Render("ctrl+r to search the history")
}

// StartupHeaderBlock returns the start-up banner rendered for the current
// terminal width. The caller draws it itself (the alt-screen chat transcript
// seeds it into the view).
func StartupHeaderBlock(compact bool, info []string) string {
	width, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || width <= 0 {
		width = 80
	}
	return formatStartupHeader(compact, info, width)
}

// StartupHeaderBlockAtWidth regenerates the layout from the original details.
func StartupHeaderBlockAtWidth(compact bool, info []string, width int) string {
	return ClampBlock(formatStartupHeader(compact, info, max(1, width)), max(1, width))
}

// TerminalWidth returns the terminal width in cells, falling back to 80 when the
// size cannot be read (not a TTY).
func TerminalWidth() int {
	if width, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && width > 0 {
		return width
	}
	return 80
}

func RenderSeparator() {
	width, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || width <= 0 {
		width = 80
	}
	fmt.Print(SeparatorStyle.Render(strings.Repeat("─", width)) + "\n")
}
