package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"fyc/config"
	"fyc/models"
	"fyc/store"
	"fyc/ui"
)

// tempSegment returns the temperature value a status line advertises, or ""
// when the line carries none. Styles are stripped first: the label sits inside
// its own style, so the styled line has no contiguous "temp:0.70".
func tempSegment(line string) string {
	plain := ansi.Strip(line)
	const marker = "temp:"
	idx := strings.Index(plain, marker)
	if idx < 0 {
		return ""
	}
	rest := plain[idx+len(marker):]
	if end := strings.IndexByte(rest, ' '); end >= 0 {
		rest = rest[:end]
	}
	return rest
}

func temperatureConfigLoader(t *testing.T) func(config.Config) {
	t.Helper()
	original := config.Get()
	restoreDir := t.TempDir()
	if err := store.WriteJSON(filepath.Join(restoreDir, "config.json"), original, 0o600, false); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("FYC_CONFIG_DIR", dir)
	t.Cleanup(func() {
		os.Setenv("FYC_CONFIG_DIR", restoreDir)
		if err := config.LoadE(); err != nil {
			t.Errorf("restore config: %v", err)
		}
		config.SetNoAsk(original.NoAsk)
		models.Invalidate()
	})
	const catalog = `{"test":{"id":"test","api":"https://example.test/v1","models":{
		"no-temp":{"id":"no-temp","temperature":false},
		"with-temp":{"id":"with-temp","temperature":true},
		"undocumented-temp":{"id":"undocumented-temp"}
	}}}`
	if err := store.WriteFile(models.Path(), []byte(catalog), 0o600); err != nil {
		t.Fatal(err)
	}
	models.Invalidate()
	return func(cfg config.Config) {
		t.Helper()
		cfg.Schema = config.CurrentSchemaVersion
		if err := store.WriteJSON(filepath.Join(dir, "config.json"), cfg, 0o600, false); err != nil {
			t.Fatal(err)
		}
		if err := config.LoadE(); err != nil {
			t.Fatal(err)
		}
	}
}

func temperatureConfig(pt config.ProviderType, model, mode string) config.Config {
	cfg := config.Config{
		Provider: pt, Model: model, Temperature: 0.7, ActiveProviderName: "test",
		Reasoning: config.ReasoningConfig{Mode: mode, Effort: "high", Budget: 8192},
	}
	p := config.OpenAICompatibleProviderConfig{Name: "test", BaseURL: "https://example.test/v1", Model: model}
	switch pt {
	case config.ProviderOpenAICompatible:
		cfg.OpenAICompatibleProviders = []config.OpenAICompatibleProviderConfig{p}
	case config.ProviderOpenAIResponsesCompatible:
		cfg.OpenAIResponsesCompatibleProviders = []config.OpenAICompatibleProviderConfig{p}
	case config.ProviderAnthropic:
		cfg.AnthropicProviders = []config.OpenAICompatibleProviderConfig{p}
	}
	return cfg
}

func TestCurrentTemperatureLabel(t *testing.T) {
	load := temperatureConfigLoader(t)
	for _, pt := range []config.ProviderType{
		config.ProviderOpenAICompatible, config.ProviderOpenAIResponsesCompatible,
		config.ProviderAnthropic, config.ProviderGemini,
	} {
		for _, mode := range []string{"default", "off", "effort", "budget", "adaptive"} {
			for _, model := range []string{"no-temp", "with-temp", "undocumented-temp", "unknown"} {
				t.Run(string(pt)+"/"+mode+"/"+model, func(t *testing.T) {
					load(temperatureConfig(pt, model, mode))
					want := "0.70"
					if model == "no-temp" || (pt == config.ProviderAnthropic && mode != "default" && mode != "off") {
						want = "" // omitted: the status line leaves the segment out
					}
					if got := currentTemperatureLabel(); got != want {
						t.Fatalf("temperature label = %q, want %q", got, want)
					}
					if config.Get().Temperature != 0.7 {
						t.Fatal("rendering changed the saved preference")
					}
				})
			}
		}
	}
	for _, mode := range []string{"default", "off", "effort"} {
		load(temperatureConfig(config.ProviderCodex, "with-temp", mode))
		if got := currentTemperatureLabel(); got != "" {
			t.Fatalf("Codex label = %q, want none", got)
		}
	}
	for _, mode := range []string{"default", "off"} {
		load(temperatureConfig(config.ProviderAnthropic, "claude-opus-4-7", mode))
		if got := currentTemperatureLabel(); got != "" {
			t.Fatalf("adaptive-only Anthropic label = %q, want none", got)
		}
	}
}

func TestTemperatureUsesProviderOverride(t *testing.T) {
	load := temperatureConfigLoader(t)
	cfg := temperatureConfig(config.ProviderAnthropic, "claude-opus-4-7", "effort")
	cfg.ReasoningByProvider = map[string]config.ReasoningProviderConfig{
		"test": {Profile: &config.ReasoningProfileConfig{}},
	}
	load(cfg)
	if got := currentTemperatureLabel(); got != "0.70" {
		t.Fatalf("forced profile should replace detection, got %q", got)
	}
	config.SetReasoningForProvider("test", config.ReasoningProviderConfig{
		Profile: &config.ReasoningProfileConfig{ForbidsTemperature: true},
	})
	if got := currentTemperatureLabel(); got != "" {
		t.Fatalf("forced restriction was ignored: %q", got)
	}
	load(temperatureConfig(config.ProviderAnthropic, "claude-sonnet-4-6", "effort"))
	config.SetReasoningForProvider("test", config.ReasoningProviderConfig{Intent: config.ReasoningConfig{Mode: "off"}})
	if got := currentTemperatureLabel(); got != "0.70" {
		t.Fatalf("provider's thinking-off intent was ignored: %q", got)
	}
}

type temperatureSink struct {
	*recordSink
	providerInfo string
}

func (s *temperatureSink) WriteStats(provider, _ string) { s.providerInfo = provider }

func TestSlashTemperatureSavesPreferenceAndWarns(t *testing.T) {
	load := temperatureConfigLoader(t)
	const warning = "Warning: Temperature is not supported by the current model; preference saved. It will be used when a model that supports it is selected."
	for _, model := range []string{"no-temp", "with-temp"} {
		t.Run(model, func(t *testing.T) {
			load(temperatureConfig(config.ProviderOpenAICompatible, model, "default"))
			sink := &temperatureSink{recordSink: &recordSink{}}
			s := &ChatSession{Sink: sink}
			if handled, modified := handleSlashCommand("/temp 0.8", s); !handled || modified != "" {
				t.Fatalf("command not handled: %v %q", handled, modified)
			}
			if !strings.Contains(sink.text(), "Temperature set to 0.80") {
				t.Fatalf("missing confirmation: %s", sink.text())
			}
			if warned := strings.Contains(sink.text(), warning); warned != (model == "no-temp") {
				t.Fatalf("unexpected warning: %s", sink.text())
			}
			if advertised := tempSegment(sink.providerInfo) == "0.80"; advertised != (model == "with-temp") {
				t.Fatalf("status bar not refreshed: %q", sink.providerInfo)
			}
			var saved config.Config
			if err := store.ReadJSON(filepath.Join(store.ConfigDir(), "config.json"), &saved); err != nil {
				t.Fatal(err)
			}
			if saved.Temperature != 0.8 || config.Get().Temperature != 0.8 {
				t.Fatal("temperature preference was not saved")
			}
			if err := config.LoadE(); err != nil {
				t.Fatal(err)
			}
			if config.Get().Temperature != 0.8 {
				t.Fatal("temperature preference did not survive reload")
			}
		})
	}
}

func TestSlashTemperatureQueryAndInvalidValues(t *testing.T) {
	load := temperatureConfigLoader(t)
	load(temperatureConfig(config.ProviderOpenAICompatible, "no-temp", "default"))
	for _, input := range []string{"/temp", "/temp ", "/temp invalid", "/temp -1", "/temp 3"} {
		sink := &recordSink{}
		handleSlashCommand(input, &ChatSession{Sink: sink})
		if config.Get().Temperature != 0.7 || strings.Contains(sink.text(), "preference saved") {
			t.Fatalf("query/invalid input changed preference: %q: %s", input, sink.text())
		}
		if strings.TrimSpace(input) == "/temp" && !strings.Contains(sink.text(), "Current temperature: 0.70") {
			t.Fatalf("query failed: %s", sink.text())
		}
	}
}

func TestTemperatureStatusRefreshAfterModelAndReasoningChanges(t *testing.T) {
	load := temperatureConfigLoader(t)
	load(temperatureConfig(config.ProviderOpenAICompatible, "no-temp", "default"))
	m := newChatModel(&ChatSession{}, nil, nil, nil)
	if tempSegment(m.statsProviderInfo) != "" {
		t.Fatalf("initial status advertises an omitted temperature: %q", m.statsProviderInfo)
	}
	load(temperatureConfig(config.ProviderOpenAICompatible, "with-temp", "default"))
	updated, _ := m.Update(generationDoneMsg{})
	m = updated.(chatModel)
	if tempSegment(m.statsProviderInfo) != "0.70" {
		t.Fatalf("model switch left stale status: %q", m.statsProviderInfo)
	}
	load(temperatureConfig(config.ProviderAnthropic, "claude-sonnet-4-6", "effort"))
	updated, _ = m.Update(generationDoneMsg{})
	m = updated.(chatModel)
	if tempSegment(m.statsProviderInfo) != "" {
		t.Fatalf("thinking change left stale status: %q", m.statsProviderInfo)
	}
	config.SetReasoning(config.ReasoningConfig{Mode: "off"})
	updated, _ = m.Update(generationDoneMsg{})
	m = updated.(chatModel)
	if tempSegment(m.statsProviderInfo) != "0.70" {
		t.Fatalf("thinking off left stale status: %q", m.statsProviderInfo)
	}
	sink := &temperatureSink{recordSink: &recordSink{}}
	toggleAutoMode(sink)
	if tempSegment(sink.providerInfo) != "0.70" {
		t.Fatalf("auto toggle lost temperature: %q", sink.providerInfo)
	}
	config.SetReasoning(config.ReasoningConfig{Mode: "effort", Effort: "high"})
	toggleAutoMode(sink)
	if tempSegment(sink.providerInfo) != "" {
		t.Fatalf("auto toggle lost omission: %q", sink.providerInfo)
	}
}

// The renderer accepts the same resolved label used by the startup banner.
func TestTemperatureProviderRenderer(t *testing.T) {
	load := temperatureConfigLoader(t)
	load(temperatureConfig(config.ProviderOpenAICompatible, "no-temp", "default"))
	line := ui.RenderProviderInfo("test", currentTemperatureLabel(), "manual")
	if tempSegment(line) != "" || strings.Contains(line, "0.70") {
		t.Fatalf("renderer displayed an inactive preference: %q", line)
	}
}

func TestTemperatureUsesActualRequestModel(t *testing.T) {
	load := temperatureConfigLoader(t)
	cfg := temperatureConfig(config.ProviderOpenAICompatible, "with-temp", "default")
	cfg.OpenAICompatibleProviders[0].Model = "no-temp"
	load(cfg)
	if currentTemperatureLabel() != "" {
		t.Fatal("active provider's request model must win over the global model")
	}
	// A catalog omission still wins over an extra-body temperature.
	config.SetReasoning(config.ReasoningConfig{ExtraBody: map[string]any{"temperature": 1.2}})
	if currentTemperatureLabel() != "" {
		t.Fatal("extra body bypassed the request's omission policy")
	}
}

// The built-in default sends no temperature at all: the provider decides.
func TestTemperatureOmittedByDefault(t *testing.T) {
	load := temperatureConfigLoader(t)
	cfg := temperatureConfig(config.ProviderOpenAICompatible, "with-temp", "default")
	cfg.Temperature = config.TemperatureOmitted
	load(cfg)
	if got := currentTemperatureLabel(); got != "" {
		t.Fatalf("label = %q, want none", got)
	}
	if config.Get().Temperature != config.TemperatureOmitted {
		t.Fatalf("rendering changed the sentinel: %v", config.Get().Temperature)
	}
}

func TestSlashTemperatureOmit(t *testing.T) {
	load := temperatureConfigLoader(t)
	load(temperatureConfig(config.ProviderOpenAICompatible, "with-temp", "default"))
	sink := &temperatureSink{recordSink: &recordSink{}}
	if handled, _ := handleSlashCommand("/temp omit", &ChatSession{Sink: sink}); !handled {
		t.Fatal("command not handled")
	}
	if config.Get().Temperature != config.TemperatureOmitted || config.Get().TemperatureSent() {
		t.Fatalf("temperature = %v, want the omitted sentinel", config.Get().Temperature)
	}
	if tempSegment(sink.providerInfo) != "" {
		t.Fatalf("status bar still advertises a temperature: %q", sink.providerInfo)
	}
	query := &recordSink{}
	handleSlashCommand("/temp", &ChatSession{Sink: query})
	if !strings.Contains(query.text(), "omitted (provider default)") {
		t.Fatalf("query did not report the omission: %s", query.text())
	}
	// A number turns the setting back on.
	handleSlashCommand("/temp 0.8", &ChatSession{Sink: &recordSink{}})
	if !config.Get().TemperatureSent() || config.Get().Temperature != 0.8 {
		t.Fatalf("temperature = %v, want 0.8", config.Get().Temperature)
	}
	if err := config.LoadE(); err != nil {
		t.Fatal(err)
	}
	if config.Get().Temperature != 0.8 {
		t.Fatal("temperature preference did not survive reload")
	}
}
