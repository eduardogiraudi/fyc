package main

import (
	"strings"
	"testing"

	"fyc/ui"

	"github.com/charmbracelet/x/ansi"
)

func textBlock(text string) func(int) string {
	return func(width int) string { return ui.WrapBlock(text, width) }
}

// rowOfRows is rowOf for a transcript's rows instead of a frame.
func rowOfRows(rows []string, needle string) int {
	for i, row := range rows {
		if strings.Contains(ansi.Strip(row), needle) {
			return i
		}
	}
	return -1
}

// A fold (the machine's work) is never glued to the conversation: the transcript
// keeps exactly one empty row above and one below it.
func TestTranscriptSeparatesAFoldFromTheConversation(t *testing.T) {
	tr := &transcriptState{}
	tr.Resize(60)
	tr.AppendRendered(textBlock("prima"), 60)
	tr.AppendTool(ui.NewToolOutput("read file a.go", "one\ntwo", ""))
	tr.AppendRendered(textBlock("dopo"), 60)

	if len(tr.blocks) != 3 {
		t.Fatalf("blocks = %d, want text, group, text", len(tr.blocks))
	}
	if tr.lines[1] != "" || tr.blocks[1].rows[0] != "" {
		t.Fatalf("no empty row above the fold: %q", tr.lines)
	}
	after := rowOfRows(tr.lines, "dopo")
	if after < 1 || tr.lines[after-1] != "" {
		t.Fatalf("no empty row below the fold: %q", tr.lines)
	}

	// Two text blocks stay glued: the spacing belongs to the fold, not to every
	// block.
	tr.AppendRendered(textBlock("ancora"), 60)
	if got := tr.lines[len(tr.lines)-2]; got != "dopo" {
		t.Fatalf("plain text was separated from the text before it: %q", tr.lines)
	}

	// A resize re-renders the block that owns a source and keeps the spacing.
	tr.Resize(20)
	after = rowOfRows(tr.lines, "dopo")
	if tr.lines[1] != "" || after < 1 || tr.lines[after-1] != "" {
		t.Fatalf("resize dropped the fold's spacing: %q", tr.lines)
	}
}

// The echo of a submitted prompt is a chat message: one empty row above and one
// below it, live and after a resize.
func TestTranscriptSeparatesTheSubmittedPrompt(t *testing.T) {
	tr := &transcriptState{}
	tr.Resize(60)
	tr.AppendRendered(textBlock("risposta precedente"), 60)
	tr.AppendMessage(textBlock("> ciao"), 60)
	tr.AppendRendered(textBlock("nuova risposta"), 60)

	want := []string{"risposta precedente", "", "> ciao", "", "nuova risposta"}
	if got := strings.Join(tr.lines, "|"); got != strings.Join(want, "|") {
		t.Fatalf("transcript = %q, want %q", tr.lines, want)
	}
	tr.Resize(30)
	if got := strings.Join(tr.lines, "|"); got != strings.Join(want, "|") {
		t.Fatalf("after resize = %q, want %q", tr.lines, want)
	}
}

// A prompt right after a fold still gets its own empty row, never two.
func TestTranscriptPromptAfterAFoldIsSpacedOnce(t *testing.T) {
	tr := &transcriptState{}
	tr.Resize(60)
	tr.AppendTool(ui.NewToolOutput("read file a.go", "one", ""))
	tr.AppendMessage(textBlock("> ciao"), 60)

	if tr.lines[0] == "" {
		t.Fatalf("the fold starts the transcript with an empty row: %q", tr.lines)
	}
	for i := 1; i < len(tr.lines); i++ {
		if tr.lines[i] == "" && tr.lines[i-1] == "" && i+1 < len(tr.lines) {
			t.Fatalf("two empty rows in a row: %q", tr.lines)
		}
	}
	if tr.lines[len(tr.lines)-2] != "" || tr.lines[len(tr.lines)-1] != "> ciao" {
		t.Fatalf("the prompt is not spaced from the fold: %q", tr.lines)
	}
}

// The live path draws the submitted prompt as one spaced block, and whatever the
// turn writes next is spaced from it as well.
func TestChatModelSpacesTheSubmittedPrompt(t *testing.T) {
	m := newChatModel(nil, nil, nil, nil)
	m.width, m.height = 60, 20
	m.enableAltScreen(nil)
	m.transcript.Resize(m.width)
	m.printCmd("risposta precedente")

	next, _ := m.Update(ui.InputSubmitMsg{Value: "ciao"})
	m = next.(chatModel)
	prompt := rowOfRows(m.transcript.lines, "> ciao")
	if prompt < 1 || m.transcript.lines[prompt-1] != "" {
		t.Fatalf("the prompt is not spaced from what came before: %q", m.transcript.lines)
	}
	if rule := rowOfRows(m.transcript.lines, "────"); rule != prompt+1 {
		t.Fatalf("the rule is not part of the prompt block: %q", m.transcript.lines)
	}

	m.printCmd("nuova risposta")
	answer := rowOfRows(m.transcript.lines, "nuova risposta")
	if answer < 1 || m.transcript.lines[answer-1] != "" {
		t.Fatalf("the answer is not spaced from the prompt: %q", m.transcript.lines)
	}
}

// The blink is the chat's own ticker: the input bar has no terminal cursor to
// blink, so the program keeps one alive.
func TestChatModelKeepsTheCursorBlinking(t *testing.T) {
	m := newChatModel(nil, nil, nil, nil)
	next, cmd := m.Update(ui.CursorBlinkMsg{})
	m = next.(chatModel)
	if cmd == nil {
		t.Fatal("the blink ticker stopped after one tick")
	}
	next, cmd = m.Update(ui.CursorBlinkMsg{})
	if _, ok := next.(chatModel); !ok || cmd == nil {
		t.Fatal("the blink ticker did not keep running")
	}
}

// The output still in progress is the next block: it keeps the empty row the
// prompt (or a fold) asks for instead of appearing glued and then jumping when
// it completes.
func TestTranscriptSpacesTheTail(t *testing.T) {
	tr := &transcriptState{}
	tr.Resize(40)
	tr.AppendMessage(textBlock("> ciao"), 40)
	tr.View(10)
	if got, want := tr.ViewWithTail(10, []string{"sto scrivendo"}), "> ciao\n\nsto scrivendo"; got != want {
		t.Fatalf("tail = %q, want %q", got, want)
	}
	// Plain text carries no gap: the live output follows it directly.
	tr2 := &transcriptState{}
	tr2.Resize(40)
	tr2.AppendRendered(textBlock("testo"), 40)
	tr2.View(10)
	if got, want := tr2.ViewWithTail(10, []string{"altro"}), "testo\naltro"; got != want {
		t.Fatalf("tail after plain text = %q, want %q", got, want)
	}
}
