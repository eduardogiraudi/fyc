// Package main — streaming logic: routes to the active provider and handles the chat/tool loop.
package main

import (
	"fmt"
	"fyc/agui"
	"fyc/config"
	"fyc/providers"
	"fyc/tools"
	"fyc/types"
	"fyc/ui"
	"strings"
)

// streamOptions controls per-provider behaviour inside the shared loop.
type streamOptions struct {
	includeReasoningSignature bool
	includeToolCallID         bool
	retryFirstRequest         bool
}

// streamChat dispatches to the correct provider's streaming function.
func streamChat(s *ChatSession) {
	streamChatWithRetry(s, false)
}

func streamChatWithRetry(s *ChatSession, retry bool) {
	cfg := sessionConfig(s)
	opts := streamOptions{retryFirstRequest: retry, includeToolCallID: true}
	switch cfg.Provider {
	case config.ProviderGemini:
		// Gemini requires thought signatures when replaying tool calls.
		opts.includeReasoningSignature = true
	case config.ProviderAnthropic:
		opts.includeReasoningSignature = true
	}
	streamProviderChat(s, opts)
}

// sessionConfig is the configuration a session samples with: its own override
// when the AG-UI backend pinned one for this run, the process-wide one
// otherwise.
func sessionConfig(s *ChatSession) config.Config {
	if s != nil && s.cfgOverride != nil {
		return *s.cfgOverride
	}
	return config.Get()
}

// streamProviderChat is the single, shared streaming/tool loop used by every provider.
func streamProviderChat(s *ChatSession, opts streamOptions) {
	cfg := sessionConfig(s)
	sink := chatSink(s)

	provider, err := buildProvider(cfg, s)
	if err != nil {
		sinkLine(sink, ui.InfoStyle.Render(err.Error()+". Please run 'fyc config' to configure."))
		return
	}

	streamProviderLoop(s, opts, cfg, provider, getCompactionResponse)
}

func streamProviderLoop(s *ChatSession, opts streamOptions, cfg config.Config, provider types.Provider, respond compactionResponder) {
	// Resending sits outside the logger so every attempt is logged on its own.
	provider = providers.WithStreamResend(providers.WithLogging(provider))
	sink := chatSink(s)
	instruction := ""
	if opts.retryFirstRequest && s.retryRequest != nil {
		instruction = s.retryRequest.instruction
	}
	s.retryRequest = nil
	var lastResult *types.StreamResult
	// A single cancellable context spans the whole turn — the provider call and
	// the tool calls it produces — so ctrl+c in the TUI (or a client disconnect
	// in the AG-UI server) aborts both. runContext() returns this context, so a
	// tool that is running is stopped with the turn (see exec_tool.go).
	ctx := newGenerationContext(s)
	defer finishGeneration(s)
	const maxCompactionsPerTurn = 2
	attempts := 0
	firstRequest := true
	for {
		if ctx.Err() != nil {
			return
		}
		// This boundary is reached only before sampling or after a complete
		// tool batch; interrupted AG-UI calls exit below without reaching it.
		retrying := firstRequest && opts.retryFirstRequest
		if !retrying && (firstRequest || cfg.CompactionMidTurn) && attempts < maxCompactionsPerTurn {
			if maybeAutoCompactWith(ctx, s, sink, cfg.CompactionMidTurn, respond) {
				attempts++
			}
		}
		firstRequest = false
		if ctx.Err() != nil {
			return
		}
		// Mid-turn compaction may have moved transport-only instructions into
		// history. From this boundary onward, let history carry them alone.
		if instruction != "" && cfg.Provider != config.ProviderGemini && historyHasModeInstructions(s.ChatHistory, instruction) {
			instruction = ""
		}
		if !retrying && instruction == "" {
			restoreModeInstructions(s, cfg.Provider)
		}
		if !applyDelay(ctx) {
			return
		}
		sink.Reset()

		// Bound context growth: only the most recent media stay attached.
		messages := pruneScreenshotImages(s.ChatHistory, config.EffectiveMaxMedia())
		if instruction != "" && cfg.Provider != config.ProviderGemini {
			// Transport-only instructions must not split a completed tool batch
			// or change the conversation guarded by the retry fingerprint.
			modeMessage := types.Message{Role: "system", Content: instruction}
			if len(messages) > 0 && messages[0].Role == "system" {
				messages[0].Content += "\n\n" + instruction
			} else {
				messages = append([]types.Message{modeMessage}, messages...)
			}
		}
		result, err := provider.StreamChat(ctx, messages, s.getToolsForAI(), sink)

		if err == nil && result == nil {
			err = fmt.Errorf("provider returned no response")
		}
		if err != nil {
			sinkError(sink, err)
			if ctx.Err() == nil {
				if checkpoint := newRetryRequest(s); checkpoint != nil {
					checkpoint.instruction = instruction
					if cfg.Provider == config.ProviderGemini && checkpoint.mode != nil {
						checkpoint.instruction = "[INSTRUCTIONS]: " + checkpoint.mode.GetInstructions(s.subagentsEnabled())
					}
					s.retryRequest = checkpoint
					sinkLine(sink, ui.TipStyle.Render("Use /retry to repeat the failed provider request; completed tools will not be rerun."))
				}
			}
			return
		}

		measuredMessages := len(s.ChatHistory)
		appendAssistantStreamResult(s, result, opts.includeReasoningSignature, cfg.Model)

		if result.Interrupted {
			sinkLine(sink, ui.InfoStyle.Render("[generation interrupted — saved to context]"))
			return
		}

		// A truncated turn (Anthropic max_tokens / context window) must not look
		// like a completed one: tell the user the reply is incomplete.
		if responseTruncated(result.FinishReason) {
			sinkLine(sink, ui.TipStyle.Render("[truncated response: stop_reason="+result.FinishReason+"]"))
		}

		// Keep the provider's own measure of the context it just received: it
		// drives the compaction trigger (see contextTokens in tokens.go).
		s.lastProviderTokens, s.lastProviderMessages = result.ContextTokens, measuredMessages
		lastResult = result

		if result.FinishReason != "tool_calls" && len(result.ToolCalls) == 0 {
			break
		}

		handleToolCalls(s, sink, result.ToolCalls, opts.includeToolCallID)
		if agui.RunInterrupted(s.runContext()) != nil {
			// The run was suspended for a standard AG-UI interrupt: the turn ends
			// here and the run finishes with the interrupt outcome, so no stats
			// are emitted and no further provider call happens.
			return
		}
		if ctx.Err() != nil {
			// The turn was aborted while a tool was running (ctrl+c in the TUI, a
			// disconnect in the server): the command was killed (see exec_tool.go)
			// and the turn stops here instead of asking the provider again.
			sinkLine(sink, ui.InfoStyle.Render("[turn aborted — running command stopped]"))
			return
		}
		printProviderAndTokenStats(sink, cfg, result)
	}

	printProviderAndTokenStats(sink, cfg, lastResult)

	// Refresh the custom status-bar hook (if any). It runs independently of the
	// token stats (some providers report no prompt tokens) and never blocks the
	// turn: the command runs in the background.
	root := ""
	if s != nil {
		root = s.RestrictedRoot
	}
	refreshStatusHookOnTurn(sink, root)
}

func chatSink(s *ChatSession) types.OutputSink {
	if s != nil && s.Sink != nil {
		return s.Sink
	}
	return providers.NewSilentOutputSink()
}

func sinkLine(sink types.OutputSink, text string) {
	sink.WriteText(text)
	sink.WriteNewline()
}

func sinkBlankLine(sink types.OutputSink) {
	sink.WriteNewline()
}

func sinkError(sink types.OutputSink, err error) {
	sinkLine(sink, ui.InfoStyle.Render("Error: "+err.Error()))
}

func appendAssistantStreamResult(s *ChatSession, result *types.StreamResult, includeReasoningSignature bool, model string) {
	if result == nil || (result.Content == "" && result.ReasoningContent == "" && result.ReasoningItem == "" && len(result.ToolCalls) == 0) {
		return
	}
	msg := types.Message{Role: "assistant", Content: result.Content, ReasoningContent: result.ReasoningContent}
	if includeReasoningSignature {
		msg.ReasoningSignature = result.ReasoningSignature
	}
	// Encrypted reasoning state (Responses API) is replayed verbatim next turn;
	// it is only ever set by providers that requested it. The producing model is
	// recorded so a hot model switch drops a stale (model-bound) item instead of
	// replaying it to a model that cannot read it.
	msg.ReasoningItem = result.ReasoningItem
	if result.ReasoningItem != "" {
		msg.ReasoningModel = model
	}
	if len(result.ToolCalls) > 0 {
		msg.ToolCalls = make([]types.ToolCall, len(result.ToolCalls))
		copy(msg.ToolCalls, result.ToolCalls)
	}
	s.ChatHistory = append(s.ChatHistory, msg)
}

// errToolAborted is the result recorded for the tool calls of a batch that never
// ran because the turn was aborted (ctrl+c / client disconnect) while an earlier
// call of the same batch was executing.
const errToolAborted = "error: turn aborted before this tool ran"

// handleToolCalls executes the tool calls of one assistant turn.
func handleToolCalls(s *ChatSession, sink types.OutputSink, toolCalls []types.ToolCall, includeToolCallID bool) {
	handleToolCallsWithSink(s, sink, toolCalls, includeToolCallID, true)
}

// handleToolCallsWithSink executes the tool calls of one assistant turn.
//
// announce controls the TOOL_CALL_START/ARGS/END emission: a resumed run replays
// the tool calls an interrupted run left pending and, per the AG-UI interrupt
// rules, must not announce them again — it only reports their TOOL_CALL_RESULT.
func handleToolCallsWithSink(s *ChatSession, sink types.OutputSink, toolCalls []types.ToolCall, includeToolCallID, announce bool) {
	// Structured tool-event sinks (AG-UI) receive TOOL_CALL_START/ARGS/END/RESULT
	// instead of the unstructured WriteToolOutput used by the TUI.
	structured, hasStructured := sink.(types.ToolEventSink)
	runCtx := s.runContext()

	// Persist IDs for the entire batch before execution, including calls that
	// may be interrupted or aborted. Gemini ignores these IDs on the wire.
	for i := range toolCalls {
		if toolCalls[i].ID == "" {
			toolCalls[i].ID = agui.NewID("call")
			assignToolCallID(s, i, toolCalls[i].ID)
		}
	}

	for i, tc := range toolCalls {
		if i > 0 {
			sinkBlankLine(sink)
		}

		lbl := tools.DescribeTool(tc.Function.Name, tc.Function.Arguments)
		spinnerLabel := strings.TrimSuffix(lbl.Present, "...")

		callID := tc.ID
		if hasStructured && announce {
			structured.ToolCallStarted(callID, tc.Function.Name, tc.Function.Arguments)
		}

		// If spawn_subagents, set up the live panel
		if tc.Function.Name == "spawn_subagents" {
			panel := ui.NewSubagentPanel()
			sink.StartSubagentPanel(panel)
			tools.SubagentBufferProvider = panel.AddAgent
		}
		// Bind the call to the context: an interaction raised inside the tool
		// becomes a tool-bound AG-UI interrupt (level 2, reason "tool_call").
		callCtx := agui.WithToolCall(runCtx, callID, tc.Function.Name)
		if ts, ok := sink.(types.ToolStartSink); ok {
			ts.ToolStarted(spinnerLabel)
		}
		sink.StartSpinner(spinnerLabel)
		res := tools.ExecuteToolWithSpinner(callCtx, tc, s.GlobalIgnore, s.workspace(), s.MCPManager)
		sink.StopSpinner()

		// Clean up subagent panel after spawn_subagents completes
		if tc.Function.Name == "spawn_subagents" {
			tools.SubagentBufferProvider = nil
			// subagentPanel cleared on StreamToolOutputMsg in chatModel
		}

		if agui.RunInterrupted(runCtx) != nil {
			// The run was suspended for a standard AG-UI interrupt: this call
			// stays pending (its TOOL_CALL_RESULT belongs to the resumed run) and
			// so does every following call of the turn.
			return
		}

		outputLabel := lbl.Done
		if types.ToolResultFailed(res.Text) {
			outputLabel = lbl.Failed
		}
		if hasStructured {
			structured.ToolCallFinished(callID, tc.Function.Name, res.Text)
		} else if ds, ok := sink.(types.ToolDetailSink); ok && res.Detail != "" {
			// The detail is human-facing only (the changed lines of a patch):
			// a sink that can show it gets it, the others keep the plain text.
			ds.WriteToolOutputDetail(outputLabel, res.Text, res.Detail)
		} else {
			sink.WriteToolOutput(outputLabel, res.Text)
		}
		msg := types.Message{
			Role:    "tool",
			Name:    tc.Function.Name,
			Content: res.Text,
			// Kept for the UI (session replay expands it); never sent to a model.
			ToolDetail: res.Detail,
		}
		if len(res.Images) > 0 {
			msg.Images = res.Images
		}
		msg.ToolCallID = tc.ID
		s.ChatHistory = append(s.ChatHistory, msg)

		if runCtx.Err() != nil {
			// The turn was aborted while this tool ran (ctrl+c / client
			// disconnect): record a result for every call of the batch that never
			// executed, so the replayed history has one result per announced call.
			for _, rest := range toolCalls[i+1:] {
				aborted := types.Message{
					Role:    "tool",
					Name:    rest.Function.Name,
					Content: errToolAborted,
				}
				aborted.ToolCallID = rest.ID
				s.ChatHistory = append(s.ChatHistory, aborted)
			}
			return
		}
	}
}

// assignToolCallID stores a synthetic tool-call id into the last assistant
// message of the history, so a resumed run replays that call under the same id
// (the interrupt raised for it is bound to it).
func assignToolCallID(s *ChatSession, i int, callID string) {
	if s == nil || callID == "" {
		return
	}
	for j := len(s.ChatHistory) - 1; j >= 0; j-- {
		msg := &s.ChatHistory[j]
		if msg.Role != "assistant" || len(msg.ToolCalls) == 0 {
			continue
		}
		if i < len(msg.ToolCalls) {
			msg.ToolCalls[i].ID = callID
		}
		return
	}
}

func printProviderAndTokenStats(sink types.OutputSink, cfg config.Config, result *types.StreamResult) {
	if result == nil || (result.PromptTokens <= 0 && result.ContextTokens <= 0) {
		return
	}
	modeStr := "manual"
	if config.Get().NoAsk {
		modeStr = "auto"
	}
	providerInfo := cfg.ProviderInfo()
	providerLine := ui.RenderProviderInfo(providerInfo, currentTemperatureLabel(), modeStr)
	tokenLine := tokenStatsLine(result)
	sink.WriteStats(providerLine, tokenLine)
	if us, ok := sink.(types.UsageSink); ok {
		us.WriteUsage(usageOf(cfg, result))
	}
}

// usageOf converts a provider result into the protocol's accounting: the whole
// prompt is the input count (Anthropic reports only the uncached tail as its
// prompt), and the cache figures are parts of it.
func usageOf(cfg config.Config, result *types.StreamResult) types.TokenUsage {
	input := result.ContextTokens
	if input <= 0 {
		input = result.PromptTokens
	}
	// The choice is the same resolution the provider used, so the entry's model
	// is reported rather than a stale copy of Config.Model.
	choice := cfg.ActiveChoice()
	provider := choice.Provider
	if provider == "" {
		provider = string(cfg.Provider)
	}
	usage := types.TokenUsage{
		Provider:              provider,
		Model:                 choice.Model,
		InputTokens:           input,
		OutputTokens:          result.CompletionTokens,
		CachedInputTokens:     result.CachedTokens,
		CacheWriteInputTokens: result.CacheWriteTokens,
	}
	usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	return usage
}

// findActiveProvider searches first by active name, then by model as fallback.
func findActiveProvider(list []config.OpenAICompatibleProviderConfig, activeName, model string) *config.OpenAICompatibleProviderConfig {
	if activeName != "" {
		for _, p := range list {
			if p.Name == activeName {
				return &p
			}
		}
	}
	for _, p := range list {
		if p.Model == model {
			return &p
		}
	}
	return nil
}

// buildProvider constructs the active provider based on the current configuration.
func buildProvider(cfg config.Config, s *ChatSession) (providers.Provider, error) {
	return newProvider(cfg, cfg.ActiveChoice(), s)
}

// newProvider builds a provider for a resolved choice: the live active one
// (buildProvider), or the pinned model configured for compaction. Compaction
// and streaming share this single construction path so a compactor cannot drift
// from the credentials, base URL and reasoning rules of its provider entry.
func newProvider(cfg config.Config, choice config.CompactorChoice, s *ChatSession) (providers.Provider, error) {
	// The reasoning intent and, when the user declared one, the placement
	// override for this provider. Without an override the profile is
	// auto-detected by the providers (built-in table + models.dev catalog).
	// The compactor resolves its own key: inheriting the active provider's
	// override would translate the thinking fields for the wrong model.
	intent, override := config.ActiveReasoning()
	if !choice.Current {
		intent, override = config.ReasoningForKey(choice.ReasoningKey())
	}
	switch choice.Kind {
	case config.CompactorGemini:
		if cfg.GeminiAPIKey == "" {
			return nil, fmt.Errorf("Gemini API key not set")
		}
		p := providers.NewGeminiProvider(cfg.GeminiAPIKey, choice.Model, cfg.Temperature)
		if s != nil && s.CurrentMode != nil {
			p.SystemInstruction = s.CurrentMode.GetInstructions(s.subagentsEnabled())
		}
		p.SetReasoning(intent, override)
		return p, nil

	case config.CompactorOpenAI:
		ap := findActiveProvider(cfg.OpenAICompatibleProviders, choice.Provider, choice.Model)
		if ap == nil {
			return nil, fmt.Errorf("OpenAI Compatible provider not found")
		}
		p := providers.NewOpenAICompatibleProvider(
			ap.BaseURL, ap.APIKey, entryModel(ap, choice),
			ap.Name, cfg.Temperature, false, "",
		)
		p.SetReasoning(intent, override)
		return p, nil

	case config.CompactorResponses:
		ap := findActiveProvider(cfg.OpenAIResponsesCompatibleProviders, choice.Provider, choice.Model)
		if ap == nil {
			return nil, fmt.Errorf("OpenAI Responses API Compatible provider not found")
		}
		p := providers.NewOpenAIResponsesCompatibleProvider(
			ap.BaseURL, ap.APIKey, entryModel(ap, choice),
			ap.Name, cfg.Temperature, false, "",
		)
		p.SetReasoning(intent, override)
		return p, nil

	case config.CompactorAnthropic:
		ap := findActiveProvider(cfg.AnthropicProviders, choice.Provider, choice.Model)
		if ap == nil {
			return nil, fmt.Errorf("Anthropic provider not found")
		}
		p := providers.NewAnthropicProvider(ap.BaseURL, ap.APIKey, entryModel(ap, choice), ap.Name, cfg.Temperature)
		p.SetReasoning(intent, override)
		return p, nil

	case config.CompactorCodex:
		token, err := config.CodexFreshAccessToken()
		if err != nil {
			return nil, err
		}
		p := providers.NewCodexProvider(token, choice.Model, cfg.Temperature, false, "")
		p.SetReasoning(intent, override)
		p.Refresh = config.CodexForceRefresh
		return p, nil

	default:
		return nil, fmt.Errorf("unsupported provider")
	}
}

// entryModel returns the model a request must carry: the active selection keeps
// the entry's model (a /models switch rewrites it), a pinned compactor uses the
// model it was configured with.
func entryModel(ap *config.OpenAICompatibleProviderConfig, choice config.CompactorChoice) string {
	if choice.Current || choice.Model == "" {
		return ap.Model
	}
	return choice.Model
}

func historyHasModeInstructions(history []types.Message, instruction string) bool {
	for _, message := range history {
		if message.Role == "user" && message.Content == instruction {
			return true
		}
	}
	return false
}

// restoreModeInstructions repairs legacy pre-turn compaction before sampling,
// not on the next user input. In-turn compaction already retained the block.
func restoreModeInstructions(s *ChatSession, provider config.ProviderType) {
	active := s.activeMode()
	if active == nil || provider == config.ProviderGemini {
		return
	}
	instruction := "[INSTRUCTIONS]: " + active.GetInstructions(s.subagentsEnabled())
	if historyHasModeInstructions(s.ChatHistory, instruction) {
		return
	}
	if s.turnModeOverride == nil && !s.claimModeInstructions(active, false) {
		return
	}
	at := 0
	for at < len(s.ChatHistory) && s.ChatHistory[at].Role == "system" {
		at++
	}
	history := make([]types.Message, 0, len(s.ChatHistory)+1)
	history = append(history, s.ChatHistory[:at]...)
	history = append(history, types.Message{Role: "user", Content: instruction})
	s.ChatHistory = append(history, s.ChatHistory[at:]...)
}

func responseTruncated(reason string) bool {
	switch strings.ToLower(reason) {
	case "length", "max_tokens", "max_output_tokens", "model_context_window_exceeded", "incomplete":
		return true
	}
	return false
}

// tokenStatsLine returns the one figure the status row still carries besides
// the context gauge: the cache miss of the last request, over the whole prompt.
// Completion, cache reads/writes and the context size were dropped from the row
// — the gauge already shows the context, and the rest is a per-request detail
// nobody acts on. An empty string means the provider said nothing about caching.
func tokenStatsLine(result *types.StreamResult) string {
	miss, total, ok := cacheMissTokens(result)
	if !ok {
		return ""
	}
	// The gauge's own text colour: the two figures belong to the same read-out.
	return ui.InfoStyle.Render("cache miss: " + ui.FormatTokenCount(miss) + "/" + ui.FormatTokenCount(total))
}

// cacheMissTokens is the part of the last prompt billed at full price: the whole
// prompt minus the cache reads. ContextTokens holds that whole prompt for every
// provider (Anthropic reports only the uncached tail as its prompt, while the
// OpenAI-compatible, Responses and Gemini counts include the cached part), so it
// is the only denominator that means the same thing everywhere. Caching is only
// claimed when the provider reported something about it: a provider that never
// caches must not look like a total miss.
func cacheMissTokens(result *types.StreamResult) (miss, total int, ok bool) {
	if result == nil {
		return 0, 0, false
	}
	total = result.ContextTokens
	if total <= 0 {
		total = result.PromptTokens
	}
	if total <= 0 || (result.CachedTokens <= 0 && result.CacheWriteTokens <= 0) {
		return 0, 0, false
	}
	miss = total - result.CachedTokens
	if miss < 0 {
		miss = 0
	}
	return miss, total, true
}
