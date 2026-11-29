package config

import "testing"

func TestWithSelectionKeepsEntriesUntouched(t *testing.T) {
	cfg := compactorTestConfig()
	next, err := cfg.WithSelection(CompactorAnthropic, "Claude", "claude-opus")
	if err != nil {
		t.Fatal(err)
	}
	if next.Provider != ProviderAnthropic || next.ActiveProviderName != "Claude" || next.Model != "claude-opus" {
		t.Fatalf("selection = %s/%s/%s", next.Provider, next.ActiveProviderName, next.Model)
	}
	// The receiver is a copy: the process configuration and the entries keep
	// their own model.
	if cfg.Provider != ProviderOpenAICompatible || cfg.Model != "chat-model" {
		t.Fatalf("receiver mutated: %s/%s", cfg.Provider, cfg.Model)
	}
	if got := cfg.AnthropicProviders[0].Model; got != "claude-sonnet" {
		t.Fatalf("entry model mutated: %s", got)
	}
}

func TestWithSelectionEmptyModelUsesEntryModel(t *testing.T) {
	cfg := compactorTestConfig()
	next, err := cfg.WithSelection(CompactorOpenAI, "Cheap", "")
	if err != nil {
		t.Fatal(err)
	}
	if next.Model != "cheap-model" {
		t.Fatalf("model = %q, want the entry's", next.Model)
	}
}

func TestWithSelectionRejectsUnknownProvider(t *testing.T) {
	cfg := compactorTestConfig()
	if _, err := cfg.WithSelection(CompactorOpenAI, "Nope", "m"); err == nil {
		t.Fatal("expected an error for an unconfigured provider")
	}
	if _, err := cfg.WithSelection(CompactorKind("bogus"), "Work", "m"); err == nil {
		t.Fatal("expected an error for an unknown kind")
	}
}

func TestResolveProviderName(t *testing.T) {
	cfg := compactorTestConfig()
	kind, name, err := cfg.ResolveProviderName("Claude")
	if err != nil || kind != CompactorAnthropic || name != "Claude" {
		t.Fatalf("Claude = %s/%s/%v", kind, name, err)
	}
	// A name in two lists is ambiguous, never guessed.
	if _, _, err := cfg.ResolveProviderName("Cheap"); err == nil {
		t.Fatal("expected an ambiguity error")
	}
	// A kind selects that kind with its active entry.
	kind, name, err = cfg.ResolveProviderName("gemini")
	if err != nil || kind != CompactorGemini || name != "" {
		t.Fatalf("gemini = %s/%s/%v", kind, name, err)
	}
	if _, _, err := cfg.ResolveProviderName("nope"); err == nil {
		t.Fatal("expected an error for an unknown provider")
	}
	if kind, name, err := cfg.ResolveProviderName(""); err != nil || kind != "" || name != "" {
		t.Fatalf("empty = %s/%s/%v", kind, name, err)
	}
}

func TestApplySelectionIsProcessOnly(t *testing.T) {
	previous := config
	t.Cleanup(func() { config = previous })
	config = compactorTestConfig()

	if err := ApplySelection(CompactorAnthropic, "Claude", "claude-opus"); err != nil {
		t.Fatal(err)
	}
	got := Get()
	if got.Provider != ProviderAnthropic || got.ActiveProviderName != "Claude" || got.Model != "claude-opus" {
		t.Fatalf("active = %s/%s/%s", got.Provider, got.ActiveProviderName, got.Model)
	}
	if got.AnthropicProviders[0].Model != "claude-sonnet" {
		t.Fatalf("entry model rewritten: %s", got.AnthropicProviders[0].Model)
	}
}

func TestWithSelectionPinsTheEntryModel(t *testing.T) {
	cfg := compactorTestConfig()
	next, err := cfg.WithSelection(CompactorAnthropic, "Claude", "claude-opus")
	if err != nil {
		t.Fatal(err)
	}
	// The active provider sends the entry's model (entryModel), so the copy must
	// carry the chosen one there too.
	if got := next.AnthropicProviders[0].Model; got != "claude-opus" {
		t.Fatalf("entry model = %q", got)
	}
	if got := next.ActiveChoice().Model; got != "claude-opus" {
		t.Fatalf("active choice model = %q", got)
	}
	// The receiver's list is shared: it must not have been rewritten.
	if got := cfg.AnthropicProviders[0].Model; got != "claude-sonnet" {
		t.Fatalf("receiver entry model = %q", got)
	}
}

func TestAvailableModelsDropsEmptyEntries(t *testing.T) {
	cfg := compactorTestConfig()
	// An unconfigured singleton has no model: the client must not be offered an
	// empty one.
	models, err := cfg.AvailableModels(CompactorGemini, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range models {
		if model == "" {
			t.Fatalf("empty model in %v", models)
		}
	}
	// A configured entry always yields at least its own model.
	models, err = cfg.AvailableModels(CompactorAnthropic, "Claude")
	if err != nil {
		t.Fatal(err)
	}
	if len(models) == 0 {
		t.Fatal("expected the configured model")
	}
	if _, err := cfg.AvailableModels(CompactorKind("bogus"), ""); err == nil {
		t.Fatal("expected an error for an unknown kind")
	}
}
