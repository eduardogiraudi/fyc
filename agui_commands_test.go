package main

import (
	"context"
	"strings"
	"testing"

	"fyc/types"
)

// commandRunner is a runner with one base session and no persisted state: the
// commands under test never reach a provider.
func commandRunner(t *testing.T) *aguiRunner {
	t.Helper()
	return &aguiRunner{
		base:     &ChatSession{RestrictedRoot: t.TempDir()},
		sessions: map[string]*aguiThread{},
		logger:   nil,
	}
}

// The catalogue is the terminal's own: every advertised command exists in
// modes.GetCommands and carries the description /help prints.
func TestCommandsCatalogMirrorsTheTerminal(t *testing.T) {
	commands := commandRunner(t).Commands()
	if len(commands) != len(headlessSlashCommands) {
		t.Fatalf("catalogue = %d entries, allowlist = %d", len(commands), len(headlessSlashCommands))
	}
	for _, cmd := range commands {
		if cmd.Description == "" {
			t.Fatalf("%s is advertised without a description", cmd.Name)
		}
		if !strings.HasPrefix(cmd.Usage, cmd.Name) {
			t.Fatalf("%s advertises the usage %q", cmd.Name, cmd.Usage)
		}
	}
}

// A command runs beside the conversation: it prints, it never appends a message
// the user did not write, and the output comes back without terminal escapes.
func TestRunCommandCapturesOutput(t *testing.T) {
	runner := commandRunner(t)
	result, err := runner.RunCommand(context.Background(), "thread-1", "/temp")
	if err != nil {
		t.Fatalf("run /temp: %v", err)
	}
	if !result.Handled || !strings.Contains(result.Output, "temperature") {
		t.Fatalf("result = %+v", result)
	}
	if strings.Contains(result.Output, "\x1b[") {
		t.Fatalf("the output kept terminal escapes: %q", result.Output)
	}
	th, err := runner.thread("thread-1")
	if err != nil {
		t.Fatalf("thread: %v", err)
	}
	for _, msg := range th.session.ChatHistory {
		if msg.Role == "user" {
			t.Fatalf("the command appended a user message: %+v", msg)
		}
	}
}

// /clear rewrites the conversation, and the client is told so: the window reads
// the history back instead of only showing what the command printed.
func TestRunCommandReportsAHistoryRewrite(t *testing.T) {
	runner := commandRunner(t)
	th, err := runner.thread("thread-2")
	if err != nil {
		t.Fatalf("thread: %v", err)
	}
	th.session.ChatHistory = []types.Message{
		{Role: "system", Content: "persona"},
		{Role: "user", Content: "hello"},
		{Role: "assistant", Content: "hi"},
	}
	result, err := runner.RunCommand(context.Background(), "thread-2", "/clear")
	if err != nil {
		t.Fatalf("run /clear: %v", err)
	}
	if !result.HistoryChanged {
		t.Fatalf("/clear did not report the rewrite: %+v", result)
	}
	if len(th.session.ChatHistory) != 1 || th.session.ChatHistory[0].Role != "system" {
		t.Fatalf("history after /clear = %+v", th.session.ChatHistory)
	}

	// A command that only reads reports no rewrite.
	if read, err := runner.RunCommand(context.Background(), "thread-2", "/usage"); err != nil {
		t.Fatalf("run /usage: %v", err)
	} else if read.HistoryChanged {
		t.Fatalf("/usage reported a rewrite: %+v", read)
	}
}

// The allowlist is the guard, not the sink: a command that opens a menu is
// refused before it can pick an option on the user's behalf.
func TestRunCommandRefusesInteractiveCommands(t *testing.T) {
	runner := commandRunner(t)
	for _, input := range []string{"/model", "/provider", "/tools", "/hooks", "/sessions", "/cd", "/undo"} {
		if _, err := runner.RunCommand(context.Background(), "thread-3", input); err == nil {
			t.Fatalf("%s was allowed", input)
		} else if !strings.Contains(err.Error(), "terminal") {
			t.Fatalf("%s refused with %q", input, err)
		}
	}
}

// A conversation that is generating keeps the lock for the whole turn: the
// command is refused immediately instead of blocking the window until the model
// is done.
func TestRunCommandRefusesWhileGenerating(t *testing.T) {
	runner := commandRunner(t)
	th, err := runner.thread("thread-4")
	if err != nil {
		t.Fatalf("thread: %v", err)
	}
	th.mu.Lock()
	result, err := runner.RunCommand(context.Background(), "thread-4", "/help")
	th.mu.Unlock()
	if err == nil || !strings.Contains(err.Error(), "generating") {
		t.Fatalf("busy thread = %+v, %v", result, err)
	}
}

// Arguments travel with the command: the allowlist matches the word alone.
func TestHeadlessCommandName(t *testing.T) {
	cases := map[string]bool{
		"/temp 0.8":   true,
		"/mode plan":  true,
		"/model":      false,
		"/model gpt":  false,
		"/usr/bin/ls": false,
		"hello":       false,
	}
	for input, allowed := range cases {
		if _, ok := headlessCommandName(input); ok != allowed {
			t.Fatalf("%q allowed = %v, want %v", input, ok, allowed)
		}
	}
}
