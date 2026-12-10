package agui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// CommandInfo is one slash command a terminal-less client can offer. The
// description is the terminal's own (modes.GetCommands), so a window can never
// advertise a command the CLI does not have.
type CommandInfo struct {
	Name        string `json:"name"`
	Usage       string `json:"usage"`
	Description string `json:"description"`
}

// CommandResult is the outcome of one control-plane command.
type CommandResult struct {
	// Handled is true when the command ran. A command that refused to run
	// returns an error instead.
	Handled bool `json:"handled"`
	// Output is what the command printed, without the terminal's escape
	// sequences: the client renders it with its own palette.
	Output string `json:"output,omitempty"`
	// HistoryChanged is true when the command rewrote the conversation, so the
	// client reads it back instead of only showing the output.
	HistoryChanged bool `json:"historyChanged,omitempty"`
}

// CommandRunner lists and runs slash commands on behalf of a client that has no
// terminal.
//
// Only commands that never ask a question belong here: a headless sink answers
// a selector with its first option, so an interactive command would silently do
// something the user never chose. The runner keeps the allowlist, not the
// client.
type CommandRunner interface {
	// Commands lists the commands a client may offer, in the order it should
	// show them.
	Commands() []CommandInfo
	// RunCommand runs one command against a thread. The input is the whole
	// slash command, arguments included ("/temp 0.8"); the error carries the
	// reason a command is not available.
	RunCommand(ctx context.Context, threadID, input string) (CommandResult, error)
}

// handleCommands lists what the window may offer.
//
//	GET /control/commands → {"commands":[{"name","usage","description"},…]}
func (s *Server) handleCommands(w http.ResponseWriter, r *http.Request) {
	if !s.controlPreflight(w, r) {
		return
	}
	if s.opts.Commands == nil {
		http.Error(w, "commands are not available on this server", http.StatusNotImplemented)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	commands := s.opts.Commands.Commands()
	if commands == nil {
		commands = []CommandInfo{}
	}
	writeJSON(w, http.StatusOK, struct {
		Commands []CommandInfo `json:"commands"`
	}{Commands: commands})
}

// handleCommand runs one command of one conversation.
//
//	POST /control/command ← {"threadId":"…","input":"/compact"}
//	                     → {"handled":true,"output":"…","historyChanged":true}
//
// The command runs beside the conversation instead of inside it: it never
// appends a user message, so a window can offer /compact without teaching the
// model a sentence the user never wrote.
func (s *Server) handleCommand(w http.ResponseWriter, r *http.Request) {
	if !s.controlPreflight(w, r) {
		return
	}
	if s.opts.Commands == nil {
		http.Error(w, "commands are not available on this server", http.StatusNotImplemented)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		ThreadID string `json:"threadId"`
		Input    string `json:"input"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
		http.Error(w, "invalid command body: "+err.Error(), http.StatusBadRequest)
		return
	}
	input := strings.TrimSpace(body.Input)
	if !strings.HasPrefix(input, "/") {
		http.Error(w, "a command starts with /", http.StatusBadRequest)
		return
	}
	result, err := s.opts.Commands.RunCommand(r.Context(), body.ThreadID, input)
	if err != nil {
		// The reason reaches the user: a command that needs the terminal, an
		// unknown one, or a conversation that is still generating.
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// controlPreflight applies CORS, answers a preflight request and enforces the
// bearer token for a control-plane endpoint. It reports whether the caller may
// continue.
func (s *Server) controlPreflight(w http.ResponseWriter, r *http.Request) bool {
	corsApplied := s.applyCORS(w, r)
	if r.Method == http.MethodOptions {
		if corsApplied {
			w.WriteHeader(http.StatusNoContent)
		} else {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
		return false
	}
	if !s.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, value interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
