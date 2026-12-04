package main

import (
	"strings"
	"testing"

	"fyc/ui"

	"github.com/charmbracelet/x/ansi"
)

// The input bar is bracketed by two rules: the upper one is interrupted where
// the provider values begin, the lower one is whole and the last row of the
// frame carries the token stats (left) and the context gauge (right). The bar
// itself keeps two rows by default.
func TestInputBarIsBracketedByRules(t *testing.T) {
	m := newChatModel(nil, nil, nil, nil)
	m.width, m.height = 70, 12
	m.enableAltScreen(nil)
	m.statsProviderInfo = ui.RenderProviderInfo("OpenRouter (gpt-5)", "0.70", "manual")
	m.statsTokenText = "prompt 3.2k · total 4.3k"
	m.contextUsed, m.contextMax = 64000, 128000

	rows := strings.Split(m.View(), "\n")
	if !m.hit.inputOK || m.hit.inputRow < 1 {
		t.Fatalf("the frame draws no input bar:\n%s", ansi.Strip(m.View()))
	}
	if m.hit.inputRows != 2 {
		t.Fatalf("the input bar draws %d rows, want its second one at rest", m.hit.inputRows)
	}
	upper := ansi.Strip(rows[m.hit.inputRow-1])
	if !strings.HasSuffix(upper, "OpenRouter (gpt-5) temp:0.70 [mode:manual]") {
		t.Fatalf("the upper rule does not end with the values: %q", upper)
	}
	if !strings.HasPrefix(upper, "──") {
		t.Fatalf("the upper row is not a rule: %q", upper)
	}
	if lower := ansi.Strip(rows[m.hit.inputRow+m.hit.inputRows]); strings.Trim(lower, "─") != "" || len(lower) == 0 {
		t.Fatalf("the lower rule is not whole: %q", lower)
	}
	last := ansi.Strip(rows[m.hit.inputRow+m.hit.inputRows+1])
	if !strings.HasPrefix(last, "prompt 3.2k") {
		t.Fatalf("the token stats are not at the left of the last row: %q", last)
	}
	if !strings.HasSuffix(last, "50% 64k/128k") {
		t.Fatalf("the gauge is not at the right of the last row: %q", last)
	}
	if ui.DisplayWidth(last) != m.width {
		t.Fatalf("the last row occupies %d cells, want %d", ui.DisplayWidth(last), m.width)
	}
	if last := rows[m.hit.inputRow+m.hit.inputRows+1]; !strings.HasSuffix(last, "64k/128k\x1b[0m") && !strings.HasSuffix(last, "64k/128k") {
		t.Fatalf("the gauge is not the tail of the row: %q", last)
	}
}

// A narrow terminal drops the provider values instead of cutting them into a
// fragment: the mode segment is the part that stays a button.
func TestInputBarKeepsTheModeOnANarrowTerminal(t *testing.T) {
	m := newChatModel(nil, nil, nil, nil)
	m.width, m.height = 24, 8
	m.enableAltScreen(nil)
	m.statsProviderInfo = ui.RenderProviderInfo("OpenRouter [OpenAI Compatible] (gpt-5-codex)", "", "manual")

	view := ansi.Strip(m.View())
	if !strings.Contains(view, "[mode:manual]") {
		t.Fatalf("the mode segment did not survive the narrow frame:\n%s", view)
	}
	if strings.Contains(view, "OpenRouter") {
		t.Fatalf("a cut provider name is still drawn:\n%s", view)
	}
}
