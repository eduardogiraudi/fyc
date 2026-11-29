package main

import (
	"context"
	"io"
	"testing"
	"time"

	"fuckyourcli/agui"
	"fuckyourcli/tools"
)

// TestInteractorAppliesTheThreadPolicy proves the switch is per conversation
// and is read at the tool call: the auto thread answers without parking, the
// other one still asks (and denies when nobody answers).
func TestInteractorAppliesTheThreadPolicy(t *testing.T) {
	broker := agui.NewBroker(50 * time.Millisecond)
	policies := agui.NewPolicies("deny")
	policies.Set("auto-thread", "auto")
	h := newHITLInteractor(broker, "deny", true, policies)

	req := tools.InteractionRequest{Kind: tools.KindApproval, AllowIndex: 0, DenyIndex: 1}
	runCtx := func(thread string) context.Context {
		sink := agui.NewSink(io.Discard, nil, thread, "r1")
		return agui.WithRun(context.Background(), sink, thread, "r1")
	}

	resp, err := h.Interact(runCtx("auto-thread"), req)
	if err != nil {
		t.Fatalf("auto: %v", err)
	}
	if resp.Choice != req.AllowIndex {
		t.Fatalf("auto choice = %d, want the allow index", resp.Choice)
	}

	// The other conversation keeps the default: it parks, and the unanswered
	// request is denied when the broker's budget runs out.
	resp, err = h.Interact(runCtx("manual-thread"), req)
	if err != nil {
		t.Fatalf("manual: %v", err)
	}
	if resp.Choice != req.DenyIndex {
		t.Fatalf("manual choice = %d, want the deny index", resp.Choice)
	}
}

// TestInteractorAutoStillAsksQuestions: auto approves approvals, not questions
// the window can answer.
func TestInteractorAutoStillAsksQuestions(t *testing.T) {
	broker := agui.NewBroker(50 * time.Millisecond)
	policies := agui.NewPolicies("deny")
	policies.Set("auto-thread", "auto")
	h := newHITLInteractor(broker, "deny", true, policies)

	sink := agui.NewSink(io.Discard, nil, "auto-thread", "r1")
	ctx := agui.WithRun(context.Background(), sink, "auto-thread", "r1")
	_, err := h.Interact(ctx, tools.InteractionRequest{
		Kind:      tools.KindQuestion,
		Questions: []tools.Question{{Question: "Which one?"}},
	})
	// The question parked and timed out: the error is the broker's, not the
	// headless "interactive input not available" refusal.
	if err == nil || err == tools.ErrNoInteractiveInput {
		t.Fatalf("a question must still be asked, got %v", err)
	}
}
