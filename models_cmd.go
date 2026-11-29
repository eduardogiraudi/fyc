package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"fuckyourcli/config"
	"fuckyourcli/models"
)

// runModelsCommand implements `fuckyourcli models [update|list]`: it refreshes
// the local models.dev catalog (reasoning capabilities, limits, ...) used by
// /reasoning and by the reasoning translation tables, and lists the providers
// and models this configuration can sample with.
func runModelsCommand(args []string) error {
	if len(args) == 0 {
		providers, count := models.Load().Stats()
		fmt.Printf("models catalog: %d providers, %d models (stored at %s)\n", providers, count, models.Path())
		fmt.Println("Run 'fuckyourcli models update' to fetch the latest from models.dev.")
		fmt.Println("Run 'fuckyourcli models list' to see the providers and models this configuration offers.")
		return nil
	}
	switch args[0] {
	case "update":
		return runModelsUpdate()
	case "list":
		return runModelsList(args[1:])
	}
	return fmt.Errorf("unknown subcommand %q (usage: fuckyourcli models [update|list])", args[0])
}

func runModelsUpdate() error {
	fmt.Println("Fetching model catalog from models.dev...")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	providers, count, err := models.Update(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("Catalog updated: %d providers, %d models.\n", providers, count)
	return nil
}

// modelEntry is one selectable provider/model pair. Kind is the provider list
// (gemini, codex, openai, responses, anthropic) and Provider the entry name
// inside it: together they address the selection unambiguously, because the
// same name can appear in more than one list.
type modelEntry struct {
	Kind     string `json:"kind"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model"`
}

// runModelsList prints the configured selections, so a client can offer them
// without reading config.json itself. --json is the machine form; the default
// is one line per entry, with the active one marked.
//
// With --kind/--provider it lists the models that one provider offers, fetched
// from its endpoint (a provider that cannot be reached falls back to its
// configured model).
func runModelsList(args []string) error {
	fs := flag.NewFlagSet("models list", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "machine-readable output")
	kind := fs.String("kind", "", "provider list to list the models of (gemini, codex, openai, responses, anthropic)")
	provider := fs.String("provider", "", "provider entry to list the models of")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*kind) != "" || strings.TrimSpace(*provider) != "" {
		return listProviderModels(*kind, *provider, *asJSON)
	}

	cfg := config.Get()
	active := cfg.ActiveChoice()
	out := struct {
		Active    modelEntry   `json:"active"`
		Providers []modelEntry `json:"providers"`
	}{Active: modelEntry{Kind: string(active.Kind), Provider: active.Provider, Model: active.Model}}

	for _, kind := range []config.CompactorKind{
		config.CompactorOpenAI, config.CompactorResponses, config.CompactorAnthropic,
	} {
		for _, entry := range cfg.ProviderEntries(kind) {
			out.Providers = append(out.Providers, modelEntry{
				Kind:     string(kind),
				Provider: entry.Name,
				Model:    entry.Model,
			})
		}
	}
	// The singletons are offered only when they are usable: a model without its
	// credential would fail the run it was chosen for.
	if cfg.GeminiAPIKey != "" {
		out.Providers = append(out.Providers, modelEntry{Kind: string(config.CompactorGemini), Model: cfg.GeminiModel})
	}
	if cfg.CodexAccessToken != "" {
		out.Providers = append(out.Providers, modelEntry{Kind: string(config.CompactorCodex), Model: cfg.CodexModel})
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}
	if len(out.Providers) == 0 {
		fmt.Println("No provider configured. Run 'fuckyourcli config' first.")
		return nil
	}
	for _, entry := range out.Providers {
		marker := "  "
		if entry == out.Active {
			marker = "* "
		}
		fmt.Printf("%s%s\n", marker, entry.label())
	}
	return nil
}

// listProviderModels prints the models one provider offers.
func listProviderModels(kind, provider string, asJSON bool) error {
	cfg := config.Get()
	k := config.CompactorKind(strings.ToLower(strings.TrimSpace(kind)))
	if k == "" {
		// Only the entry name was given: find the list it belongs to.
		var err error
		k, provider, err = cfg.ResolveProviderName(provider)
		if err != nil {
			return err
		}
	}
	models, err := cfg.AvailableModels(k, strings.TrimSpace(provider))
	if err != nil {
		return err
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(struct {
			Models []string `json:"models"`
		}{Models: models})
	}
	for _, model := range models {
		fmt.Println(model)
	}
	return nil
}

// label is the human form of an entry: "provider · model", with the provider
// list named for the singletons (gemini, codex), which have no entry name.
func (e modelEntry) label() string {
	provider := e.Provider
	if provider == "" {
		provider = config.ProviderKindLabel(config.CompactorKind(e.Kind))
	}
	return provider + " · " + e.Model + "  (" + e.Kind + ")"
}
