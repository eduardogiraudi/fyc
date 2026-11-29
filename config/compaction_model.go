package config

import (
	"fmt"
	"strings"

	"fuckyourcli/reasoning"
)

// CompactorKind addresses one of the provider lists for the compaction model.
// It mirrors providerKind in ui_provider.go, but is persisted (a name alone is
// ambiguous: the same name can appear in more than one list).
type CompactorKind string

const (
	CompactorCurrent   CompactorKind = ""
	CompactorGemini    CompactorKind = "gemini"
	CompactorCodex     CompactorKind = "codex"
	CompactorOpenAI    CompactorKind = "openai"
	CompactorResponses CompactorKind = "responses"
	CompactorAnthropic CompactorKind = "anthropic"
)

// CompactionModelConfig is the persisted selection of the model that writes the
// compaction summary. A zero value means "current": the model active at
// compaction time, resolved again on every attempt (a runtime switch through
// /models is followed, the model of the first turn is not).
//
// Model is pinned on purpose: switching provider overwrites the Model field of
// the provider entry, so reading it back would silently follow the active
// model. An empty Model means "the entry's configured model" for a non-active
// entry, and is kept only for hand-edited files.
type CompactionModelConfig struct {
	Kind     string `json:"kind,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
}

// CompactionFailurePolicy decides what a failed compactor request does.
type CompactionFailurePolicy string

const (
	// CompactionFallbackCurrent retries once with the model active at that
	// moment. It never writes the configuration.
	CompactionFallbackCurrent CompactionFailurePolicy = "fallback_current"
	// CompactionAbort interrupts compaction and keeps the history untouched.
	CompactionAbort CompactionFailurePolicy = "abort"
)

// CompactorChoice is a validated selection of who compacts: either the live
// active provider (Current) or a pinned provider entry plus a model.
type CompactorChoice struct {
	Current  bool
	Kind     CompactorKind
	Provider string
	Model    string
}

// SameTarget reports whether two choices address the same connection and model.
// The fallback must not repeat a request that just failed for the same reason.
func (c CompactorChoice) SameTarget(o CompactorChoice) bool {
	if c.Kind != o.Kind || c.Model != o.Model {
		return false
	}
	if c.Kind == CompactorGemini || c.Kind == CompactorCodex {
		return true
	}
	return c.Provider == o.Provider
}

// Label renders the choice for logs and messages.
func (c CompactorChoice) Label() string {
	if c.Current {
		return "current (" + c.Model + ")"
	}
	switch c.Kind {
	case CompactorGemini:
		return "Gemini → " + c.Model
	case CompactorCodex:
		return "Codex → " + c.Model
	}
	name := c.Provider
	if name == "" {
		name = string(c.Kind)
	}
	return name + " → " + c.Model
}

// Compactor resolves the configured compactor and validates it against the
// current provider list. Resolution happens on every attempt (never cached): a
// provider deleted or renamed in the meantime is an error the caller handles
// through the failure policy, not a panic and not a stale index.
func (c Config) Compactor() (CompactorChoice, error) {
	sel := c.CompactionModel
	if CompactorKind(strings.ToLower(strings.TrimSpace(sel.Kind))) == CompactorCurrent {
		return c.ActiveChoice(), nil
	}
	return c.ResolveSelection(sel, "compaction")
}

// ResolveSelection validates a persisted provider+model selection against the
// current provider lists and returns the concrete choice. what names the
// feature in error messages ("compaction", "sub-agent profile \"x\""). An empty
// kind is not "current" here: callers handle that case themselves.
func (c Config) ResolveSelection(sel CompactionModelConfig, what string) (CompactorChoice, error) {
	kind := CompactorKind(strings.ToLower(strings.TrimSpace(sel.Kind)))
	entry, err := c.ProviderEntry(kind, strings.TrimSpace(sel.Provider))
	if err != nil {
		return CompactorChoice{}, err
	}
	model := strings.TrimSpace(sel.Model)
	if model == "" {
		if entry == nil || entry.Model == "" {
			return CompactorChoice{}, fmt.Errorf("%s model is empty", what)
		}
		model = entry.Model
	}
	name := ""
	if entry != nil {
		name = entry.Name
	}
	return CompactorChoice{Kind: kind, Provider: name, Model: model}, nil
}

// ResolveProviderName finds the provider entry called name across the provider
// lists. A value that names a kind instead (gemini, codex, openai, responses,
// anthropic) selects that kind with its active entry. An empty name resolves to
// nothing, so the caller keeps the active selection.
func (c Config) ResolveProviderName(name string) (CompactorKind, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "", nil
	}
	var found CompactorKind
	matches := 0
	for _, kind := range []CompactorKind{CompactorOpenAI, CompactorResponses, CompactorAnthropic} {
		if entry, err := c.ProviderEntry(kind, name); err == nil && entry != nil {
			found = kind
			matches++
		}
	}
	switch matches {
	case 1:
		return found, name, nil
	case 0:
	default:
		return "", "", fmt.Errorf("provider %q names an entry in more than one list: pass the kind too", name)
	}
	if kind := CompactorKind(strings.ToLower(name)); kind != CompactorCurrent {
		if _, ok := providerTypeForKind(kind); ok {
			return kind, "", nil
		}
	}
	return "", "", fmt.Errorf("provider %q is not configured", name)
}

// WithSelection returns a copy of the configuration whose active provider and
// model are the given ones. It never touches the provider entries or the
// persisted configuration, so it is how a per-run selection (AG-UI
// forwardedProps) is applied: the run resolves its provider from the same lists
// the CLI uses, and the next run is unaffected.
func (c Config) WithSelection(kind CompactorKind, provider, model string) (Config, error) {
	choice, err := c.ResolveSelection(CompactionModelConfig{
		Kind:     string(kind),
		Provider: provider,
		Model:    model,
	}, "run")
	if err != nil {
		return c, err
	}
	pt, ok := providerTypeForKind(kind)
	if !ok {
		return c, fmt.Errorf("unknown provider kind %q", string(kind))
	}
	c.Provider = pt
	c.ActiveProviderName = choice.Provider
	c.Model = choice.Model
	// For the multi-provider kinds the entry's own model wins over Config.Model
	// (entryModel), so the copy must carry the chosen model in the entry too.
	// The list is copied first: the receiver's slices are shared.
	switch pt {
	case ProviderOpenAICompatible:
		c.OpenAICompatibleProviders = withEntryModel(c.OpenAICompatibleProviders, choice.Provider, choice.Model)
	case ProviderOpenAIResponsesCompatible:
		c.OpenAIResponsesCompatibleProviders = withEntryModel(c.OpenAIResponsesCompatibleProviders, choice.Provider, choice.Model)
	case ProviderAnthropic:
		c.AnthropicProviders = withEntryModel(c.AnthropicProviders, choice.Provider, choice.Model)
	}
	return c, nil
}

// withEntryModel returns a copy of the list with the named entry's model
// replaced. The entries themselves are values, so the copy is independent.
func withEntryModel(list []OpenAICompatibleProviderConfig, name, model string) []OpenAICompatibleProviderConfig {
	out := append([]OpenAICompatibleProviderConfig(nil), list...)
	for i := range out {
		if out[i].Name == name {
			out[i].Model = model
			break
		}
	}
	return out
}

// ApplySelection makes the given provider and model the active ones for this
// process only: it never writes config.json. It is how `serve --provider/--model`
// overrides the CLI configuration.
func ApplySelection(kind CompactorKind, provider, model string) error {
	next, err := config.WithSelection(kind, provider, model)
	if err != nil {
		return err
	}
	config.Provider = next.Provider
	config.ActiveProviderName = next.ActiveProviderName
	config.Model = next.Model
	return nil
}

// providerTypeForKind maps a provider list to the active-provider type.
func providerTypeForKind(kind CompactorKind) (ProviderType, bool) {
	switch kind {
	case CompactorGemini:
		return ProviderGemini, true
	case CompactorCodex:
		return ProviderCodex, true
	case CompactorOpenAI:
		return ProviderOpenAICompatible, true
	case CompactorResponses:
		return ProviderOpenAIResponsesCompatible, true
	case CompactorAnthropic:
		return ProviderAnthropic, true
	}
	return "", false
}

// ActiveChoice describes the provider and model that are active right now. For
// the multi-provider kinds the entry is resolved again here, so Model is the
// model that will actually be sent (the entry's field, not a stale copy).
func (c Config) ActiveChoice() CompactorChoice {
	choice := CompactorChoice{Current: true, Provider: c.ActiveProviderName, Model: c.Model}
	switch c.Provider {
	case ProviderGemini:
		choice.Kind = CompactorGemini
	case ProviderCodex:
		choice.Kind = CompactorCodex
	case ProviderOpenAICompatible:
		choice.Kind = CompactorOpenAI
	case ProviderOpenAIResponsesCompatible:
		choice.Kind = CompactorResponses
	case ProviderAnthropic:
		choice.Kind = CompactorAnthropic
	}
	if choice.Kind == CompactorCurrent {
		return choice
	}
	if choice.Kind == CompactorGemini || choice.Kind == CompactorCodex {
		choice.Provider = ""
		return choice
	}
	if entry := c.activeEntry(choice.Kind); entry != nil {
		choice.Provider, choice.Model = entry.Name, entry.Model
	}
	return choice
}

// activeEntry finds the entry the active selection points at: by name first,
// then by model (the historical fallback used by findActiveProvider).
func (c Config) activeEntry(kind CompactorKind) *OpenAICompatibleProviderConfig {
	var list []OpenAICompatibleProviderConfig
	switch kind {
	case CompactorOpenAI:
		list = c.OpenAICompatibleProviders
	case CompactorResponses:
		list = c.OpenAIResponsesCompatibleProviders
	case CompactorAnthropic:
		list = c.AnthropicProviders
	default:
		return nil
	}
	if c.ActiveProviderName != "" {
		for i := range list {
			if list[i].Name == c.ActiveProviderName {
				return &list[i]
			}
		}
	}
	for i := range list {
		if list[i].Model == c.Model {
			return &list[i]
		}
	}
	return nil
}

// ProviderType maps the kind onto the configuration's provider type, so a
// reasoning override keyed by provider type still applies.
func (k CompactorKind) ProviderType() ProviderType {
	switch k {
	case CompactorGemini:
		return ProviderGemini
	case CompactorCodex:
		return ProviderCodex
	case CompactorOpenAI:
		return ProviderOpenAICompatible
	case CompactorResponses:
		return ProviderOpenAIResponsesCompatible
	case CompactorAnthropic:
		return ProviderAnthropic
	}
	return ""
}

// ReasoningKey is the key used to look up a per-provider reasoning override.
func (c CompactorChoice) ReasoningKey() string {
	if c.Provider != "" {
		return c.Provider
	}
	return string(c.Kind.ProviderType())
}

// ProviderKindLabel is the human name of a provider list. It is what a provider
// without an entry name of its own (gemini, codex) is called in a picker.
func ProviderKindLabel(kind CompactorKind) string {
	switch kind {
	case CompactorGemini:
		return "Gemini"
	case CompactorCodex:
		return "Codex"
	case CompactorOpenAI:
		return "OpenAI"
	case CompactorResponses:
		return "OpenAI Responses"
	case CompactorAnthropic:
		return "Anthropic"
	}
	return string(kind)
}

// AvailableModels lists the models the given provider offers, fetched from its
// endpoint. A provider that cannot be reached falls back to its configured
// model, so a client always has something to offer.
func (c Config) AvailableModels(kind CompactorKind, provider string) ([]string, error) {
	pt, ok := providerTypeForKind(kind)
	if !ok {
		return nil, fmt.Errorf("unknown provider kind %q", string(kind))
	}
	entry, err := c.ProviderEntry(kind, provider)
	if err != nil {
		return nil, err
	}
	model := ""
	if entry != nil {
		model = entry.Model
	}
	switch kind {
	case CompactorGemini:
		model = c.GeminiModel
	case CompactorCodex:
		model = c.CodexModel
	}
	next := c
	next.Provider, next.ActiveProviderName, next.Model = pt, provider, model
	if pt == ProviderGemini {
		next.GeminiModel = model
	}
	if pt == ProviderCodex {
		next.CodexModel = model
	}
	models, err := availableModels(next)
	if err != nil {
		return nil, err
	}
	// An unconfigured singleton yields an empty entry: a client must never be
	// offered a model it cannot send.
	out := make([]string, 0, len(models))
	for _, m := range models {
		if strings.TrimSpace(m) != "" {
			out = append(out, m)
		}
	}
	return out, nil
}

// ProviderEntries returns the entries of one provider list, in configuration
// order. Gemini and Codex have no list and return nothing.
func (c Config) ProviderEntries(kind CompactorKind) []OpenAICompatibleProviderConfig {
	switch kind {
	case CompactorOpenAI:
		return c.OpenAICompatibleProviders
	case CompactorResponses:
		return c.OpenAIResponsesCompatibleProviders
	case CompactorAnthropic:
		return c.AnthropicProviders
	}
	return nil
}

// ProviderEntry returns the configured provider entry addressed by kind and
// name. gemini and codex are singletons and yield (nil, nil).
func (c Config) ProviderEntry(kind CompactorKind, name string) (*OpenAICompatibleProviderConfig, error) {
	var list []OpenAICompatibleProviderConfig
	switch kind {
	case CompactorGemini, CompactorCodex:
		return nil, nil
	case CompactorOpenAI:
		list = c.OpenAICompatibleProviders
	case CompactorResponses:
		list = c.OpenAIResponsesCompatibleProviders
	case CompactorAnthropic:
		list = c.AnthropicProviders
	default:
		return nil, fmt.Errorf("unknown provider kind %q", string(kind))
	}
	for i := range list {
		if list[i].Name == name {
			return &list[i], nil
		}
	}
	if name == "" {
		return nil, fmt.Errorf("provider is empty")
	}
	return nil, fmt.Errorf("provider %q is not configured", name)
}

// CompactionFailurePolicy returns the effective failure policy. An absent or
// unrecognised value keeps the non-destructive default.
func (c Config) CompactionFailurePolicy() CompactionFailurePolicy {
	switch CompactionFailurePolicy(strings.ToLower(strings.TrimSpace(c.CompactionOnFailure))) {
	case CompactionAbort:
		return CompactionAbort
	default:
		return CompactionFallbackCurrent
	}
}

// CompactorLabel renders the configured compactor for the UI and the banner.
func (c Config) CompactorLabel() string {
	choice, err := c.Compactor()
	if err != nil {
		return "current (invalid compactor: " + err.Error() + ")"
	}
	if choice.Current {
		if choice.Model == "" {
			return "current"
		}
		return "current (" + choice.Model + ")"
	}
	return choice.Label()
}

// ReasoningForKey resolves the reasoning intent and placement override for a
// provider key (an entry name or a provider type). It keeps a compactor's
// thinking settings independent from the active provider's override.
func ReasoningForKey(key string) (reasoning.Intent, *reasoning.Profile) {
	pc, _ := ReasoningForProvider(key)
	return pc.IntentOr(config.Reasoning).Intent(), pc.Profile.ToProfile()
}
