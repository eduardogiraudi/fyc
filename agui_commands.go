// Package main — the slash commands a client without a terminal can list and
// run. The runner is the only place that decides which of them those are: the
// window asks the backend instead of keeping a second copy of the list.
package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"fyc/agui"
	"fyc/modes"

	"github.com/charmbracelet/x/ansi"
)

// Commands implements agui.CommandRunner. The descriptions are the terminal's
// own (modes.GetCommands), so the palette and /help cannot drift apart.
func (r *aguiRunner) Commands() []agui.CommandInfo {
	described := map[string]string{}
	for _, cmd := range modes.GetCommands() {
		described[cmd.Name] = cmd.Description
	}
	commands := make([]agui.CommandInfo, 0, len(headlessSlashCommands))
	for _, cmd := range headlessSlashCommands {
		commands = append(commands, agui.CommandInfo{
			Name:        cmd.Name,
			Usage:       cmd.Usage,
			Description: described[cmd.Name],
		})
	}
	return commands
}

// RunCommand implements agui.CommandRunner: the command runs on the thread's own
// session, beside its conversation, and never appends a message the user did
// not write.
//
// The request context is not plumbed into the command: the session's command
// path is synchronous and takes none (see (*ChatSession).runCapturedCommand),
// and a cancelled request must not leave /clear half-applied.
func (r *aguiRunner) RunCommand(_ context.Context, threadID, input string) (agui.CommandResult, error) {
	name, allowed := headlessCommandName(input)
	if !allowed {
		return agui.CommandResult{}, fmt.Errorf("%s needs the terminal", name)
	}
	th, err := r.thread(threadID)
	if err != nil {
		return agui.CommandResult{}, err
	}
	// A command rewrites the conversation it belongs to, so it waits for the
	// turn in flight instead of running beside it: /compact during a generation
	// would compact the history the generation is still appending to. The
	// catalogue answers immediately; a client that asks anyway is told when to
	// try again rather than blocking its window until the turn ends.
	if !th.mu.TryLock() {
		return agui.CommandResult{}, errors.New("the conversation is generating: run the command when the turn ends")
	}
	defer th.mu.Unlock()

	before := len(th.session.ChatHistory)
	handled, output := th.session.runCapturedCommand(strings.TrimSpace(input))
	if !handled {
		return agui.CommandResult{}, fmt.Errorf("%s is not available on this server", name)
	}
	// A command says whether it rewrote the conversation, so the client knows to
	// read it back: /mode also touches the system message, but that is not a
	// transcript the window has to reload.
	changed := headlessCommandRewritesHistory(name) || len(th.session.ChatHistory) != before
	// The chat store is what a window reads the conversation back from: save it
	// now, so a client that reloads right after the command sees what it did.
	r.saveThreadSession(th)
	r.persistThread(th)

	return agui.CommandResult{
		Handled: true,
		// The command rendered for a terminal: the client draws its own palette.
		Output:         strings.TrimRight(ansi.Strip(output), "\n"),
		HistoryChanged: changed,
	}, nil
}
