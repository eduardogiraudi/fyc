package main

import (
	"strings"
	"testing"

	"fyc/config"

	"github.com/charmbracelet/x/ansi"
)

// The gauge hangs under the rule that closes the input bar, pushed to the right
// edge, and it disappears (taking its row with it) when the catalog does not
// document the model's context window.
func TestContextGaugeUnderProviderLine(t *testing.T) {
	m := newChatModel(nil, nil, nil, nil)
	m.width, m.height = 80, 24
	m.enableAltScreen(nil)
	m.contextUsed, m.contextMax = 64000, 128000

	parts, statusIdx, inputIdx := m.bottomPartsIndexed()
	if statusIdx < 0 || inputIdx != statusIdx+1 {
		t.Fatalf("no provider rule above the input (status %d, input %d of %d)", statusIdx, inputIdx, len(parts))
	}
	if info := ansi.Strip(parts[statusIdx]); !strings.Contains(info, "mode:") {
		t.Fatalf("status row carries no provider values: %q", info)
	}
	// The lower rule is the input bar's, and it is not interrupted.
	if row := ansi.Strip(parts[inputIdx+1]); strings.Trim(row, "─") != "" {
		t.Fatalf("lower rule is not a full rule: %q", row)
	}
	bar := ansi.Strip(parts[inputIdx+2])
	for _, want := range []string{"50%", "64k/128k"} {
		if !strings.Contains(bar, want) {
			t.Fatalf("gauge row %q is missing %q", bar, want)
		}
	}
	for _, unwanted := range []string{"ctx", "tokens"} {
		if strings.Contains(bar, unwanted) {
			t.Fatalf("gauge row %q still says %q", bar, unwanted)
		}
	}
	if !strings.HasSuffix(bar, "64k/128k") {
		t.Fatalf("gauge is not pushed to the right edge: %q", bar)
	}

	// A model the catalog does not describe gets no gauge — a bar without a
	// maximum would be a lie — but the row stays and carries the same figure as
	// a bare number, so the last row is never empty.
	m.contextMax = 0
	parts, _, inputIdx = m.bottomPartsIndexed()
	if len(parts) != inputIdx+3 {
		t.Fatalf("the row under the rule is missing: %q", ansi.Strip(strings.Join(parts, "\n")))
	}
	row := ansi.Strip(parts[inputIdx+2])
	if strings.ContainsAny(row, "░█") || strings.Contains(row, "%") {
		t.Fatalf("a window the catalog does not document still drew a gauge: %q", row)
	}
	if !strings.HasSuffix(row, "context 64k") {
		t.Fatalf("the context figure did not take the gauge's place: %q", row)
	}

	// Without a window and without usage there is nothing to say: the row goes
	// away with its content.
	m.contextUsed = 0
	parts, _, inputIdx = m.bottomPartsIndexed()
	if len(parts) != inputIdx+2 {
		t.Fatalf("an empty context still drew a row: %q", ansi.Strip(strings.Join(parts, "\n")))
	}
}

// The gauge measures the active session and the catalog, never a canned figure:
// with no session there is nothing to fill, and the window follows the model
// that would actually be sent.
func TestRefreshContextBarWithoutSession(t *testing.T) {
	m := newChatModel(nil, nil, nil, nil)
	if m.contextUsed != 0 {
		t.Fatalf("a session-less chat reports %d used tokens", m.contextUsed)
	}
	if want := contextWindowTokens(config.Get()); m.contextMax != want {
		t.Fatalf("window = %d, want %d for the configured model", m.contextMax, want)
	}
}
