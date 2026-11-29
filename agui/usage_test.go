package agui

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"fuckyourcli/types"
)

// usageRunner reports one model call's accounting, the way the chat loop does.
type usageRunner struct{}

func (usageRunner) Run(_ context.Context, _ RunRequest, sink types.OutputSink) error {
	sink.Reset()
	sink.WriteText("ok")
	sink.WriteNewline()
	if us, ok := sink.(types.UsageSink); ok {
		us.WriteUsage(types.TokenUsage{
			Provider: "anthropic-main", Model: "claude-x",
			InputTokens: 100, OutputTokens: 20, TotalTokens: 120,
			CachedInputTokens: 80, CacheWriteInputTokens: 5,
		})
		us.WriteUsage(types.TokenUsage{
			Provider: "anthropic-main", Model: "claude-x",
			InputTokens: 10, OutputTokens: 2, TotalTokens: 12,
		})
		us.WriteUsage(types.TokenUsage{
			Provider: "openai-main", Model: "gpt-y",
			InputTokens: 7, OutputTokens: 3, TotalTokens: 10,
		})
	}
	return nil
}

func TestRunFinishedCarriesUsage(t *testing.T) {
	ts := httptest.NewServer(NewServer(Options{Token: "s3cr3t"}, usageRunner{}).Handler())
	defer ts.Close()

	events := postRun(t, ts.URL, `{"threadId":"t1","runId":"r1","messages":[{"id":"m1","role":"user","content":"hi"}]}`)
	finished := events[len(events)-1]
	if finished["type"] != EvRunFinished {
		t.Fatalf("expected RUN_FINISHED, got %v", finished["type"])
	}
	raw, err := json.Marshal(finished["usage"])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var usage []TokenUsage
	if err := json.Unmarshal(raw, &usage); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(usage) != 2 {
		t.Fatalf("expected one entry per provider and model, got %+v", usage)
	}
	// Same provider and model are summed; the cache counts stay parts of the
	// input total.
	if usage[0].Provider != "anthropic-main" || usage[0].Model != "claude-x" {
		t.Fatalf("unexpected first entry: %+v", usage[0])
	}
	if usage[0].InputTokens != 110 || usage[0].OutputTokens != 22 || usage[0].TotalTokens != 132 {
		t.Fatalf("expected summed counts, got %+v", usage[0])
	}
	if usage[0].CachedInputTokens != 80 || usage[0].CacheWriteInputTokens != 5 {
		t.Fatalf("expected cache parts preserved, got %+v", usage[0])
	}
	if usage[1].Provider != "openai-main" || usage[1].TotalTokens != 10 {
		t.Fatalf("unexpected second entry: %+v", usage[1])
	}
}

func TestSelectionDecodesForwardedProps(t *testing.T) {
	cases := []struct {
		name string
		body string
		want RunSelection
	}{
		{"absent", `{}`, RunSelection{}},
		{"null", `{"forwardedProps":null}`, RunSelection{}},
		{"not an object", `{"forwardedProps":"model"}`, RunSelection{}},
		{"unrelated keys", `{"forwardedProps":{"trace":"x"}}`, RunSelection{}},
		{"full", `{"forwardedProps":{"kind":"anthropic","provider":"main","model":"claude-x"}}`,
			RunSelection{Kind: "anthropic", Provider: "main", Model: "claude-x"}},
		{"model only", `{"forwardedProps":{"model":"claude-x"}}`, RunSelection{Model: "claude-x"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var in RunAgentInput
			if err := json.Unmarshal([]byte(tc.body), &in); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got := in.Selection(); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestSelectionEmpty(t *testing.T) {
	if !(RunSelection{}).Empty() {
		t.Fatal("zero selection must be empty")
	}
	if (RunSelection{Model: "x"}).Empty() {
		t.Fatal("a model alone is a selection")
	}
}

// selectionRunner records the selection the server resolved for the run.
type selectionRunner struct{ got *RunSelection }

func (r selectionRunner) Run(_ context.Context, req RunRequest, sink types.OutputSink) error {
	*r.got = req.Selection
	sink.Reset()
	sink.WriteText("ok")
	sink.WriteNewline()
	return nil
}

func TestRunRequestCarriesTheSelection(t *testing.T) {
	var got RunSelection
	ts := httptest.NewServer(NewServer(Options{Token: "s3cr3t"}, selectionRunner{got: &got}).Handler())
	defer ts.Close()

	postRun(t, ts.URL, `{"threadId":"t1","runId":"r1","messages":[{"id":"m1","role":"user","content":"hi"}],
		"forwardedProps":{"kind":"anthropic","provider":"Claude","model":"claude-x"}}`)
	want := RunSelection{Kind: "anthropic", Provider: "Claude", Model: "claude-x"}
	if got != want {
		t.Fatalf("selection = %+v, want %+v", got, want)
	}
}
