// Package main — the `sessions` command: the workspace chat store, exposed so a
// client can offer the conversations the terminal already has.
//
// The store is the one the chat autosaves into (sessions/index.json plus one
// document per conversation), so listing it here is the same list /sessions
// shows, and resuming one is the same conversation, not a copy.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"fuckyourcli/types"
)

// runSessionsCommand implements `fuckyourcli sessions [list|show]`.
func runSessionsCommand(args []string) error {
	if len(args) == 0 {
		return runSessionsList(nil)
	}
	switch args[0] {
	case "list":
		return runSessionsList(args[1:])
	case "show":
		return runSessionsShow(args[1:])
	}
	return fmt.Errorf("unknown subcommand %q (usage: fuckyourcli sessions [list|show <id>])", args[0])
}

// sessionEntry is one conversation as `sessions list --json` reports it.
type sessionEntry struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	MsgCount  int       `json:"msg_count"`
	Provider  string    `json:"provider,omitempty"`
	Model     string    `json:"model,omitempty"`
}

// runSessionsList prints the workspace conversations, most recently updated
// first. --json is the machine form; the default is one line per session.
func runSessionsList(args []string) error {
	asJSON, err := sessionsFlag(args)
	if err != nil {
		return err
	}
	metas, err := listSessions(getChatHistoryDir())
	if err != nil {
		return err
	}
	entries := make([]sessionEntry, 0, len(metas))
	for _, meta := range metas {
		entries = append(entries, sessionEntry{
			ID:        meta.ID,
			Title:     meta.Title,
			CreatedAt: meta.CreatedAt,
			UpdatedAt: meta.UpdatedAt,
			MsgCount:  meta.MsgCount,
			Provider:  meta.Provider,
			Model:     meta.Model,
		})
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(struct {
			Sessions []sessionEntry `json:"sessions"`
		}{Sessions: entries})
	}
	if len(entries) == 0 {
		fmt.Println("No saved conversation in this workspace.")
		return nil
	}
	for _, entry := range entries {
		title := entry.Title
		if strings.TrimSpace(title) == "" {
			title = "(untitled)"
		}
		fmt.Printf("%s  %-40s %s\n", entry.ID, truncateRunes(title, 40), sessionAge(entry.UpdatedAt))
	}
	return nil
}

// sessionDocument is one conversation as `sessions show --json` reports it: the
// stored messages, so a client can render the transcript it is resuming.
type sessionDocument struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
	Provider  string          `json:"provider,omitempty"`
	Model     string          `json:"model,omitempty"`
	Messages  []types.Message `json:"messages"`
}

// runSessionsShow prints one stored conversation.
func runSessionsShow(args []string) error {
	asJSON, err := sessionsFlag(args)
	if err != nil {
		return err
	}
	var id string
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		if id != "" {
			return fmt.Errorf("usage: fuckyourcli sessions show <id>")
		}
		id = strings.TrimSpace(arg)
	}
	if id == "" {
		return fmt.Errorf("usage: fuckyourcli sessions show <id>")
	}
	// The raw document: image payloads stay blob references, so a conversation
	// with screenshots is not megabytes of base64 on stdout.
	sf, err := readSessionFileRaw(getChatHistoryDir(), id)
	if err != nil {
		return err
	}
	// The index carries the title the user sees in the list (and may have
	// renamed): the derived one is only the fallback.
	title := sessionTitle(sf.Messages)
	if metas, err := listSessions(getChatHistoryDir()); err == nil {
		for _, meta := range metas {
			if meta.ID == sf.ID && strings.TrimSpace(meta.Title) != "" {
				title = meta.Title
				break
			}
		}
	}
	doc := sessionDocument{
		ID:        sf.ID,
		Title:     title,
		CreatedAt: sf.CreatedAt,
		UpdatedAt: sf.UpdatedAt,
		Provider:  sf.Provider,
		Model:     sf.Model,
		Messages:  sf.Messages,
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(doc)
	}
	fmt.Printf("%s  %s\n", doc.ID, doc.Title)
	for _, m := range doc.Messages {
		content := strings.TrimSpace(m.Content)
		if content == "" && len(m.ToolCalls) > 0 {
			names := make([]string, 0, len(m.ToolCalls))
			for _, call := range m.ToolCalls {
				names = append(names, call.Function.Name)
			}
			content = "[" + strings.Join(names, ", ") + "]"
		}
		fmt.Printf("\n%s: %s\n", m.Role, content)
	}
	return nil
}

// sessionsFlag reads the only flag these subcommands take. The id is a
// positional argument, so the flag may come before or after it.
func sessionsFlag(args []string) (bool, error) {
	asJSON := false
	for _, arg := range args {
		switch arg {
		case "--json", "-json":
			asJSON = true
		default:
			if strings.HasPrefix(arg, "-") {
				return false, fmt.Errorf("unknown flag %q", arg)
			}
		}
	}
	return asJSON, nil
}

// truncateRunes shortens a label to at most n runes.
func truncateRunes(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	return string(runes[:n-1]) + "…"
}
