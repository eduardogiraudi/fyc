package agui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeCommands is a CommandRunner that records what it was asked to run.
type fakeCommands struct {
	ran     []string
	threads []string
}

func (f *fakeCommands) Commands() []CommandInfo {
	return []CommandInfo{
		{Name: "/help", Usage: "/help", Description: "Show available commands"},
		{Name: "/compact", Usage: "/compact", Description: "Compact chat context"},
	}
}

func (f *fakeCommands) RunCommand(_ context.Context, threadID, input string) (CommandResult, error) {
	f.ran = append(f.ran, input)
	f.threads = append(f.threads, threadID)
	switch input {
	case "/compact":
		return CommandResult{Handled: true, Output: "compacted", HistoryChanged: true}, nil
	case "/model":
		return CommandResult{}, errors.New("/model needs a terminal")
	}
	return CommandResult{Handled: true, Output: "help text"}, nil
}

func newCommandServer(runner CommandRunner) *httptest.Server {
	return httptest.NewServer(NewServer(Options{Token: "s3cr3t", Commands: runner}, fakeRunner{}).Handler())
}

func TestCommandsListsCatalog(t *testing.T) {
	ts := newCommandServer(&fakeCommands{})
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/control/commands", nil)
	req.Header.Set("Authorization", "Bearer s3cr3t")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var doc struct {
		Commands []CommandInfo `json:"commands"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(doc.Commands) != 2 || doc.Commands[0].Name != "/help" || doc.Commands[1].Usage != "/compact" {
		t.Fatalf("commands = %+v", doc.Commands)
	}
	if doc.Commands[0].Description == "" {
		t.Fatalf("a command travels without its description: %+v", doc.Commands[0])
	}
}

func TestCommandRunsAndReportsHistory(t *testing.T) {
	runner := &fakeCommands{}
	ts := newCommandServer(runner)
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/control/command",
		strings.NewReader(`{"threadId":"t1","input":" /compact "}`))
	req.Header.Set("Authorization", "Bearer s3cr3t")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, body)
	}
	var result CommandResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !result.Handled || result.Output != "compacted" || !result.HistoryChanged {
		t.Fatalf("result = %+v", result)
	}
	// The input reaches the runner trimmed, and the thread is the one the body
	// named: a command rewrites one conversation, never the process.
	if len(runner.ran) != 1 || runner.ran[0] != "/compact" || runner.threads[0] != "t1" {
		t.Fatalf("runner saw %v on %v", runner.ran, runner.threads)
	}
}

func TestCommandRefusesWhatTheRunnerRefuses(t *testing.T) {
	ts := newCommandServer(&fakeCommands{})
	defer ts.Close()

	post := func(body string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/control/command", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer s3cr3t")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("post: %v", err)
		}
		return resp
	}

	// A command that needs the terminal: the reason reaches the caller.
	resp := post(`{"threadId":"t1","input":"/model"}`)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), "terminal") {
		t.Fatalf("refused command = %d %s", resp.StatusCode, body)
	}

	// Anything that is not a command is not silently sent as a prompt.
	resp = post(`{"threadId":"t1","input":"hello"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("plain text = %d", resp.StatusCode)
	}
}

func TestCommandEndpointsNeedTheToken(t *testing.T) {
	ts := newCommandServer(&fakeCommands{})
	defer ts.Close()

	for _, target := range []string{"/control/commands", "/control/command"} {
		resp, err := http.Get(ts.URL + target)
		if err != nil {
			t.Fatalf("get %s: %v", target, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s without token = %d", target, resp.StatusCode)
		}
	}
}

// A server without a CommandRunner keeps the endpoints closed instead of
// answering with an empty catalog a client would render as "no commands".
func TestCommandEndpointsUnavailableWithoutRunner(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/control/commands", nil)
	req.Header.Set("Authorization", "Bearer s3cr3t")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("expected 501, got %d", resp.StatusCode)
	}
}
