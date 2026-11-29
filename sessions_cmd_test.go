package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"fuckyourcli/agui"
	"fuckyourcli/providers"
	"fuckyourcli/store"
	"fuckyourcli/types"
)

// captureStdout runs fn with os.Stdout redirected and returns what it printed.
func captureStdout(t *testing.T, fn func() error) string {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stdout
	os.Stdout = writer
	done := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(reader)
		done <- string(data)
	}()
	runErr := fn()
	os.Stdout = saved
	writer.Close()
	out := <-done
	reader.Close()
	if runErr != nil {
		t.Fatalf("command failed: %v", runErr)
	}
	return out
}

func TestThreadSessionIDIsAlwaysAValidSessionID(t *testing.T) {
	for _, id := range []string{"", "abc", "../arbitrary/thread", strings.Repeat("f", 200), "20260101-120000-0123456789abcdef0123456789abcdef"} {
		got := threadSessionID(id)
		if !validSessionID(got) {
			t.Fatalf("thread %q produced an unusable session id %q", id, got)
		}
	}
	// A thread that already names a session keeps it: that is what makes a
	// resumed conversation continue the same document.
	session := "20260101-120000-0123456789abcdef0123456789abcdef"
	if got := threadSessionID(session); got != session {
		t.Fatalf("valid session id rewritten: %q", got)
	}
}

func TestAGUIThreadSavesAndResumesFromTheChatStore(t *testing.T) {
	testWorkspace(t)
	t.Setenv("FYC_LOG_DEBUG", "")
	cfg := logTestBackend(t)
	root := t.TempDir()
	runner := bareLogRunner(root, cfg, agui.MemoryStore{})
	if err := runner.Run(context.Background(), agui.RunRequest{ThreadID: "thread-a", Messages: []types.Message{{Role: "user", Content: "first task"}}}, providers.NewSilentOutputSink()); err != nil {
		t.Fatal(err)
	}
	th, _ := runner.thread("thread-a")
	id := th.session.SessionID
	// The conversation is in the workspace store, where /sessions and the
	// desktop client look for it.
	metas, err := listSessions(store.WorkspaceDir(root))
	if err != nil || len(metas) != 1 || metas[0].ID != id {
		t.Fatalf("session not saved: %v %v", metas, err)
	}
	if metas[0].Title == "" || metas[0].MsgCount == 0 {
		t.Fatalf("saved session has no title or messages: %+v", metas[0])
	}

	// A restarted backend with no thread state rebuilds the conversation from
	// the store: resuming by session id continues the same document.
	restarted := bareLogRunner(root, cfg, agui.MemoryStore{})
	resumed, err := restarted.thread(id)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.session.SessionID != id || !resumed.seeded {
		t.Fatalf("resume did not adopt the session: %q seeded=%v", resumed.session.SessionID, resumed.seeded)
	}
	if len(resumed.session.ChatHistory) != 3 || resumed.session.ChatHistory[0].Role != "system" {
		t.Fatalf("resumed history = %+v", resumed.session.ChatHistory)
	}
	if err := restarted.Run(context.Background(), agui.RunRequest{ThreadID: id, Messages: []types.Message{{Role: "user", Content: "second task"}}}, providers.NewSilentOutputSink()); err != nil {
		t.Fatal(err)
	}
	metas, err = listSessions(store.WorkspaceDir(root))
	if err != nil || len(metas) != 1 || metas[0].ID != id {
		t.Fatalf("resume created a second session: %v %v", metas, err)
	}
}

func TestSessionsCommandListsAndShows(t *testing.T) {
	testWorkspace(t)
	s := &ChatSession{RestrictedRoot: "/work", SessionTitle: "first conversation"}
	s.ChatHistory = []types.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "hello"},
		{Role: "assistant", Content: "hi"},
	}
	if err := saveChatSession(s); err != nil {
		t.Fatal(err)
	}

	out := captureStdout(t, func() error { return runSessionsCommand([]string{"list", "--json"}) })
	var list struct {
		Sessions []sessionEntry `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		t.Fatalf("list --json: %v (%q)", err, out)
	}
	if len(list.Sessions) != 1 || list.Sessions[0].ID != s.SessionID || list.Sessions[0].Title != "first conversation" {
		t.Fatalf("list = %+v", list.Sessions)
	}

	out = captureStdout(t, func() error { return runSessionsCommand([]string{"show", s.SessionID, "--json"}) })
	var doc sessionDocument
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("show --json: %v (%q)", err, out)
	}
	if doc.ID != s.SessionID || len(doc.Messages) != 3 || doc.Messages[1].Content != "hello" {
		t.Fatalf("show = %+v", doc)
	}

	// The human form is one line per conversation, and an unknown id is an
	// error rather than an empty document.
	if out := captureStdout(t, func() error { return runSessionsCommand([]string{"list"}) }); !strings.Contains(out, s.SessionID) {
		t.Fatalf("list output = %q", out)
	}
	if err := runSessionsCommand([]string{"show", "20260101-000000-ffffffffffffffffffffffffffffffff"}); err == nil {
		t.Fatal("an unknown session must fail")
	}
}

func TestAGUIRetryResamplesWithoutDuplicatingTheTurn(t *testing.T) {
	testWorkspace(t)
	t.Setenv("FYC_LOG_DEBUG", "")
	cfg := logTestBackend(t)
	root := t.TempDir()
	runner := bareLogRunner(root, cfg, agui.MemoryStore{})
	if err := runner.Run(context.Background(), agui.RunRequest{ThreadID: "retry-thread", Messages: []types.Message{{Role: "user", Content: "do it"}}}, providers.NewSilentOutputSink()); err != nil {
		t.Fatal(err)
	}
	th, _ := runner.thread("retry-thread")
	before := len(th.session.ChatHistory)
	// A retry carries no messages: the failed turn is already in the history.
	if err := runner.Run(context.Background(), agui.RunRequest{ThreadID: "retry-thread", Retry: true}, providers.NewSilentOutputSink()); err != nil {
		t.Fatal(err)
	}
	users := 0
	for _, m := range th.session.ChatHistory {
		if m.Role == "user" {
			users++
		}
	}
	if users != 1 {
		t.Fatalf("retry duplicated the user turn: %+v", th.session.ChatHistory)
	}
	if len(th.session.ChatHistory) <= before {
		t.Fatalf("retry produced no answer: %+v", th.session.ChatHistory)
	}
}
