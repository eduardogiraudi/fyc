package main

import (
	"testing"

	"fuckyourcli/agui"
	"fuckyourcli/config"
	"fuckyourcli/types"
)

func TestUsageOfCountsTheWholePrompt(t *testing.T) {
	cfg := config.Config{Provider: config.ProviderAnthropic, ActiveProviderName: "Claude", Model: "claude-x"}
	// Anthropic reports only the uncached tail as its prompt; the cached part is
	// a part of the input total, never an addition to it.
	result := &types.StreamResult{
		PromptTokens:     10,
		ContextTokens:    100,
		CachedTokens:     80,
		CacheWriteTokens: 5,
		CompletionTokens: 20,
	}
	usage := usageOf(cfg, result)
	if usage.InputTokens != 100 || usage.OutputTokens != 20 || usage.TotalTokens != 120 {
		t.Fatalf("usage = %+v", usage)
	}
	if usage.CachedInputTokens != 80 || usage.CacheWriteInputTokens != 5 {
		t.Fatalf("cache parts = %+v", usage)
	}
	if usage.Provider != "Claude" || usage.Model != "claude-x" {
		t.Fatalf("identity = %s/%s", usage.Provider, usage.Model)
	}
}

func TestUsageOfFallsBackToPromptTokens(t *testing.T) {
	cfg := config.Config{Provider: config.ProviderGemini, Model: "gemini-x"}
	usage := usageOf(cfg, &types.StreamResult{PromptTokens: 42, CompletionTokens: 8})
	if usage.InputTokens != 42 || usage.TotalTokens != 50 {
		t.Fatalf("usage = %+v", usage)
	}
	// No entry name: the kind is the provider label.
	if usage.Provider != "gemini" {
		t.Fatalf("provider = %q", usage.Provider)
	}
}

func TestSessionConfigPrefersTheRunOverride(t *testing.T) {
	previous := config.Get()
	t.Cleanup(func() { _ = previous })

	if got := sessionConfig(nil); got.Provider != config.Get().Provider {
		t.Fatalf("nil session must use the process configuration")
	}
	override := config.Config{Provider: config.ProviderAnthropic, Model: "claude-x"}
	s := &ChatSession{cfgOverride: &override}
	if got := sessionConfig(s); got.Provider != config.ProviderAnthropic || got.Model != "claude-x" {
		t.Fatalf("override ignored: %+v", got)
	}
}

func TestSelectionConfigResolvesTheRunChoice(t *testing.T) {
	base := config.Config{
		Provider:           config.ProviderOpenAICompatible,
		Model:              "chat-model",
		ActiveProviderName: "Work",
		OpenAICompatibleProviders: []config.OpenAICompatibleProviderConfig{
			{Name: "Work", BaseURL: "https://work.test/v1", Model: "chat-model"},
		},
		AnthropicProviders: []config.OpenAICompatibleProviderConfig{
			{Name: "Claude", BaseURL: "https://claude.test", Model: "claude-sonnet"},
		},
	}

	// A full choice switches provider and model for this run only.
	next, err := selectionConfig(base, agui.RunSelection{Kind: "anthropic", Provider: "Claude", Model: "claude-opus"})
	if err != nil {
		t.Fatal(err)
	}
	if next.Provider != config.ProviderAnthropic || next.ActiveProviderName != "Claude" || next.Model != "claude-opus" {
		t.Fatalf("resolved %s/%s/%s", next.Provider, next.ActiveProviderName, next.Model)
	}
	if base.Provider != config.ProviderOpenAICompatible || base.Model != "chat-model" {
		t.Fatalf("base mutated: %s/%s", base.Provider, base.Model)
	}

	// A model alone keeps the provider that is active now.
	next, err = selectionConfig(base, agui.RunSelection{Model: "chat-model-2"})
	if err != nil {
		t.Fatal(err)
	}
	if next.Provider != config.ProviderOpenAICompatible || next.ActiveProviderName != "Work" || next.Model != "chat-model-2" {
		t.Fatalf("resolved %s/%s/%s", next.Provider, next.ActiveProviderName, next.Model)
	}

	// A provider that is not configured fails the run instead of reaching it.
	if _, err := selectionConfig(base, agui.RunSelection{Kind: "anthropic", Provider: "Nope"}); err == nil {
		t.Fatal("expected an error for an unconfigured provider")
	}
}

func TestUsageOfReportsTheEntryModel(t *testing.T) {
	cfg := config.Config{
		Provider:           config.ProviderAnthropic,
		ActiveProviderName: "Claude",
		Model:              "stale",
		AnthropicProviders: []config.OpenAICompatibleProviderConfig{
			{Name: "Claude", Model: "claude-sonnet"},
		},
	}
	usage := usageOf(cfg, &types.StreamResult{PromptTokens: 10, CompletionTokens: 2})
	if usage.Model != "claude-sonnet" || usage.Provider != "Claude" {
		t.Fatalf("usage = %+v", usage)
	}
}
