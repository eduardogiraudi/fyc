package main

import (
	"fmt"
	"slices"

	"fyc/config"
	"fyc/reasoning"
	"fyc/ui"
)

// Use the request's resolved plan so catalog facts, thinking and overrides agree
// with the UI. Codex never sends the configured temperature.
func currentTemperatureOmitted() bool {
	cfg := config.Get()
	if !cfg.TemperatureSent() {
		return true
	}
	if cfg.Provider == config.ProviderCodex {
		return true
	}
	model, baseURL := cfg.Model, ""
	var list []config.OpenAICompatibleProviderConfig
	switch cfg.Provider {
	case config.ProviderOpenAICompatible:
		list = cfg.OpenAICompatibleProviders
	case config.ProviderOpenAIResponsesCompatible:
		list = cfg.OpenAIResponsesCompatibleProviders
	case config.ProviderAnthropic:
		list = cfg.AnthropicProviders
	}
	if p := findActiveProvider(list, cfg.ActiveProviderName, cfg.Model); p != nil {
		model = p.Model
		if cfg.Provider != config.ProviderAnthropic {
			baseURL = p.BaseURL
		}
	}
	intent, override := config.ActiveReasoning()
	transport := transportForProvider(cfg.Provider)
	profile, _ := reasoning.Lookup(transport, baseURL, model, override)
	plan, _ := reasoning.Translate(intent, profile)
	path := "temperature"
	if transport == reasoning.GeminiGenerateContent {
		path = "generationConfig.temperature"
	}
	return slices.Contains(plan.Omit, path)
}

// currentTemperatureLabel returns the label of the temperature the current
// request carries, or an empty string when it carries none: the status line
// then leaves the segment out instead of showing an inactive setting.
func currentTemperatureLabel() string {
	if currentTemperatureOmitted() {
		return ""
	}
	return fmt.Sprintf("%.2f", config.Get().Temperature)
}

func currentProviderLine() string {
	return ui.RenderProviderInfo(config.GetCurrentProviderInfo(), currentTemperatureLabel(), currentModeLabel())
}

func currentModeLabel() string {
	if config.Get().NoAsk {
		return "auto"
	}
	return "manual"
}

// toggleAutoModeStats flips auto mode and returns the status line for the new
// mode: the ctrl+o shortcut and a click on the [Mode: …] badge share it, so the
// two paths can never disagree on what the switch did.
func toggleAutoModeStats() ui.StreamStatsMsg {
	config.SetNoAsk(!config.Get().NoAsk)
	return ui.StreamStatsMsg{ProviderInfo: currentProviderLine()}
}
