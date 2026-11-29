// Package main — shared state struct, tool definitions, and init helpers.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"fuckyourcli/config"
	"fuckyourcli/lsp"
	"fuckyourcli/mcp"
	"fuckyourcli/modes"
	"fuckyourcli/store"
	"fuckyourcli/tools"
	"fuckyourcli/types"
	"os"
	"path/filepath"
	"strings"
)

var version string

// ChatSession holds all mutable session state.
// This is the single object that will become Bubble Tea's Model.
type ChatSession struct {
	MCPManager   *mcp.MCPManager
	GlobalIgnore *tools.IgnoreManager
	Version      string
	Commit       string

	ChatHistory []types.Message
	CurrentMode *modes.Mode
	// retryRequest is a runtime-only checkpoint at a failed sampling boundary.
	retryRequest *retryRequest
	// turnModeOverride holds a one-shot prefix mode (e.g. "/debug ...") for the
	// duration of a single turn. It is cleared once the turn ends, so the tool
	// policy of a one-shot mode never leaks into the following turns.
	turnModeOverride *modes.Mode
	// persistentModeInjected is the name of the persistent /mode whose
	// instructions have already been appended to the chat history. It is
	// cleared when the persistent mode is (re)selected, so the (potentially
	// large) instructions block is injected once instead of on every turn —
	// re-injecting it each turn inflated the context for no benefit. The mode's
	// tool policy keeps applying regardless (see getToolsForAI).
	persistentModeInjected string
	RestrictedRoot         string
	// ExtraRoots are the additional directories the user allowed with /cd. They
	// are reachable only through absolute paths, and they live for the session
	// unless the set was saved in config.json.
	ExtraRoots []string
	// ws caches the resolved workspace of RestrictedRoot+ExtraRoots. It is
	// maintained by setExtraRoots/initRestrictedRoot; every tool call and the
	// system prompt read it through workspace().
	ws tools.Workspace
	// ProjectContext is the rendered <project_context> block (the AGENTS.md
	// instruction chain) injected into the system prompt. Empty when there is
	// no instruction file or the feature is disabled.
	ProjectContext string

	// lastProviderTokens is the provider's own measurement of the context the
	// last request carried (total prompt tokens, cached part included) and
	// lastProviderMessages is the history length it covered. The compaction
	// trigger trusts it when it is plausible next to the local estimate and
	// falls back to the estimate otherwise (see contextTokens in tokens.go).
	lastProviderTokens   int
	lastProviderMessages int

	// Auto-compaction runtime guard state (not persisted). lastAutoCompactSize
	// is the context size right after the last auto-compaction, in the unit the
	// trigger used (see rescaleContextTokens);
	// autoCompactSuppressed latches on failures or insufficient headroom, so
	// automatic checks do not retry at every tool-batch boundary.
	lastAutoCompactSize   int
	autoCompactSuppressed bool

	IsGenerating       atomic.Int32
	GenerationCancel   context.CancelFunc
	GenerationCancelMu sync.Mutex
	// interruptRequested latches a ctrl+c that arrived before the turn had a
	// cancel func (ProcessInput is still preparing it: the anchor/journal
	// snapshot, the project context, the prompt files), so the turn's context is
	// created already cancelled instead of the interrupt being swallowed. It is
	// scoped to one submit: the chat clears it when a prompt is submitted, and
	// newGenerationContext consumes it, so a latch no turn consumed can never
	// abort the next one. Guarded by GenerationCancelMu.
	interruptRequested bool

	SubagentToolsSessionEnabled *bool
	WebSearchSessionOverride    *bool
	// WebSearchAutoDisabled retains the runtime availability hook; HTTP-backed
	// web_search no longer depends on the presence of a browser.
	WebSearchAutoDisabled atomic.Bool
	LSPToolsAutoDisabled  atomic.Bool
	// GitToolsAutoDisabled hides every git tool at runtime when the git binary
	// is not usable at all (mirrors LSP).
	GitToolsAutoDisabled atomic.Bool
	// gitInRepo caches whether the workspace is inside a repository, so the
	// per-tool visibility can keep git_init/git_clone available for bootstrapping.
	gitInRepo atomic.Bool
	Sink      types.OutputSink
	// liveCommandSink redirects a slash command's output while the model is
	// generating (see runLiveCommand): the transcript belongs to the turn in
	// flight, so the command's text is captured and shown as a transient notice
	// instead of being committed to it. It is written and read only by the
	// goroutine running that command, serialized by liveCommandMu; the
	// streaming loop keeps writing to Sink, so it never sees this field.
	liveCommandSink types.OutputSink
	liveCommandMu   sync.Mutex
	// RunCtx is the context of the active run. The AG-UI server sets it so that
	// tool interactions (level-1 human-in-the-loop) can reach the run's own SSE
	// stream and be canceled when the client disconnects. nil in the TUI.
	RunCtx context.Context
	// cfgOverride is the configuration this session samples with, when it is not
	// the process-wide one: the AG-UI backend sets it per run from the client's
	// forwardedProps, so two threads can run different models at the same time.
	// It is runtime-only and never written back.
	cfgOverride *config.Config
	// turnCtx is the context of the turn currently in flight (the provider call
	// plus the tools it runs). It is derived from RunCtx by newGenerationContext
	// and cleared by finishGeneration; runContext prefers it, so cancelling the
	// turn (ctrl+c in the TUI, client disconnect in the server) also aborts a
	// tool that is running. Guarded by GenerationCancelMu.
	turnCtx context.Context

	AvailableTools []types.Tool
	// Headless marks a session running behind the AG-UI server: tools that
	// require a real TTY (questionary) are hidden from the model.
	Headless bool

	// Session persistence metadata, managed by sessionstore.go. They identify
	// the on-disk chat session this process is reading from / writing to.
	SessionID        string
	SessionCreatedAt time.Time
	SessionTitle     string

	// turnStarted reports whether the last ProcessInput opened a real turn (a
	// prompt, not a slash command). The chat uses it to close the transcript's
	// turn boundary only when there is a turn to close.
	turnStarted bool
	// anchorTurns holds the anchor cache as it was at the start of each turn:
	// index i is the state /undo must restore to rewind to turn i. Runtime only —
	// after a restart the cache is empty anyway, so there is nothing to restore.
	anchorTurns []*tools.AnchorSnapshot
	// journal records the workspace before and after every turn, so /undo can put
	// the files back (nil when snapshots are unavailable).
	journal *undoJournal
}

// runContext returns the context of the active turn or run. A turn in flight
// (see turnCtx) wins: it is a child of RunCtx and is cancelled by ctrl+c / turn
// abort, so tools parented to it stop with the turn. Without a turn it falls
// back to the run (AG-UI) or to a background context for the interactive CLI.
func (s *ChatSession) runContext() context.Context {
	if s == nil {
		return context.Background()
	}
	s.GenerationCancelMu.Lock()
	ctx := s.turnCtx
	s.GenerationCancelMu.Unlock()
	if ctx != nil {
		return ctx
	}
	if s.RunCtx != nil {
		return s.RunCtx
	}
	return context.Background()
}

// commandSink is where a slash command writes. While a live command runs (a
// display/behaviour command a generation does not block, see runLiveCommand)
// the session sink belongs to the model, so the command writes into the
// capture that the chat turns into a transient notice.
func (s *ChatSession) commandSink() types.OutputSink {
	if s.liveCommandSink != nil {
		return s.liveCommandSink
	}
	return chatSink(s)
}

func loadUserPreferences() string {
	path := filepath.Join(store.ConfigDir(), "PREFERENCES.txt")

	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(data))
}

func (s *ChatSession) initRestrictedRoot() {
	var err error
	s.RestrictedRoot, err = os.Getwd()
	if err != nil {
		s.RestrictedRoot = "."
	}
	// One spelling for the whole session: the prompt, the ignore manager, the undo
	// journal and the session store all compare roots by string. cwd is usually
	// canonical already, but Windows may hand back an 8.3 name (RUNNER~1) that
	// store.ResolvePath would expand later, leaving two spellings in flight.
	s.RestrictedRoot = config.ResolveDir(s.RestrictedRoot)
	s.ws = tools.NewWorkspace(s.RestrictedRoot, s.ExtraRoots)
}

// workspace is the set of directories tools may touch: the restricted root plus
// the ones /cd allowed.
func (s *ChatSession) workspace() tools.Workspace {
	if s == nil {
		return tools.Workspace{}
	}
	if s.ws.Primary == "" {
		s.ws = tools.NewWorkspace(s.RestrictedRoot, s.ExtraRoots)
	}
	return s.ws
}

// workspaceRoots lists every allowed root, primary first.
func (s *ChatSession) workspaceRoots() []string {
	if s == nil {
		return nil
	}
	return s.workspace().Roots()
}

// setRoots installs the root set without rebuilding anything derived from it.
// It is what startup uses: the ignore rules, the project context and the system
// prompt are built a few lines later by the normal initialisation, which already
// runs behind the startup spinner.
func (s *ChatSession) setRoots(roots []string) {
	// config.NormalizeRoots is the single normalisation rule: absolute,
	// symlink-resolved, no duplicate and no root nested in another.
	normalized := config.NormalizeRoots(s.RestrictedRoot, roots)
	if len(normalized) > 0 {
		normalized = normalized[1:] // the primary root is not an "extra"
	}
	s.ExtraRoots = normalized
	s.ws = tools.NewWorkspace(s.RestrictedRoot, s.ExtraRoots)
}

// setExtraRoots replaces the additional roots and rebuilds everything derived
// from the root set: ignore rules, the AGENTS.md chain, the undo journal's
// baseline (so a newly allowed root has pre-images from this moment), the
// LSP/git availability layer and the system prompt.
func (s *ChatSession) setExtraRoots(roots []string) {
	s.setRoots(roots)

	s.GlobalIgnore = tools.LoadWorkspaceIgnore(s.workspaceRoots())
	if s.journal != nil {
		s.journal.SetRoots(s.workspaceRoots(), s.GlobalIgnore)
		s.journal.Sync(s.RestrictedRoot, s.GlobalIgnore)
	}
	s.reloadProjectContext()
	s.refreshLSPToolAvailability()
	s.refreshGitToolAvailability()
	// Before the first system prompt exists there is nothing to update: startup
	// builds it from the final root set a moment later.
	if hasSystemPrompt(s.ChatHistory) {
		updateSystemPrompt(s)
	}
}

func computeShortSHA() string {
	hash, err := computeBinarySHA()
	if err != nil {
		return "unknown"
	}
	return hash[:16]
}

func computeBinarySHA() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate executable: %w", err)
	}
	return computeFileSHA(exe)
}

func computeFileSHA(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open binary: %w", err)
	}
	defer file.Close()

	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", fmt.Errorf("read binary: %w", err)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// defaultDisabledTools lists tools that start disabled when there is no saved state.
var defaultDisabledTools = map[string]bool{
	"spawn_subagents": true,
	"computer":        true,
	"read_media":      true,
}

func defaultToolEnabled(name string) bool {
	if defaultDisabledTools[name] {
		return false
	}
	// Git tools: only the read-only ones are enabled by default. The
	// authoritative lists live in config/git.go.
	if config.IsGitTool(name) {
		return config.GitToolEnabledByDefault(name)
	}
	return true
}

func (s *ChatSession) isToolEnabled(name string) bool {
	if name == "spawn_subagents" && s.SubagentToolsSessionEnabled != nil {
		return *s.SubagentToolsSessionEnabled
	}
	states := config.GetToolStates()
	if enabled, ok := states[name]; ok {
		return enabled
	}
	return defaultToolEnabled(name)
}

func (s *ChatSession) setToolEnabled(name string, enabled bool) {
	if name == "spawn_subagents" {
		s.SubagentToolsSessionEnabled = &enabled
	} else if name == "web_search" {
		s.WebSearchSessionOverride = &enabled
	}
}

var lspToolNames = map[string]bool{
	"lsp_active_servers":    true,
	"lsp_hover":             true,
	"lsp_definition":        true,
	"lsp_references":        true,
	"lsp_diagnostics":       true,
	"lsp_workspace_symbols": true,
}

func isLSPTool(name string) bool {
	return lspToolNames[name]
}

func allLSPToolsUserDisabled() bool {
	states := config.GetToolStates()
	for name := range lspToolNames {
		if enabled, ok := states[name]; !ok || enabled {
			return false
		}
	}
	return true
}

func (s *ChatSession) relevantLSPServersAvailable() bool {
	ignored := func(absPath string) bool {
		return s.GlobalIgnore != nil && s.GlobalIgnore.IsIgnored(absPath, s.RestrictedRoot)
	}
	discovered := lsp.Discover(tools.LSPOptions())
	// Every allowed root counts: an extra root with a supported language makes
	// the LSP tools worth exposing even when the primary root has none.
	for _, root := range s.workspaceRoots() {
		presentExts := lsp.ScanExtensions(root, ignored)
		if len(lsp.FilterRelevant(discovered, presentExts)) > 0 {
			return true
		}
	}
	return false
}

func (s *ChatSession) refreshLSPToolAvailability() bool {
	old := s.LSPToolsAutoDisabled.Load()
	if allLSPToolsUserDisabled() {
		s.LSPToolsAutoDisabled.Store(false)
		return old != false
	}
	s.LSPToolsAutoDisabled.Store(!s.relevantLSPServersAvailable())
	return old != s.LSPToolsAutoDisabled.Load()
}

// refreshWebSearchAvailability reports runtime policy changes. HTTP-backed
// search stays available without a browser; user tool settings remain separate.
func (s *ChatSession) refreshWebSearchAvailability() bool {
	old := s.WebSearchAutoDisabled.Load()
	s.WebSearchAutoDisabled.Store(tools.WebSearchBlockReason() != "")
	return old != s.WebSearchAutoDisabled.Load()
}

// allGitToolsUserDisabled reports whether every git tool has been explicitly
// disabled in the tool settings (in which case the runtime layer stays out of
// the way).
func allGitToolsUserDisabled() bool {
	states := config.GetToolStates()
	for _, name := range config.GitToolNames() {
		if enabled, ok := states[name]; !ok || enabled {
			return false
		}
	}
	return true
}

// refreshGitToolAvailability re-detects git and the repository and reports
// whether anything changed (callers then rebuild the system prompt). It mirrors
// refreshLSPToolAvailability:
//
//   - every git tool hidden by the user → nothing to do;
//   - git missing → all git tools are hidden;
//   - no repository → only the bootstrap tools (git_init, git_clone) stay
//     visible, so the model can still create a repository.
func (s *ChatSession) refreshGitToolAvailability() bool {
	oldDisabled := s.GitToolsAutoDisabled.Load()
	oldInRepo := s.gitInRepo.Load()

	available := tools.GitAvailable()
	inRepo := false
	if available {
		// A repository in any allowed root is enough: the git tools answer for
		// the whole workspace, not just the primary root.
		for _, root := range s.workspaceRoots() {
			if _, ok := tools.RefreshGitRepoRoot(root); ok {
				inRepo = true
				break
			}
		}
	}
	if allGitToolsUserDisabled() {
		s.GitToolsAutoDisabled.Store(false)
	} else {
		s.GitToolsAutoDisabled.Store(!available)
	}
	s.gitInRepo.Store(inRepo)

	return oldDisabled != s.GitToolsAutoDisabled.Load() || oldInRepo != inRepo
}

// gitToolHidden reports whether a single git tool is currently hidden from the
// model (used by getToolsForAI).
func (s *ChatSession) gitToolHidden(name string) bool {
	if s.GitToolsAutoDisabled.Load() {
		return true
	}
	if s.gitInRepo.Load() {
		return false
	}
	return !tools.GitToolUsableOutsideRepo(name)
}

// activeGitTools returns the git tool names currently exposed to the model
// (enabled by the user and not hidden by the runtime layer), in registry order.
func (s *ChatSession) activeGitTools() []string {
	var out []string
	for _, name := range config.GitToolNames() {
		if s.toolVisible(name) && !s.gitToolHidden(name) {
			out = append(out, name)
		}
	}
	return out
}

// gitToolsVisible reports whether any git tool is currently exposed to the model.
func (s *ChatSession) gitToolsVisible() bool {
	return len(s.activeGitTools()) > 0
}

// activeMode returns the mode whose tool policy applies to the current turn: a
// one-shot prefix mode wins over the persistent /mode selection. nil means
// plain chat (no mode policy).
func (s *ChatSession) activeMode() *modes.Mode {
	if s.turnModeOverride != nil {
		return s.turnModeOverride
	}
	return s.CurrentMode
}

// claimModeInstructions reports whether the mode's instructions must be
// appended to the chat history for this turn and, for a persistent mode,
// records the injection so it happens only once. A one-shot prefix mode injects
// on every turn it is used; a persistent /mode injects on its first turn only
// (the flag is reset whenever the persistent mode is (re)selected). Providers
// that carry the mode in a system instruction bypass this entirely.
func (s *ChatSession) claimModeInstructions(m *modes.Mode, oneShot bool) bool {
	if oneShot {
		return true
	}
	if s.persistentModeInjected == m.Name {
		return false
	}
	s.persistentModeInjected = m.Name
	return true
}

// toolVisible reports whether the named tool is exposed to the model: it must
// be enabled by the user AND allowed by the active mode. Modes only ever narrow
// the set, so a tool the user disabled is never re-enabled by a mode.
func (s *ChatSession) toolVisible(name string) bool {
	if !s.isToolEnabled(name) {
		return false
	}
	return s.activeMode().ExposesTool(name)
}

func (s *ChatSession) webSearchEnabled() bool {
	// A missing browser disables web_search regardless of the user preference:
	// the tool could not run anyway (see refreshWebSearchAvailability).
	if s.WebSearchAutoDisabled.Load() {
		return false
	}
	if s.WebSearchSessionOverride != nil {
		return *s.WebSearchSessionOverride
	}
	return s.isToolEnabled("web_search")
}

func (s *ChatSession) subagentsEnabled() bool {
	return s.isToolEnabled("spawn_subagents")
}

func (s *ChatSession) allToolNames() []string {
	names := make([]string, 0, len(s.AvailableTools))
	seen := map[string]bool{}
	for _, t := range s.AvailableTools {
		name := t.Function.Name
		if !seen[name] {
			names = append(names, name)
			seen[name] = true
		}
	}
	return names
}

// getToolsForAI returns the list of tools visible to the AI provider: disabled
// tools are filtered out, then the active mode narrows the set further.
func (s *ChatSession) getToolsForAI() []types.Tool {
	mcpAvailable := s.MCPManager != nil && s.MCPManager.HasSessions()
	// The static descriptions advertise the anchored workflow; when it is not
	// exposed, they must not name tools the model cannot call.
	anchorsVisible := s.toolVisible("get_anchors") && s.toolVisible("replace_anchors")
	strReplaceVisible := s.toolVisible("str_replace")
	filtered := make([]types.Tool, 0, len(s.AvailableTools))
	for _, t := range s.AvailableTools {
		name := t.Function.Name
		if !s.isToolEnabled(name) {
			continue
		}
		// web_search needs a real browser: hide it entirely while none is available.
		if name == "web_search" && s.WebSearchAutoDisabled.Load() {
			continue
		}
		if isLSPTool(name) && s.LSPToolsAutoDisabled.Load() {
			continue
		}
		// Headless server sessions never expose tools that need interactive
		// input from a terminal.
		if s.Headless && name == "questionary" {
			continue
		}
		// Git tools are hidden while git is missing, and only the bootstrap
		// tools (git_init, git_clone) stay visible outside a repository.
		if tools.IsGitTool(name) && s.gitToolHidden(name) {
			continue
		}
		// Computer use requires a provider that can ingest images inside tool
		// results: hide the tool entirely when the active provider cannot.
		if tools.IsComputerTool(name) && tools.ComputerUseBlockReason() != "" {
			continue
		}

		// read_media returns images too: same provider constraint as computer use.
		if tools.IsMediaTool(name) && tools.ToolImageBlockReason() != "" {
			continue
		}
		if !mcpAvailable && (name == "list_mcp_resources" || name == "read_mcp_resource" || name == "list_mcp_resource_templates") {
			continue
		}
		t = withSubagentProfiles(t)
		t.Function.Description = tools.AdjustToolDescription(name, t.Function.Description, anchorsVisible, strReplaceVisible)
		filtered = append(filtered, t)
	}
	return s.activeMode().FilterTools(filtered)
}

var availableTools = []types.Tool{
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "web_search",
			Description: "Multi-purpose tool: 1. If input is a search query, returns search results and links. 2. If input is a full URL (http/https), it crawls and returns the page text and all links found on that page. Long pages are truncated and returned one window at a time: the JSON result carries `page`, `pages`, `total_chars`, `truncated` and `next_page`, and you read the remaining parts by calling the tool again with an incremented `page` (sliding window). Use this to dive deep into web search.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"input":       {Type: "string", Description: "URL or search query string"},
					"engine":      {Type: "string", Description: "Search engine (default startpage, falls back to duckduckgo/brave on errors, blocks or empty results)."},
					"page":        {Type: "number", Description: "1-based document window, not the search-engine page. Use next_page to continue reading."},
					"search_page": {Type: "number", Description: "Search-engine result page, 1-10 (default 1); independent of document windows."},
					"region":      {Type: "string", Description: "Optional search region, e.g. it or it-it; best-effort support depends on the engine."},
					"language":    {Type: "string", Description: "Optional language tag, e.g. it or it-IT; defaults to the system/browser locale."},
					"max_chars":   {Type: "number", Description: "Maximum characters per document window (default 24000, clamped 2000-200000)."},
					"find":        {Type: "string", Description: "Case-insensitive search in the whole cached document. Returns matching pages and snippets without content; set page to read a match."},
				},
				Required: []string{"input"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "context_snapshot",
			Description: "Get a one-shot high-level overview of the entire codebase. Returns files, functions, methods, types, variables and constants. Call this tool first if you need to understand project structure before using grep or read or ls. This tool provides only a high-level overview. After using this tool, inspect relevant files with read when deeper understanding is needed. Do not assume behavior or logic without reading the relevant files.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"path": {
						Type:        "string",
						Description: "Root path to analyze (default: current directory)",
					},
				},
				Required: []string{},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "ls",
			Description: "List directory (non recursive)",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"path": {Type: "string", Description: "Path to list (defaults to '.' if omitted)"},
				},
				Required: []string{},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "grep",
			Description: "Fast, sandboxed, parallel recursive grep. Uses ripgrep-like engine with automatic .gitignore/.fycignore support and os.Root sandboxing. Returns matching lines with line numbers.\nThe output is capped (default 200 matches, 64 KiB): when a cut happens the first line states how many matches exist in total. Refine pattern/include_glob rather than raising head_limit.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"pattern":          {Type: "string", Description: "Regex or string to search"},
					"path":             {Type: "string", Description: "File or directory to search in (defaults to '.' if omitted)"},
					"case_insensitive": {Type: "boolean", Description: "If true, makes the search case-insensitive (default: false)"},
					"include_glob":     {Type: "string", Description: "Glob pattern to filter files (e.g. '*.go'). Only files matching this glob are searched."},
					"exclude_glob":     {Type: "string", Description: "Glob pattern to exclude files (matched against the path and the file name, e.g. '*_test.go'). Files matching this glob are skipped."},
					"include_binary":   {Type: "boolean", Description: "If true, also search binary files (default: false). By default files containing NUL bytes are skipped, like ripgrep."},
					"max_file_size":    {Type: "number", Description: "Skip files larger than this many bytes (0 = no limit)"},
					"workers":          {Type: "number", Description: "Number of parallel file workers (0 = auto = NumCPU)"},
					"head_limit":       {Type: "number", Description: "Maximum matches to return (default 200, hard max 1000)"},
				},
				Required: []string{"pattern"},
			},
		},
	},
	//deprecated tool
	/*{
	Type: "function",
	Function: types.ToolFunction{
		Name:        "update_file",
		Description: "Apply a unified diff to a file. The diff must be in standard unified diff format (e.g., @@ -1,5 +1,6 @@ lines with context, -removed, +added lines). Line numbers are search hints; the tool also tries nearby positions (within 10 lines) if the exact position fails. Context lines (space-prefixed) and deletions must match the file content exactly. If a hunk fails, the error specifies the exact line and expected content. Supports multiple hunks; failing hunks are reported individually while successful ones are still applied. Use 'read' first to read current content.",
		Parameters: types.ToolParameters{
			Type: "object",
			Properties: map[string]types.ToolProperty{
				"path": {Type: "string", Description: "Path to the file"},
				"diff": {Type: "string", Description: "Unified diff to apply (e.g., @@ -1,5 +1,6 @@\\n context\\n-old line\\n+new line\\n context)"},
			},
			Required: []string{"path", "diff"},
		},
	},
	},*/
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "read",
			Description: "Read-only file view. Do NOT use if you intend to edit — use get_anchors instead. The answer is windowed: at most 2000 lines / 100 KB per call, and a cut is announced on the first line with the total line count. Continue with offset (1-based first line) and limit (max lines).",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"path":   {Type: "string"},
					"offset": {Type: "number", Description: "1-based first line to return (default 1)"},
					"limit":  {Type: "number", Description: "Maximum lines to return (default and cap: 2000)"},
				},
				Required: []string{"path"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "read_media",
			Description: "Read an image file from the workspace (PNG, JPEG, GIF) and attach it to the result so you can see it. Use it to inspect screenshots, mockups, diagrams or UI states. For text, source or config files use read instead.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"path": {Type: "string", Description: "Path to the image file"},
				},
				Required: []string{"path"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "get_anchors",
			Description: "Required first step before any edit. Reads a file and returns each line as 'anchor§content', e.g. 'k7fwd§package main': the anchor is a short opaque token and § only separates it from the line. Copy the whole anchor exactly as printed; never retype or shorten it. Unchanged lines keep their anchor across get_anchors calls and successful edits. If the file is changed outside your edits, replace_anchors refuses (without writing) a patch that targets a changed line and tells you what the line was ('expected …') and what it is now ('but got …', with its new anchor); patches on untouched lines keep working. /clear invalidates all cached anchors. Always call this before replace_anchors.\nThe whole file is always cached, but the answer is windowed (at most 2000 lines / 100 KB, announced on the first line): use offset/limit to read the rest, the anchors already returned stay valid.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"path":   {Type: "string"},
					"offset": {Type: "number", Description: "1-based first line to return (default 1)"},
					"limit":  {Type: "number", Description: "Maximum lines to return (default and cap: 2000)"},
				},
				Required: []string{"path"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name: "replace_anchors",
			Description: `Edit an existing file. CRITICAL: after calling this, the anchors of modified lines are GONE — use only the new anchors returned in 'new anchors: ...'. Always call get_anchors first. start_anchor and end_anchor are the whole anchor (the part before §), e.g. k7fwd. The replacement is plain source code only: never copy 'anchor§' prefixes into it. Returns newly inserted lines with fresh anchors.
If a line you target changed on disk, or lines next to it did, the patch fails without writing and the error shows the current lines with their new anchors: reconsider the patch and retry (re-read with get_anchors if the file changed a lot). Never bypass a conflict with write or sh.
Patterns:
Replace single line: start_anchor=end_anchor=same_line, replacement=new_content
Delete range: start_anchor=first, end_anchor=last, replacement="" (one call)
Insert after line: both anchors=that line, include original content in replacement before new content

Never loop calling replace_anchors on the same line — write the final content in one shot.`,
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"path":         {Type: "string"},
					"start_anchor": {Type: "string", Description: "Anchor of the FIRST line to replace (inclusive): the whole part before §, e.g. k7fwd."},
					"end_anchor":   {Type: "string", Description: "Anchor of the LAST line to replace (inclusive): the whole part before §, e.g. k7fwd."},
					"replacement":  {Type: "string", Description: "Plain source code only. These lines replace start_anchor through end_anchor entirely. Never include anchor§ prefixes. Empty string deletes the range; a lone newline is one blank line."},
				},
				Required: []string{"path", "start_anchor", "end_anchor"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "str_replace",
			Description: "Edit an existing file by replacing an exact string. old_string must match the file byte for byte, including whitespace and indentation, and must be unique unless replace_all is true. Use it when you know the exact text to change; prefer get_anchors + replace_anchors when you already have anchors. Returns the changed lines with fresh anchors when the file was loaded with get_anchors.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"path":        {Type: "string"},
					"old_string":  {Type: "string", Description: "Exact text to replace, copied from the file including whitespace and indentation. Must be unique unless replace_all is true."},
					"new_string":  {Type: "string", Description: "Replacement text. Empty string deletes old_string."},
					"replace_all": {Type: "boolean", Description: "Replace every occurrence of old_string (default false: a non-unique match is refused)."},
				},
				Required: []string{"path", "old_string", "new_string"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "write",
			Description: "New files only. Never use on existing files — use get_anchors + replace_anchors to edit. Overwrites without warning.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"path":    {Type: "string"},
					"content": {Type: "string"},
				},
				Required: []string{"path", "content"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "delete",
			Description: "Permanently delete a file or directory (recursive). Cannot be undone. Always confirm the path with ls or read before calling.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"path": {Type: "string"},
				},
				Required: []string{"path"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "make_dir",
			Description: "Create a directory and all necessary parent directories (equivalent to 'mkdir -p'). Does not fail if the directory already exists.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"path": {Type: "string"},
				},
				Required: []string{"path"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "sh",
			Description: "Execute a shell command in a tmpfs sandbox. System packages cannot be installed. Use for build, test, lint, or run commands. One-shot commands return as soon as they finish, with output and exit status (default timeout 120 seconds, extendable to 300). For long-running processes (like web servers), set 'persistence': true to keep the process alive after the tool returns. Use 'kill' to terminate persistent processes.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"command":         {Type: "string"},
					"persistence":     {Type: "boolean", Description: "Default false: waits for completion and never returns a background PID. If true, a command still running after 10 seconds is registered and kept alive: read its log with sniff(pid), stop it with kill(pid). A command that exits earlier returns immediately."},
					"timeout_seconds": {Type: "integer", Description: "One-shot timeout in seconds (default 120, range 1-300). On timeout the command is terminated and its collected output returned. Ignored when persistence is true."},
				},
				Required: []string{"command"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "kill",
			Description: "Stop a persistent process started with 'sh' and persistence:true, by passing its PID.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"pid": {Type: "number", Description: "The PID of the process to stop"},
				},
				Required: []string{"pid"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "sniff",
			Description: "Read the recent output (log tail) of a persistent process started with 'sh' and persistence:true. It never returns the whole log: by default it returns the last 50 lines, hard-capped at 16 KiB. Use last_n (max 500) to widen the tail window, max_bytes (1024-65536) for the byte ceiling, and pattern (regex) to keep only matching lines (prefixed with their line number) from a huge log. The process keeps running; sniff is read-only.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"pid":       {Type: "number", Description: "PID returned when the persistent process was started"},
					"last_n":    {Type: "number", Description: "Number of trailing lines to return (default 50, max 500)"},
					"max_bytes": {Type: "number", Description: "Hard byte ceiling for the returned text (default 16384, range 1024-65536)"},
					"pattern":   {Type: "string", Description: "Optional regex: only matching lines are kept (each prefixed with its line number inside the buffered window), then the tail is taken"},
				},
				Required: []string{"pid"},
			},
		},
	},

	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "list_mcp_resources",
			Description: "List all available static resources from connected MCP servers. Resources are read-only data sources like documentation or logs.",
			Parameters: types.ToolParameters{
				Type:       "object",
				Properties: map[string]types.ToolProperty{},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "list_mcp_resource_templates",
			Description: "List all available resource templates from connected MCP servers. Templates allow accessing dynamic data by filling variables in a URI (e.g., mcp://github/{owner}/{repo}/issue/{number}).",
			Parameters: types.ToolParameters{
				Type:       "object",
				Properties: map[string]types.ToolProperty{},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "read_mcp_resource",
			Description: "Read the content of a specific MCP resource using its URI. Use list_mcp_resources or list_mcp_resource_templates to find available resources.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"server": {Type: "string", Description: "The name of the MCP server providing the resource"},
					"uri":    {Type: "string", Description: "The URI of the resource to read"},
				},
				Required: []string{"server", "uri"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "skills_discovery",
			Description: "List all specialized skills available to the AI. Skills provide domain-specific knowledge or workflows stored in SKILL.md files. Call this to see what extra powers you have in this project.",
			Parameters: types.ToolParameters{
				Type:       "object",
				Properties: map[string]types.ToolProperty{},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "read_skill",
			Description: "Read the full content and instructions of a specific skill. By default reads SKILL.md. Use the optional 'file' parameter to read other files within the skill directory (e.g., 'agents/grader.md', 'references/schemas.md'). Use this after skills_discovery to understand how to perform a specialized task.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"name": {Type: "string", Description: "The name of the skill to read"},
					"file": {Type: "string", Description: "Optional: file path relative to the skill directory (default: 'SKILL.md'). E.g.,'references/schemas.md'.Path relative to the skill directory (default: 'SKILL.md'). Read any file referenced in SKILL.md using this parameter"},
				},
				Required: []string{"name"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "read_user_preferences",
			Description: "Read global user preferences. Use this when you need to update the user preferences.",
			Parameters: types.ToolParameters{
				Type:       "object",
				Properties: map[string]types.ToolProperty{},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "update_user_preferences",
			Description: "Update global user preferences. If preferences file does NOT exist yet, pass old_str=\"\" and new_str will become the initial content (the file will be created). If preferences already exist, pass old_str matching the content to replace and new_str as the replacement.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"old_str": {
						Type:        "string",
						Description: "Exact string to replace in preferences file. If preferences file does NOT exist yet, pass an empty string \"\" (it will be ignored and new_str becomes the initial content). If preferences already exist, this is required and must match existing content exactly.",
					},
					"new_str": {
						Type:        "string",
						Description: "New string that will replace old_str or become the initial content if file does not exist.",
					},
				},
				Required: []string{"new_str"},
			},
		}},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "questionary",
			Description: "Ask the user up to 10 questions in a single round. Each question independently supports multiple-choice (provide options array) or free-text input (set allow_input=true, omit options). You can mix both types in the same call. Returns a JSON array of answers.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"questions": {
						Type:        "array",
						Description: "Array of question objects. Each object supports multiple-choice or free-text input.",
						Items: &types.ToolProperty{
							Type:        "object",
							Description: "A question object",
							Properties: map[string]types.ToolProperty{
								"question":    {Type: "string", Description: "The question text to display to the user"},
								"options":     {Type: "array", Description: "Multiple choice options (strings)", Items: &types.ToolProperty{Type: "string"}},
								"allow_input": {Type: "boolean", Description: "If true, allows free-text input. If false, restricts to options only"},
							},
						},
					},
				},
				Required: []string{"questions"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "copy",
			Description: "Copy a file or directory from source to destination within the project. Supports recursive directory copy. Checks ignore rules.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"source":      {Type: "string", Description: "Source path to copy from"},
					"destination": {Type: "string", Description: "Destination path to copy to"},
				},
				Required: []string{"source", "destination"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "rename",
			Description: "Rename a file or directory. The new_name is just the basename — the item stays in the same parent directory.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"path":     {Type: "string", Description: "Current path of the file or directory to rename"},
					"new_name": {Type: "string", Description: "New name (basename only, same parent directory)"},
				},
				Required: []string{"path", "new_name"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "move",
			Description: "Move a file or directory from source to destination. Works across directories within the project.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"source":      {Type: "string", Description: "Source path to move from"},
					"destination": {Type: "string", Description: "Destination path to move to"},
				},
				Required: []string{"source", "destination"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "lsp_active_servers",
			Description: "Lazily start relevant language servers for the workspace and list active LSP servers.",
			Parameters:  types.ToolParameters{Type: "object", Properties: map[string]types.ToolProperty{}},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "lsp_hover",
			Description: "Return LSP hover documentation/type info for a symbol position. Lines and characters are 0-based.",
			Parameters: types.ToolParameters{Type: "object", Properties: map[string]types.ToolProperty{
				"file":      {Type: "string", Description: "Source file path"},
				"line":      {Type: "number", Description: "0-based line"},
				"character": {Type: "number", Description: "0-based character"},
			}, Required: []string{"file", "line", "character"}},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "lsp_definition",
			Description: "Return LSP definition locations for a symbol position. Lines and characters are 0-based.",
			Parameters: types.ToolParameters{Type: "object", Properties: map[string]types.ToolProperty{
				"file":      {Type: "string", Description: "Source file path"},
				"line":      {Type: "number", Description: "0-based line"},
				"character": {Type: "number", Description: "0-based character"},
			}, Required: []string{"file", "line", "character"}},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "lsp_references",
			Description: "Return LSP references for a symbol position. Lines and characters are 0-based.",
			Parameters: types.ToolParameters{Type: "object", Properties: map[string]types.ToolProperty{
				"file":      {Type: "string", Description: "Source file path"},
				"line":      {Type: "number", Description: "0-based line"},
				"character": {Type: "number", Description: "0-based character"},
			}, Required: []string{"file", "line", "character"}},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "lsp_diagnostics",
			Description: "Return LSP diagnostics for a file.",
			Parameters: types.ToolParameters{Type: "object", Properties: map[string]types.ToolProperty{
				"file": {Type: "string", Description: "Source file path"},
			}, Required: []string{"file"}},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "lsp_workspace_symbols",
			Description: "Search workspace symbols through a named active LSP. Use lsp_active_servers first to get server names.",
			Parameters: types.ToolParameters{Type: "object", Properties: map[string]types.ToolProperty{
				"lsp_name": {Type: "string", Description: "LSP server name from lsp_active_servers"},
				"query":    {Type: "string", Description: "Symbol query"},
			}, Required: []string{"lsp_name", "query"}},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name: "computer",
			Description: `Control the user's real desktop. Actions: "screenshot" (capture the screen — the image is attached to the tool result), "move", "click", "double_click", "right_click", "drag", "scroll" (mouse), "type" (write text), "key" (press a key combo like "ctrl+shift+t", or a lone modifier like "super").
Rules: always take a "screenshot" first; all coordinates (x, y, x2, y2) must be expressed in the LAST screenshot's pixel space — they are mapped to real screen coordinates automatically. After every action, take a new screenshot to verify the result before acting again. Works on the user's actual screen: clicks and keystrokes affect whatever window is focused.`,
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"action":    {Type: "string", Description: "One of: screenshot, move, click, double_click, right_click, drag, scroll, type, key"},
					"x":         {Type: "number", Description: "X coordinate in the last screenshot's space (move/click/drag/scroll)"},
					"y":         {Type: "number", Description: "Y coordinate in the last screenshot's space (move/click/drag/scroll)"},
					"x2":        {Type: "number", Description: "Drag end X coordinate (screenshot space)"},
					"y2":        {Type: "number", Description: "Drag end Y coordinate (screenshot space)"},
					"button":    {Type: "string", Description: "Mouse button: left (default), right, middle"},
					"direction": {Type: "string", Description: "Scroll direction: up, down, left, right"},
					"amount":    {Type: "number", Description: "Scroll amount in wheel steps (default: 3)"},
					"text":      {Type: "string", Description: "Text to type (action='type')"},
					"keys":      {Type: "string", Description: "Key or combo to press (action='key'), e.g. \"enter\", \"ctrl+c\", \"alt+f4\"; a lone modifier like \"super\" taps it alone (separator '+')"},
				},
				Required: []string{"action"},
			},
		},
	},
	{
		Type: "function",
		Function: types.ToolFunction{
			Name:        "spawn_subagents",
			Description: "Spawn one or more sub-agents concurrently. Pass an array with a single element for one sub-agent, or multiple elements for parallel execution. Each sub-agent runs independently and returns an aggregated report.",
			Parameters: types.ToolParameters{
				Type: "object",
				Properties: map[string]types.ToolProperty{
					"agents": {
						Type:        "array",
						Description: "Array of agent config objects. Pass one element for a single agent, multiple for parallel execution.",
						Items: &types.ToolProperty{
							Type:        "object",
							Description: "Configuration for a single sub-agent",
							Properties: map[string]types.ToolProperty{
								"id":             {Type: "string", Description: "Unique identifier for this sub-agent"},
								"subdirectory":   {Type: "string", Description: "Working directory for this agent: relative to the current root, or an absolute path inside any allowed root (/cd). It must exist; the sub-agent is confined to it."},
								"instructions":   {Type: "string", Description: "Task instructions for this agent"},
								"tools":          {Type: "array", Description: "List of tool names this agent can use", Items: &types.ToolProperty{Type: "string"}},
								"max_iterations": {Type: "number", Description: "Max iterations before the agent stops and reports a partial result. Omit to use the configured default (250); there is no upper limit, but the time limit still applies."},
								"profile":        {Type: "string", Description: "Optional name of a configured sub-agent profile (selects the model/provider for this agent). Omit to use the default."},
							},
							Required: []string{"id", "subdirectory", "instructions"},
						},
					},
				},
				Required: []string{"agents"},
			},
		},
	},
	// ── git tools ────────────────────────────────────────────────────────────
	// The read-only ones are enabled by default; every tool that can mutate
	// the repository starts disabled (config/git.go) and each mutating call is
	// additionally gated by a permission prompt. All git tools are hidden when
	// git is unavailable or the workspace is not inside a repository, and they
	// are never exposed to sub-agents (tools/subagents_policy.go).
	gitTool("git_status",
		"Show the repository status (porcelain v2: branch info + per-file XY state). Read-only. With a path, limit the output to a path inside the workspace.",
		map[string]types.ToolProperty{
			"path": {Type: "string", Description: "Optional path (inside the workspace) to limit the status to"},
		}),
	gitTool("git_diff",
		"Show changes as a unified diff. Read-only. Use staged=true for the index vs HEAD, or rev=<rev|range> to diff against a revision (mutually exclusive). Optionally restrict to paths inside the workspace.",
		map[string]types.ToolProperty{
			"path":          {Type: "string", Description: "Single path to diff (inside the workspace)"},
			"paths":         {Type: "array", Description: "List of paths to diff", Items: &types.ToolProperty{Type: "string"}},
			"staged":        {Type: "boolean", Description: "Diff the index (staged changes) instead of the working tree"},
			"rev":           {Type: "string", Description: "Revision or range to diff against, e.g. HEAD~2 or main..HEAD"},
			"stat_only":     {Type: "boolean", Description: "Return only the diffstat"},
			"name_only":     {Type: "boolean", Description: "Return only the changed file names"},
			"context_lines": {Type: "number", Description: "Number of context lines (-U<n>, default git's 3)"},
		}),
	gitTool("git_log",
		"Show the commit history. Read-only. Filters: author, grep (message), since/until (date expressions).",
		map[string]types.ToolProperty{
			"count":   {Type: "number", Description: "Number of commits (default 20, max 2000)"},
			"oneline": {Type: "boolean", Description: "Compact one-line format (default true)"},
			"stat":    {Type: "boolean", Description: "Include a diffstat per commit"},
			"author":  {Type: "string", Description: "Only commits by this author (name or email pattern)"},
			"grep":    {Type: "string", Description: "Only commits whose message matches this pattern"},
			"since":   {Type: "string", Description: "Only commits after this date, e.g. '2 weeks ago' or 2026-01-01"},
			"until":   {Type: "string", Description: "Only commits before this date"},
			"path":    {Type: "string", Description: "Limit history to a path inside the workspace"},
			"paths":   {Type: "array", Description: "Limit history to these paths", Items: &types.ToolProperty{Type: "string"}},
		}),
	gitTool("git_show",
		"Show a commit, tag or tree object (metadata + patch). Read-only. Defaults to HEAD.",
		map[string]types.ToolProperty{
			"rev":       {Type: "string", Description: "Revision to show (default HEAD)"},
			"stat_only": {Type: "boolean", Description: "Show only the diffstat"},
			"path":      {Type: "string", Description: "Limit the output to a path inside the workspace"},
			"paths":     {Type: "array", Description: "Limit the output to these paths", Items: &types.ToolProperty{Type: "string"}},
		}),
	gitTool("git_blame",
		"Show line-by-line authorship for a file (read-only). Use start/end for a line range and max_lines to cap the output.",
		map[string]types.ToolProperty{
			"path":      {Type: "string", Description: "File path (required, inside the workspace)"},
			"start":     {Type: "number", Description: "First line of the range (1-based)"},
			"end":       {Type: "number", Description: "Last line of the range (1-based, default = start)"},
			"max_lines": {Type: "number", Description: "Maximum number of lines to return (default 200)"},
		}, "path"),
	gitTool("git_ls_files",
		"List files tracked by git (read-only). Flags: cached (default), others (untracked), ignored, modified, deleted.",
		map[string]types.ToolProperty{
			"cached":   {Type: "boolean", Description: "Files in the index (default)"},
			"others":   {Type: "boolean", Description: "Untracked files (uses --exclude-standard)"},
			"ignored":  {Type: "boolean", Description: "Ignored files (uses --exclude-standard)"},
			"modified": {Type: "boolean", Description: "Modified tracked files"},
			"deleted":  {Type: "boolean", Description: "Deleted tracked files"},
			"path":     {Type: "string", Description: "Limit to a path inside the workspace"},
			"paths":    {Type: "array", Description: "Limit to these paths", Items: &types.ToolProperty{Type: "string"}},
		}),
	gitTool("git_config",
		"Read git configuration (read-only). With key, return a single value; otherwise list the scope. Default scope is the repository (local); pass scope=global/effective explicitly to read the user configuration.",
		map[string]types.ToolProperty{
			"key":   {Type: "string", Description: "Configuration key to read, e.g. user.email or branch.main.remote"},
			"scope": {Type: "string", Description: "local (default), global, system, worktree or effective"},
		}),
	gitTool("git_add",
		"Stage changes (git add). Disabled by default and requires the local-write permission. Pass paths, or all=true to stage every change in the repository.",
		map[string]types.ToolProperty{
			"path":  {Type: "string", Description: "File or directory to stage"},
			"paths": {Type: "array", Description: "Files/directories to stage", Items: &types.ToolProperty{Type: "string"}},
			"all":   {Type: "boolean", Description: "Stage all changes (git add --all)"},
		}),
	gitTool("git_commit",
		"Create a commit with the given message (passed on stdin, never through a shell). Disabled by default; the prompt shows the staged diffstat plus an option to review the full staged diff.",
		map[string]types.ToolProperty{
			"message": {Type: "string", Description: "Commit message (required)"},
			"all":     {Type: "boolean", Description: "Also stage modifications of tracked files (git commit --all)"},
			"amend":   {Type: "boolean", Description: "Amend the previous commit instead of creating a new one"},
		}, "message"),
	gitTool("git_switch",
		"Switch to an existing branch, or create it with create=true. Disabled by default (local-write permission required).",
		map[string]types.ToolProperty{
			"branch": {Type: "string", Description: "Branch name (required)"},
			"create": {Type: "boolean", Description: "Create the branch before switching to it"},
		}, "branch"),
	gitTool("git_restore",
		"Restore files: unstage paths (staged=true) or discard working-tree changes. Disabled by default (local-write permission required); it can discard uncommitted work.",
		map[string]types.ToolProperty{
			"path":   {Type: "string", Description: "File or directory to restore"},
			"paths":  {Type: "array", Description: "Files/directories to restore", Items: &types.ToolProperty{Type: "string"}},
			"staged": {Type: "boolean", Description: "Restore the index (unstage) instead of the working tree"},
			"source": {Type: "string", Description: "Revision to restore from (git restore --source)"},
		}),
	gitTool("git_stash",
		"Manage the stash. action=list (read-only) shows the entries; push/pop/apply/drop require the local-write permission. ref must be stash@{n}.",
		map[string]types.ToolProperty{
			"action":  {Type: "string", Description: "list (default), push, pop, apply or drop"},
			"ref":     {Type: "string", Description: "Stash reference, e.g. stash@{2}"},
			"message": {Type: "string", Description: "Message for stash push"},
			"path":    {Type: "string", Description: "Limit stash push to a path"},
			"paths":   {Type: "array", Description: "Limit stash push to these paths", Items: &types.ToolProperty{Type: "string"}},
		}),
	gitTool("git_init",
		"Initialize a git repository in the workspace (or in a subdirectory). Disabled by default (local-write permission required).",
		map[string]types.ToolProperty{
			"path":           {Type: "string", Description: "Directory to initialize (default: the workspace)"},
			"default_branch": {Type: "string", Description: "Initial branch name, e.g. main"},
		}),
	gitTool("git_branch",
		"Manage branches: action=list (read-only), create, rename or delete. Mutating actions require the local-write permission (force delete requires the destructive one).",
		map[string]types.ToolProperty{
			"action":   {Type: "string", Description: "list (default), create, rename or delete"},
			"name":     {Type: "string", Description: "Branch name (create/rename/delete)"},
			"new_name": {Type: "string", Description: "New name (rename)"},
			"rev":      {Type: "string", Description: "Start point for create (default HEAD)"},
			"force":    {Type: "boolean", Description: "Force deletion (-D) of an unmerged branch"},
		}),
	gitTool("git_remote",
		"Manage remotes: action=list (read-only), add, set-url or remove. Mutating actions require the local-write permission.",
		map[string]types.ToolProperty{
			"action": {Type: "string", Description: "list (default), add, set-url or remove"},
			"name":   {Type: "string", Description: "Remote name, e.g. origin"},
			"url":    {Type: "string", Description: "Remote URL (add/set-url)"},
		}),
	gitTool("git_fetch",
		"Fetch refs from a remote (network permission required; disabled by default).",
		map[string]types.ToolProperty{
			"remote": {Type: "string", Description: "Remote name (default: the configured default remote, origin)"},
			"prune":  {Type: "boolean", Description: "Delete remote-tracking refs that no longer exist on the remote"},
		}),
	gitTool("git_pull",
		"Fast-forward the current branch from a remote (git pull --ff-only). Network permission required; disabled by default.",
		map[string]types.ToolProperty{
			"remote": {Type: "string", Description: "Remote name (default: origin)"},
			"branch": {Type: "string", Description: "Branch to pull (default: the upstream of the current branch)"},
		}),
	gitTool("git_push",
		"Push the current branch to a remote (network permission required; disabled by default). plain --force is never available: force_with_lease also requires git.allow_force_push=true in the configuration.",
		map[string]types.ToolProperty{
			"remote":           {Type: "string", Description: "Remote name (default: origin)"},
			"branch":           {Type: "string", Description: "Branch to push (default: the current branch)"},
			"set_upstream":     {Type: "boolean", Description: "Set the upstream branch (-u)"},
			"force_with_lease": {Type: "boolean", Description: "Use --force-with-lease (requires git.allow_force_push)"},
		}),
	gitTool("git_clone",
		"Clone a repository into the workspace (network permission required; disabled by default). The destination must be inside the workspace and must not be a non-empty directory.",
		map[string]types.ToolProperty{
			"url":         {Type: "string", Description: "Repository URL (required)"},
			"destination": {Type: "string", Description: "Destination directory inside the workspace (default: the workspace itself)"},
		}, "url"),
	gitTool("git_reset",
		"Reset the current branch (soft/mixed/hard). Destructive permission required; disabled by default. mode=hard additionally requires a typed confirmation because it discards working-tree changes.",
		map[string]types.ToolProperty{
			"mode":  {Type: "string", Description: "soft, mixed (default) or hard"},
			"rev":   {Type: "string", Description: "Revision to reset to (default HEAD)"},
			"path":  {Type: "string", Description: "Path to reset (only with mode=mixed)"},
			"paths": {Type: "array", Description: "Paths to reset (only with mode=mixed)", Items: &types.ToolProperty{Type: "string"}},
		}),
	gitTool("git_merge",
		"Merge a branch into the current branch, or abort an in-progress merge (abort=true). Destructive permission required; disabled by default.",
		map[string]types.ToolProperty{
			"branch": {Type: "string", Description: "Branch to merge"},
			"abort":  {Type: "boolean", Description: "Abort the in-progress merge"},
		}),
	gitTool("git_rebase",
		"Rebase the current branch onto upstream, or --continue/--abort an in-progress rebase. Interactive rebase is never offered. Destructive permission required; disabled by default.",
		map[string]types.ToolProperty{
			"upstream": {Type: "string", Description: "Upstream revision/branch to rebase onto"},
			"continue": {Type: "boolean", Description: "Continue an in-progress rebase (--continue)"},
			"abort":    {Type: "boolean", Description: "Abort the in-progress rebase"},
		}),
	gitTool("git_cherry_pick",
		"Apply commits from another branch. Destructive permission required; disabled by default.",
		map[string]types.ToolProperty{
			"rev":   {Type: "string", Description: "Single commit to cherry-pick"},
			"revs":  {Type: "array", Description: "Commits to cherry-pick", Items: &types.ToolProperty{Type: "string"}},
			"abort": {Type: "boolean", Description: "Abort the in-progress cherry-pick"},
		}),
	gitTool("git_revert",
		"Create revert commits for the given revisions (never opens an editor). Destructive permission required; disabled by default.",
		map[string]types.ToolProperty{
			"rev":   {Type: "string", Description: "Single commit to revert"},
			"revs":  {Type: "array", Description: "Commits to revert", Items: &types.ToolProperty{Type: "string"}},
			"abort": {Type: "boolean", Description: "Abort the in-progress revert"},
		}),
	gitTool("git_tag",
		"Manage tags: action=list (read-only), create or delete. Creation/deletion require the destructive permission and are disabled by default.",
		map[string]types.ToolProperty{
			"action":  {Type: "string", Description: "list (default), create or delete"},
			"name":    {Type: "string", Description: "Tag name (create/delete)"},
			"rev":     {Type: "string", Description: "Commit to tag (create, default HEAD)"},
			"message": {Type: "string", Description: "Create an annotated tag with this message"},
		}),
}

// gitTool builds a git tool declaration, mirroring the types.Tool literal
// shape used by the other built-in tools. The optional arguments list the
// required parameter names.
func gitTool(name, description string, props map[string]types.ToolProperty, required ...string) types.Tool {
	return types.Tool{
		Type: "function",
		Function: types.ToolFunction{
			Name:        name,
			Description: description,
			Parameters: types.ToolParameters{
				Type:       "object",
				Properties: props,
				Required:   required,
			},
		},
	}
}
