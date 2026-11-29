package tools

import (
	"context"
	"os"
	"strings"
	"testing"

	"fuckyourcli/types"
)

func strReplace(ctx context.Context, root string, args map[string]any) string {
	return executeStrReplaceTool(ctx, args, root, nil).Text
}

func TestStrReplaceBasic(t *testing.T) {
	root, path := setupAnchorFile(t, "first\ntarget\nlast\n")
	res := strReplace(context.Background(), root, map[string]any{
		"path": "file.txt", "old_string": "target", "new_string": "changed",
	})
	if !strings.HasPrefix(res, "updated (+1 -1 lines)") {
		t.Fatalf("result = %q", res)
	}
	assertAnchorFile(t, path, "first\nchanged\nlast\n")
}

func TestStrReplaceAmbiguousRefused(t *testing.T) {
	root, path := setupAnchorFile(t, "x\nx\n")
	res := strReplace(context.Background(), root, map[string]any{
		"path": "file.txt", "old_string": "x", "new_string": "y",
	})
	if !types.ToolResultFailed(res) || !strings.Contains(res, "appears 2 times") {
		t.Fatalf("expected an ambiguity refusal, got %q", res)
	}
	assertAnchorFile(t, path, "x\nx\n")
}

func TestStrReplaceAll(t *testing.T) {
	root, path := setupAnchorFile(t, "x\nx\n")
	res := strReplace(context.Background(), root, map[string]any{
		"path": "file.txt", "old_string": "x", "new_string": "y", "replace_all": true,
	})
	if !strings.HasPrefix(res, "updated") {
		t.Fatalf("result = %q", res)
	}
	assertAnchorFile(t, path, "y\ny\n")
}

func TestStrReplaceNotFound(t *testing.T) {
	root, path := setupAnchorFile(t, "first\nlast\n")
	res := strReplace(context.Background(), root, map[string]any{
		"path": "file.txt", "old_string": "missing", "new_string": "x",
	})
	if !types.ToolResultFailed(res) || !strings.Contains(res, "not found") {
		t.Fatalf("expected a not-found refusal, got %q", res)
	}
	assertAnchorFile(t, path, "first\nlast\n")
}

func TestStrReplaceEmptyOldString(t *testing.T) {
	root, path := setupAnchorFile(t, "first\n")
	res := strReplace(context.Background(), root, map[string]any{
		"path": "file.txt", "old_string": "", "new_string": "x",
	})
	if !types.ToolResultFailed(res) {
		t.Fatalf("expected a refusal, got %q", res)
	}
	assertAnchorFile(t, path, "first\n")
}

func TestStrReplaceKeepsAnchors(t *testing.T) {
	root, path := setupAnchorFile(t, "first\ntarget\nlast\n")
	stable := readAnchorToken(t, root, 0)
	stale := readAnchorToken(t, root, 1)

	res := strReplace(context.Background(), root, map[string]any{
		"path": "file.txt", "old_string": "target", "new_string": "changed",
	})
	_, inserted, ok := strings.Cut(res, "new anchors:\n")
	if !ok {
		t.Fatalf("missing new anchors: %s", res)
	}
	fresh, _, _ := strings.Cut(inserted, anchorDelimiter)
	if fresh == "" || fresh == stale {
		t.Fatalf("expected a fresh anchor, got %q", fresh)
	}
	assertAnchorFile(t, path, "first\nchanged\nlast\n")

	// The untouched line keeps its anchor; the replaced one is retired.
	if res = patchAnchorFile(context.Background(), root, stable, "kept"); !strings.HasPrefix(res, "updated") {
		t.Fatalf("unchanged anchor not usable: %s", res)
	}
	if res = patchAnchorFile(context.Background(), root, stale, "again"); !types.ToolResultFailed(res) {
		t.Fatalf("retired anchor accepted: %s", res)
	}
	if res = patchAnchorFile(context.Background(), root, fresh, "again"); !strings.HasPrefix(res, "updated") {
		t.Fatalf("fresh anchor not usable: %s", res)
	}
	assertAnchorFile(t, path, "kept\nagain\nlast\n")
}

func TestStrReplaceDeniedDoesNotWrite(t *testing.T) {
	root, path := setupAnchorFile(t, "first\ntarget\nlast\n")
	SetInteractor(anchorApprovalFunc(func(_ context.Context, req InteractionRequest) (InteractionResponse, error) {
		return InteractionResponse{Choice: req.DenyIndex}, nil
	}))
	res := strReplace(context.Background(), root, map[string]any{
		"path": "file.txt", "old_string": "target", "new_string": "changed",
	})
	if !types.ToolResultFailed(res) {
		t.Fatalf("expected a refusal, got %q", res)
	}
	assertAnchorFile(t, path, "first\ntarget\nlast\n")
}

func TestStrReplaceRejectsChangeDuringApproval(t *testing.T) {
	root, path := setupAnchorFile(t, "first\ntarget\nlast\n")
	SetInteractor(anchorApprovalFunc(func(_ context.Context, req InteractionRequest) (InteractionResponse, error) {
		writeAnchorTestFile(t, path, "user\ntarget\nlast\n")
		return InteractionResponse{Choice: req.AllowIndex}, nil
	}))
	res := strReplace(context.Background(), root, map[string]any{
		"path": "file.txt", "old_string": "target", "new_string": "changed",
	})
	if !types.ToolResultFailed(res) || !strings.Contains(res, "changed on disk") {
		t.Fatalf("expected a conflict refusal, got %q", res)
	}
	assertAnchorFile(t, path, "user\ntarget\nlast\n")
}

func TestStrReplaceWithoutAnchors(t *testing.T) {
	root, path := setupAnchorFile(t, "first\ntarget\nlast\n")
	// No get_anchors: the file is not in the anchor cache, so no anchors come back.
	res := strReplace(context.Background(), root, map[string]any{
		"path": "file.txt", "old_string": "target", "new_string": "changed",
	})
	if strings.Contains(res, "new anchors:") {
		t.Fatalf("unexpected anchors without a prior read: %q", res)
	}
	assertAnchorFile(t, path, "first\nchanged\nlast\n")
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestStrReplaceMultiLine(t *testing.T) {
	root, path := setupAnchorFile(t, "a\none\ntwo\nb\n")
	res := strReplace(context.Background(), root, map[string]any{
		"path": "file.txt", "old_string": "one\ntwo", "new_string": "three",
	})
	if !strings.HasPrefix(res, "updated (+1 -2 lines)") {
		t.Fatalf("result = %q", res)
	}
	assertAnchorFile(t, path, "a\nthree\nb\n")
}

func TestStrReplaceDelete(t *testing.T) {
	root, path := setupAnchorFile(t, "a\ntarget\nb\n")
	res := strReplace(context.Background(), root, map[string]any{
		"path": "file.txt", "old_string": "target\n", "new_string": "",
	})
	if !strings.HasPrefix(res, "updated (+0 -1 lines)") {
		t.Fatalf("result = %q", res)
	}
	assertAnchorFile(t, path, "a\nb\n")
}

func TestDiffEditRange(t *testing.T) {
	cases := []struct {
		name     string
		old, new []string
		want     editRange
		ok       bool
	}{
		{"replace", []string{"a", "x", "b"}, []string{"a", "y", "b"}, editRange{1, 1, 1}, true},
		{"delete", []string{"a", "x", "b"}, []string{"a", "b"}, editRange{1, 1, 0}, true},
		{"multi replace", []string{"a", "x", "y", "b"}, []string{"a", "z", "b"}, editRange{1, 2, 1}, true},
		{"pure insert", []string{"a", "b"}, []string{"a", "x", "b"}, editRange{}, false},
		{"no change", []string{"a", "b"}, []string{"a", "b"}, editRange{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := diffEditRange(myersDiff(tc.old, tc.new))
			if ok != tc.ok || (ok && got != tc.want) {
				t.Fatalf("diffEditRange = %+v, %v; want %+v, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}
