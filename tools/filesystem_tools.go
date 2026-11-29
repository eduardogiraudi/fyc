package tools

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"fuckyourcli/types"

	"github.com/charlievieth/fastwalk"
)

// executeLSTool handles the "ls" case.
func executeLSTool(args map[string]any, restrictedRoot string, globalIgnore *IgnoreManager) string {
	path, _ := args["path"].(string)
	if path == "" {
		path = "."
	}

	root, err := getRoot(restrictedRoot)
	if err != nil {
		return fmt.Errorf("error opening root: %w", err).Error()
	}
	defer root.Close()

	relPath, err := validatePathInRoot(path, restrictedRoot, globalIgnore)
	if err != nil {
		return err.Error()
	}

	dirFile, err := root.Open(relPath)
	if err != nil {
		return err.Error()
	}
	defer dirFile.Close()

	entries, err := dirFile.ReadDir(0)
	if err != nil {
		return err.Error()
	}

	var out []string
	for _, e := range entries {
		childRel := filepath.Join(relPath, e.Name())
		if globalIgnore != nil {
			childAbs := filepath.Join(restrictedRoot, childRel)
			if globalIgnore.isIgnored(childAbs, restrictedRoot) {
				continue
			}
		}
		out = append(out, e.Name())
	}
	return strings.Join(out, "\n")
}

// executeReadTool handles the "read" case. The answer is windowed (offset/limit
// lines, readMaxLines/readMaxBytes) so a single call cannot swamp the context;
// any cut is announced at the top of the payload.
func executeReadTool(args map[string]any, restrictedRoot string, globalIgnore *IgnoreManager) string {
	path, ok := args["path"].(string)
	if !ok {
		return "error: path argument required"
	}
	offset, limit := optionalNumberArg(args, "offset"), optionalNumberArg(args, "limit")

	root, err := getRoot(restrictedRoot)
	if err != nil {
		return fmt.Errorf("error opening root: %w", err).Error()
	}
	defer root.Close()

	relPath, err := validatePathInRoot(path, restrictedRoot, globalIgnore)
	if err != nil {
		return err.Error()
	}

	f, err := root.Open(relPath)
	if err != nil {
		return err.Error()
	}
	defer f.Close()

	data, err := io.ReadAll(f)
	if err != nil {
		return err.Error()
	}
	return windowToolOutput(string(data), offset, limit, "read", "")
}

// executeWriteTool handles the "write" case.
func executeWriteTool(ctx context.Context, args map[string]any, restrictedRoot string, globalIgnore *IgnoreManager) string {
	path, ok := args["path"].(string)
	if !ok {
		return "error: path argument required"
	}
	content, ok := args["content"].(string)
	if !ok {
		return "error: content argument required"
	}

	root, err := getRoot(restrictedRoot)
	if err != nil {
		return fmt.Errorf("error opening root: %w", err).Error()
	}
	defer root.Close()

	relPath, err := validatePathInRoot(path, restrictedRoot, globalIgnore)
	if err != nil {
		return err.Error()
	}

	safeAbsPath := filepath.Join(restrictedRoot, relPath)

	// Check if file already exists
	existingFile, err := root.Open(relPath)
	if err == nil {
		// Overwriting existing file — show diff viewer
		oldData, _ := io.ReadAll(existingFile)
		existingFile.Close()
		allowed, suggestion := askUpdatePermission(ctx, safeAbsPath, string(oldData), content)
		if !allowed {
			if suggestion != "" {
				return "error: write denied by the user: " + suggestion
			}
			return "error: write denied by the user"
		}
	} else {
		// New file — use original permission logic (AllowFileWrite/AskFileWriteEach)
		allowed, suggestion := askWritePermission(ctx, safeAbsPath)
		if !allowed {
			if suggestion != "" {
				return "error: write denied by the user: " + suggestion
			}
			return "error: write denied by the user"
		}
	}

	f, err := root.OpenFile(relPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err.Error()
	}
	_, err = f.Write([]byte(content))
	f.Close()
	if err != nil {
		return err.Error()
	}
	return "written"
}

// executeDeleteTool handles the "delete" case.
func executeDeleteTool(ctx context.Context, args map[string]any, restrictedRoot string, globalIgnore *IgnoreManager) string {
	path, ok := args["path"].(string)
	if !ok {
		return "error: path argument required"
	}

	root, err := getRoot(restrictedRoot)
	if err != nil {
		return fmt.Errorf("error opening root: %w", err).Error()
	}
	defer root.Close()

	relPath, err := validatePathInRoot(path, restrictedRoot, globalIgnore)
	if err != nil {
		return err.Error()
	}

	safeAbsPath := filepath.Join(restrictedRoot, relPath)
	allowed, suggestion := askDeletePermission(ctx, safeAbsPath)
	if !allowed {
		if suggestion != "" {
			return "error: delete cancelled by the user: " + suggestion
		}
		return "error: delete cancelled by the user"
	}
	_ = suggestion

	err = deletePathInRoot(root, relPath)
	if err != nil {
		return err.Error()
	}
	return "deleted"
}

// executeCopyTool handles the "copy" case. Source and destination may live in
// different allowed roots: the payload then moves through both os.Root handles,
// never through a plain absolute path.
func executeCopyTool(ctx context.Context, args map[string]any, ws Workspace, globalIgnore *IgnoreManager) string {
	source, ok := args["source"].(string)
	if !ok || source == "" {
		return "error: source argument required"
	}
	dest, ok := args["destination"].(string)
	if !ok || dest == "" {
		return "error: destination argument required"
	}

	srcRootPath, srcRel, err := ws.resolve(source, globalIgnore)
	if err != nil {
		return err.Error()
	}
	dstRootPath, dstRel, err := ws.resolve(dest, globalIgnore)
	if err != nil {
		return err.Error()
	}

	srcRoot, err := os.OpenRoot(srcRootPath)
	if err != nil {
		return fmt.Errorf("error opening root: %w", err).Error()
	}
	defer srcRoot.Close()
	dstRoot, err := os.OpenRoot(dstRootPath)
	if err != nil {
		return fmt.Errorf("error opening root: %w", err).Error()
	}
	defer dstRoot.Close()

	// Check if source exists
	if _, err := srcRoot.Lstat(srcRel); err != nil {
		return fmt.Sprintf("error: source does not exist: %v", err)
	}

	safeSrcAbs := filepath.Join(srcRootPath, srcRel)
	safeDstAbs := filepath.Join(dstRootPath, dstRel)
	allowed, suggestion := askCopyPermission(ctx, safeSrcAbs, safeDstAbs)
	if !allowed {
		if suggestion != "" {
			return "error: copy denied: " + suggestion
		}
		return "error: copy denied"
	}
	_ = suggestion

	if srcRootPath == dstRootPath {
		if err := copyPathInRoot(srcRoot, srcRel, dstRel); err != nil {
			return fmt.Sprintf("copy error: %v", err)
		}
	} else if err := copyBetweenRoots(srcRoot, srcRel, dstRoot, dstRel); err != nil {
		return fmt.Sprintf("copy error: %v", err)
	}
	return "copied"
}

// executeRenameTool handles the "rename" case.
func executeRenameTool(ctx context.Context, args map[string]any, restrictedRoot string, globalIgnore *IgnoreManager) string {
	path, ok := args["path"].(string)
	if !ok || path == "" {
		return "error: path argument required"
	}
	newName, ok := args["new_name"].(string)
	if !ok || newName == "" {
		return "error: new_name argument required"
	}

	root, err := getRoot(restrictedRoot)
	if err != nil {
		return fmt.Errorf("error opening root: %w", err).Error()
	}
	defer root.Close()

	oldRel, err := validatePathInRoot(path, restrictedRoot, globalIgnore)
	if err != nil {
		return err.Error()
	}

	// Compute new path: same parent directory, just the new basename
	parentDir := filepath.Dir(oldRel)
	newRel := filepath.Join(parentDir, newName)

	// Validate the new path as well
	_, err = validatePathInRoot(newRel, restrictedRoot, globalIgnore)
	if err != nil {
		return err.Error()
	}

	safeOldAbs := filepath.Join(restrictedRoot, oldRel)
	safeNewAbs := filepath.Join(restrictedRoot, newRel)
	allowed, suggestion := askRenamePermission(ctx, safeOldAbs, safeNewAbs)
	if !allowed {
		if suggestion != "" {
			return "error: rename cancelled by the user: " + suggestion
		}
		return "error: rename cancelled by the user"
	}
	_ = suggestion

	if err := renameInRoot(root, oldRel, newRel); err != nil {
		return fmt.Sprintf("rename error: %v", err)
	}
	return "renamed"
}

// executeMoveTool handles the "move" case. Across allowed roots it copies the
// payload through both os.Root handles and then deletes the source.
func executeMoveTool(ctx context.Context, args map[string]any, ws Workspace, globalIgnore *IgnoreManager) string {
	source, ok := args["source"].(string)
	if !ok || source == "" {
		return "error: source argument required"
	}
	dest, ok := args["destination"].(string)
	if !ok || dest == "" {
		return "error: destination argument required"
	}

	srcRootPath, srcRel, err := ws.resolve(source, globalIgnore)
	if err != nil {
		return err.Error()
	}
	dstRootPath, dstRel, err := ws.resolve(dest, globalIgnore)
	if err != nil {
		return err.Error()
	}

	srcRoot, err := os.OpenRoot(srcRootPath)
	if err != nil {
		return fmt.Errorf("error opening root: %w", err).Error()
	}
	defer srcRoot.Close()
	dstRoot, err := os.OpenRoot(dstRootPath)
	if err != nil {
		return fmt.Errorf("error opening root: %w", err).Error()
	}
	defer dstRoot.Close()

	safeSrcAbs := filepath.Join(srcRootPath, srcRel)
	safeDstAbs := filepath.Join(dstRootPath, dstRel)
	allowed, suggestion := askMovePermission(ctx, safeSrcAbs, safeDstAbs)
	if !allowed {
		if suggestion != "" {
			return "error: move cancelled by the user: " + suggestion
		}
		return "error: move cancelled by the user"
	}
	_ = suggestion

	if srcRootPath == dstRootPath {
		if err := renameInRoot(srcRoot, srcRel, dstRel); err != nil {
			return fmt.Sprintf("move error: %v", err)
		}
		return "moved"
	}
	if err := copyBetweenRoots(srcRoot, srcRel, dstRoot, dstRel); err != nil {
		return fmt.Sprintf("move error: %v", err)
	}
	if err := deletePathInRoot(srcRoot, srcRel); err != nil {
		return fmt.Sprintf("move error: cannot remove the source: %v", err)
	}
	return "moved"
}

// executeMakeDirTool handles the "make_dir" case.
func executeMakeDirTool(ctx context.Context, args map[string]any, restrictedRoot string, globalIgnore *IgnoreManager) string {
	path, ok := args["path"].(string)
	if !ok {
		return "error: path argument required"
	}

	root, err := getRoot(restrictedRoot)
	if err != nil {
		return fmt.Errorf("error opening root: %w", err).Error()
	}
	defer root.Close()

	relPath, err := validatePathInRoot(path, restrictedRoot, globalIgnore)
	if err != nil {
		return err.Error()
	}

	safeAbsPath := filepath.Join(restrictedRoot, relPath)
	allowed, suggestion := askMakeDirPermission(ctx, safeAbsPath)
	if !allowed {
		if suggestion != "" {
			return "error: make_dir cancelled by the user: " + suggestion
		}
		return "error: make_dir cancelled by the user"
	}
	_ = suggestion

	err = root.MkdirAll(relPath, 0755)
	if err != nil {
		return err.Error()
	}
	return "created"
}

// executeGrepTool handles the "grep" case.
func executeGrepTool(args map[string]any, restrictedRoot string, globalIgnore *IgnoreManager) string {
	pattern, ok := args["pattern"].(string)
	if !ok {
		return "error: pattern argument required"
	}
	path, _ := args["path"].(string)
	if path == "" {
		path = "."
	}

	caseInsensitive, _ := args["case_insensitive"].(bool)
	includeGlob, _ := args["include_glob"].(string)
	excludeGlob, _ := args["exclude_glob"].(string)
	includeBinary, _ := args["include_binary"].(bool)
	maxFileSize, _ := args["max_file_size"].(float64)
	workers, _ := args["workers"].(float64)

	// Validate the search path against the restricted root
	root, err := getRoot(restrictedRoot)
	if err != nil {
		return fmt.Errorf("error opening root: %w", err).Error()
	}
	defer root.Close()

	relPath, err := validatePathInRoot(path, restrictedRoot, globalIgnore)
	if err != nil {
		return err.Error()
	}

	// The search root is handed back to the plain filesystem (fastwalk plus
	// os.OpenRoot), so resolve symlinks and refuse anything that lands outside
	// the workspace: a symlinked path would otherwise re-root the whole search.
	absRoot, err := realPathWithinRoot(filepath.Join(restrictedRoot, relPath), restrictedRoot)
	if err != nil {
		return fmt.Sprintf("grep error: %v", err)
	}
	fi, err := os.Stat(absRoot)
	if err != nil {
		return fmt.Sprintf("grep error: %v", err)
	}
	var file string
	if !fi.IsDir() {
		file = filepath.Base(absRoot)
		absRoot = filepath.Dir(absRoot)
	}

	matches, err := GrepRun(GrepOptions{
		Pattern:         pattern,
		Root:            absRoot,
		File:            file,
		CaseInsensitive: caseInsensitive,
		IncludeGlob:     includeGlob,
		ExcludeGlob:     excludeGlob,
		IncludeBinary:   includeBinary,
		MaxFileSize:     int64(maxFileSize),
		Workers:         int(workers),
		IgnoreManager:   globalIgnore,
	})
	if err != nil {
		return fmt.Sprintf("grep error: %v", err)
	}

	if len(matches) == 0 {
		return "no matches found"
	}

	// Cap the answer: a broad pattern on a large tree would otherwise fill the
	// context with matches the model never reads. The cut is announced up front.
	maxMatches := grepHeadLimit(args)
	var lines []string
	size := 0
	for _, m := range matches {
		if len(lines) >= maxMatches {
			break
		}
		line := fmt.Sprintf("%s:%d: %s", m.Path, m.Line, m.Content)
		if len(lines) > 0 && size+len(line)+1 > grepMaxBytes {
			break
		}
		size += len(line) + 1
		lines = append(lines, line)
	}
	if len(lines) == len(matches) {
		return strings.Join(lines, "\n")
	}
	note := fmt.Sprintf("grep: showing %d of %d matches (%s)", len(lines), len(matches), sizeLabel(size))
	if len(lines) < maxMatches {
		note += fmt.Sprintf(", byte budget reached at %s", sizeLabel(grepMaxBytes))
	}
	return leadingNote("%s — refine pattern/include_glob, or raise head_limit", note) +
		strings.Join(lines, "\n")
}

// executeGetAnchorsTool handles the "get_anchors" case. The state always caches
// the whole file, but the answer is windowed exactly like read: a long file would
// otherwise blow the context in the very tool required before every edit. The
// anchors already returned stay valid, so continuing with offset is safe.
func executeGetAnchorsTool(args map[string]any, restrictedRoot string, globalIgnore *IgnoreManager) string {
	path, ok := args["path"].(string)
	if !ok {
		return "error: path argument required"
	}
	offset, limit := optionalNumberArg(args, "offset"), optionalNumberArg(args, "limit")
	root, err := getRoot(restrictedRoot)
	if err != nil {
		return fmt.Errorf("error opening root: %w", err).Error()
	}
	defer root.Close()
	relPath, err := validatePathInRoot(path, restrictedRoot, globalIgnore)
	if err != nil {
		return err.Error()
	}
	globalAnchorState.opMu.Lock()
	defer globalAnchorState.opMu.Unlock()
	data, err := root.ReadFile(relPath)
	if err != nil {
		return err.Error()
	}
	absPath := filepath.Join(restrictedRoot, relPath)
	globalAnchorState.EnsureContent(absPath, string(data))
	annotated, err := globalAnchorState.GetAnnotated(absPath)
	if err != nil {
		return fmt.Sprintf("error: %v", err)
	}
	out := windowToolOutput(annotated, offset, limit, "get_anchors",
		" (anchors already shown stay valid)")
	globalAnchorState.MarkSeen(absPath, out)
	return out
}

// executeReplaceAnchorsTool handles the "replace_anchors" case. The result
// carries a human-facing detail (the changed lines with a little context) that
// the UI can show on demand; it never reaches the model.
func executeReplaceAnchorsTool(ctx context.Context, args map[string]any, restrictedRoot string, globalIgnore *IgnoreManager) types.ToolResult {
	var detail string
	text := executeReplaceAnchorsEdit(ctx, args, restrictedRoot, globalIgnore, &detail)
	return types.ToolResult{Text: text, Detail: detail}
}

func executeReplaceAnchorsEdit(ctx context.Context, args map[string]any, restrictedRoot string, globalIgnore *IgnoreManager, detail *string) string {
	path, ok := args["path"].(string)
	if !ok {
		return "error: path argument required"
	}
	startAnchor, ok := args["start_anchor"].(string)
	if !ok || startAnchor == "" {
		return "error: start_anchor argument required"
	}
	endAnchor, ok := args["end_anchor"].(string)
	if !ok || endAnchor == "" {
		return "error: end_anchor argument required"
	}
	// replacement is optional (empty string = delete the range)
	replacement, _ := args["replacement"].(string)
	// Annotated prefixes ("k7fwd§content") the model may have copied into the
	// replacement are stripped by PreviewEdit, and only when the token is a valid
	// one (check characters included) for an id this file issued — a line that merely contains "§" must reach the file intact.

	root, err := getRoot(restrictedRoot)
	if err != nil {
		return fmt.Errorf("error opening root: %w", err).Error()
	}
	defer root.Close()
	relPath, err := validatePathInRoot(path, restrictedRoot, globalIgnore)
	if err != nil {
		return err.Error()
	}
	absPath := filepath.Join(restrictedRoot, relPath)

	var oldLines, newLines []string
	var edited editRange
	var oldContent string
	err = func() error {
		globalAnchorState.opMu.Lock()
		defer globalAnchorState.opMu.Unlock()
		data, err := root.ReadFile(relPath)
		if err != nil {
			return fmt.Errorf("cannot read current file: %w — no changes written; call get_anchors again", err)
		}
		oldContent = string(data)
		if err := globalAnchorState.syncWithDisk(absPath, oldContent); err != nil {
			return err
		}
		oldLines, newLines, edited, err = globalAnchorState.PlanEdit(absPath, startAnchor, endAnchor, replacement)
		return err
	}()
	if err != nil {
		return fmt.Sprintf("error: %v", err)
	}
	if slicesEqual(oldLines, newLines) {
		return "no changes needed — target content is identical"
	}
	newContent := JoinLines(newLines)

	allowed, suggestion := askUpdatePermission(ctx, absPath, oldContent, newContent)
	if !allowed {
		if suggestion != "" {
			return "error: update cancelled by the user: " + suggestion
		}
		return "error: update cancelled by the user"
	}

	globalAnchorState.opMu.Lock()
	defer globalAnchorState.opMu.Unlock()
	// Open without CREATE/TRUNC: edits or deletion during approval must not be lost.
	wf, err := root.OpenFile(relPath, os.O_RDWR, 0)
	if err != nil {
		return fmt.Sprintf("error: cannot open current file: %v — no changes written; call get_anchors again", err)
	}
	defer wf.Close()
	data, err := io.ReadAll(wf)
	if err != nil {
		return fmt.Sprintf("error: cannot read current file: %v — no changes written; call get_anchors again", err)
	}
	// Revalidate both disk and anchors: /clear or another patch may have run meanwhile.
	if string(data) != oldContent {
		// The snapshot is left as is: the next call reconciles it with the disk and
		// reports exactly which anchors changed.
		return "error: file changed on disk while awaiting approval — no changes written; retry the patch (re-read with get_anchors if its anchors are reported stale)"
	}
	if err := globalAnchorState.syncWithDisk(absPath, string(data)); err != nil {
		return fmt.Sprintf("error: %v", err)
	}
	if _, _, err := globalAnchorState.PreviewEdit(absPath, startAnchor, endAnchor, replacement); err != nil {
		return fmt.Sprintf("error: %v", err)
	}
	openedInfo, err := wf.Stat()
	if err != nil {
		return err.Error()
	}
	pathInfo, err := root.Stat(relPath)
	if err != nil || !os.SameFile(openedInfo, pathInfo) {
		return "error: file replaced or removed before writing — no changes written; call get_anchors again"
	}
	if err := ctx.Err(); err != nil {
		return fmt.Sprintf("error: %v — no changes written", err)
	}
	if _, err := wf.WriteAt([]byte(newContent), 0); err != nil {
		return err.Error()
	}
	if err := wf.Truncate(int64(len(newContent))); err != nil {
		return err.Error()
	}
	if err := wf.Close(); err != nil {
		return err.Error()
	}

	_, insertedOnly := globalAnchorState.CommitEdit(absPath, edited, oldLines, newLines)
	ops := editOps(edited, oldLines, newLines)
	added, removed := 0, 0
	for _, op := range ops {
		switch op.opType {
		case diffInsert:
			added++
		case diffDelete:
			removed++
		}
	}
	*detail = editDetail(ops)
	summary := fmt.Sprintf("updated (+%d -%d lines)", added, removed)
	if insertedOnly == "" {
		return summary + "\nno new anchors (lines deleted)"
	}
	return summary + "\nnew anchors:\n" + insertedOnly
}

// executeStrReplaceTool handles the "str_replace" case: an exact-string edit
// that does not need anchors. It refuses an ambiguous match unless replace_all
// is set, and keeps the anchor cache consistent when the file was loaded.
func executeStrReplaceTool(ctx context.Context, args map[string]any, restrictedRoot string, globalIgnore *IgnoreManager) types.ToolResult {
	var detail string
	text := executeStrReplaceEdit(ctx, args, restrictedRoot, globalIgnore, &detail)
	return types.ToolResult{Text: text, Detail: detail}
}

func executeStrReplaceEdit(ctx context.Context, args map[string]any, restrictedRoot string, globalIgnore *IgnoreManager, detail *string) string {
	path, ok := args["path"].(string)
	if !ok || path == "" {
		return "error: path argument required"
	}
	oldString, ok := args["old_string"].(string)
	if !ok || oldString == "" {
		return "error: old_string argument required and must not be empty"
	}
	newString, _ := args["new_string"].(string)
	replaceAll, _ := args["replace_all"].(bool)

	root, err := getRoot(restrictedRoot)
	if err != nil {
		return fmt.Errorf("error opening root: %w", err).Error()
	}
	defer root.Close()
	relPath, err := validatePathInRoot(path, restrictedRoot, globalIgnore)
	if err != nil {
		return err.Error()
	}
	absPath := filepath.Join(restrictedRoot, relPath)

	data, err := root.ReadFile(relPath)
	if err != nil {
		return fmt.Sprintf("error: cannot read file: %v", err)
	}
	oldContent := string(data)
	if oldString == newString {
		return "no changes needed — old_string and new_string are identical"
	}

	count := strings.Count(oldContent, oldString)
	if count == 0 {
		return "error: old_string not found in the file — read it again and copy the exact text, including whitespace and indentation"
	}
	if count > 1 && !replaceAll {
		return fmt.Sprintf("error: old_string appears %d times — add more surrounding context to make it unique, or set replace_all=true to replace every occurrence", count)
	}

	limit := 1
	if replaceAll {
		limit = -1
	}
	newContent := strings.Replace(oldContent, oldString, newString, limit)
	if newContent == oldContent {
		return "no changes needed — target content is identical"
	}

	allowed, suggestion := askUpdatePermission(ctx, absPath, oldContent, newContent)
	if !allowed {
		if suggestion != "" {
			return "error: update cancelled by the user: " + suggestion
		}
		return "error: update cancelled by the user"
	}

	globalAnchorState.opMu.Lock()
	defer globalAnchorState.opMu.Unlock()
	// Open without CREATE/TRUNC: edits or deletion during approval must not be lost.
	wf, err := root.OpenFile(relPath, os.O_RDWR, 0)
	if err != nil {
		return fmt.Sprintf("error: cannot open current file: %v — no changes written", err)
	}
	defer wf.Close()
	current, err := io.ReadAll(wf)
	if err != nil {
		return fmt.Sprintf("error: cannot read current file: %v — no changes written", err)
	}
	if string(current) != oldContent {
		return "error: file changed on disk while awaiting approval — no changes written; retry the edit"
	}
	openedInfo, err := wf.Stat()
	if err != nil {
		return err.Error()
	}
	pathInfo, err := root.Stat(relPath)
	if err != nil || !os.SameFile(openedInfo, pathInfo) {
		return "error: file replaced or removed before writing — no changes written"
	}
	if err := ctx.Err(); err != nil {
		return fmt.Sprintf("error: %v — no changes written", err)
	}
	if _, err := wf.WriteAt([]byte(newContent), 0); err != nil {
		return err.Error()
	}
	if err := wf.Truncate(int64(len(newContent))); err != nil {
		return err.Error()
	}
	if err := wf.Close(); err != nil {
		return err.Error()
	}

	// Keep the anchor cache consistent: unchanged lines keep their anchors,
	// changed lines are retired and the new lines get fresh anchors.
	insertedOnly := globalAnchorState.ReconcileAfterEdit(absPath, newContent)

	oldLines, newLines := SplitLines(oldContent), SplitLines(newContent)
	ops := myersDiff(oldLines, newLines)
	added, removed := 0, 0
	for _, op := range ops {
		switch op.opType {
		case diffInsert:
			added++
		case diffDelete:
			removed++
		}
	}
	*detail = editDetail(ops)
	summary := fmt.Sprintf("updated (+%d -%d lines)", added, removed)
	if insertedOnly == "" {
		return summary
	}
	return summary + "\nnew anchors:\n" + insertedOnly
}

// executeContextSnapshotTool handles the "context_snapshot" case.
func executeContextSnapshotTool(args map[string]any, restrictedRoot string, globalIgnore *IgnoreManager) string {
	root, err := getRoot(restrictedRoot)
	if err != nil {
		return err.Error()
	}
	defer root.Close()

	snapshotPath, _ := args["path"].(string)
	walkRoot := restrictedRoot
	if snapshotPath != "" {
		relPath, err := validatePathInRoot(snapshotPath, restrictedRoot, globalIgnore)
		if err != nil {
			return err.Error()
		}
		resolved, err := realPathWithinRoot(filepath.Join(restrictedRoot, relPath), restrictedRoot)
		if err != nil {
			return err.Error()
		}
		walkRoot = resolved
	}
	const maxSnapshotSize = 30000

	supported := map[string]bool{
		".go": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true,
		".ts": true, ".tsx": true, ".mts": true, ".cts": true,
		".py": true, ".rs": true,
		".java": true, ".cpp": true, ".c": true, ".h": true,
		".cs": true, ".php": true, ".rb": true, ".swift": true,
		".kt": true, ".kts": true, ".sh": true, ".bash": true,
		".css": true, ".scss": true, ".less": true,
		".html": true, ".htm": true,
		".yaml": true, ".yml": true, ".toml": true, ".sql": true,
	}

	var out []string
	var totalSize int
	var mu sync.Mutex
	var stopped bool

	fwConf := &fastwalk.Config{Follow: false}
	errStopWalk := fmt.Errorf("stop walk")

	fastwalk.Walk(fwConf, walkRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil || stopped {
			return nil
		}
		if d.IsDir() {
			if globalIgnore != nil && globalIgnore.isIgnored(path, restrictedRoot) {
				return filepath.SkipDir
			}
			return nil
		}
		// Never follow symlinked entries: their content is read with the plain OS
		// inside extractSymbolsFromFile, so a link pointing outside the workspace
		// would leak symbols of an out-of-root file.
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil || info.Size() > 1<<20 {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext == "" || !supported[ext] {
			return nil
		}
		if globalIgnore != nil && globalIgnore.isIgnored(path, restrictedRoot) {
			return nil
		}
		symbols := extractSymbolsFromFile(path)
		if symbols == "" {
			return nil
		}
		rel, _ := filepath.Rel(restrictedRoot, path)
		entry := "\nFILE: " + rel + "\n" + symbols

		mu.Lock()
		if totalSize+len(entry) > maxSnapshotSize {
			mu.Unlock()
			stopped = true
			return errStopWalk
		}
		totalSize += len(entry)
		out = append(out, entry)
		mu.Unlock()
		return nil
	})

	result := strings.Join(out, "\n")
	if len(result) > maxSnapshotSize {
		result = result[:maxSnapshotSize] + "\n... [snapshot truncated — project too large]"
	}
	return result
}

// ─── helpers in the same package ─────────────────────────────────────────────
// getRoot, validatePathInRoot, deletePathInRoot, copyPathInRoot, renameInRoot
// are defined in path.go.
// SplitLines, JoinLines, slicesEqual are defined in anchor_state.go.
// globalAnchorState is a *AnchorStateManager in anchor_state.go.
// GrepRun, GrepOptions are defined in grep.go.
// askUpdatePermission, askWritePermission, askDeletePermission, askCopyPermission,
// askRenamePermission, askMovePermission, askMakeDirPermission are in permissions.go.
// crawl.Crawl is in the crawl package.
