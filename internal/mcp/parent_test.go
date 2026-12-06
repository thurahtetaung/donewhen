package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/johnreginald/donewhen/internal/models"
)

// saveIssue runs save_issue and decodes the issue it answers with.
func saveIssue(t *testing.T, e *testEnv, ctx context.Context, args map[string]any) models.Issue {
	t.Helper()
	out, isErr := e.call(ctx, "save_issue", args)
	if isErr {
		t.Fatalf("save_issue %v: %s", args, out)
	}
	var is models.Issue
	if err := json.Unmarshal([]byte(out), &is); err != nil {
		t.Fatalf("decode %s: %v", out, err)
	}
	return is
}

// readIssue fetches an issue through get_issue, so the test sees what a client
// sees rather than the server's in-memory copy.
func readIssue(t *testing.T, e *testEnv, ctx context.Context, ref string) models.Issue {
	t.Helper()
	out, isErr := e.call(ctx, "get_issue", map[string]any{"id": ref})
	if isErr {
		t.Fatalf("get_issue %s: %s", ref, out)
	}
	var is models.Issue
	if err := json.Unmarshal([]byte(out), &is); err != nil {
		t.Fatalf("decode %s: %v", out, err)
	}
	return is
}

// DWF-6: a create that names a parent makes a sub-issue, and the parent's
// childCount follows.
func TestSaveIssueCreateSetsParent(t *testing.T) {
	e := newEnv(t)
	uid := e.user()
	w := e.workspace(uid)
	ctx := e.ctxFor(uid, w.ID)

	parent := saveIssue(t, e, ctx, map[string]any{"title": "parent", "state": "In Progress"})
	child := saveIssue(t, e, ctx, map[string]any{"title": "child", "state": "In Progress", "parent": parent.Key})

	got := readIssue(t, e, ctx, child.Key)
	if got.ParentKey == nil || *got.ParentKey != parent.Key {
		t.Fatalf("child parentKey = %v, want %s", got.ParentKey, parent.Key)
	}
	if p := readIssue(t, e, ctx, parent.Key); p.ChildCount != 1 {
		t.Fatalf("parent childCount = %d, want 1", p.ChildCount)
	}
}

// An empty string clears the parent, and the old parent's childCount drops.
func TestSaveIssueEmptyParentClears(t *testing.T) {
	e := newEnv(t)
	uid := e.user()
	w := e.workspace(uid)
	ctx := e.ctxFor(uid, w.ID)

	parent := saveIssue(t, e, ctx, map[string]any{"title": "parent", "state": "In Progress"})
	child := saveIssue(t, e, ctx, map[string]any{"title": "child", "state": "In Progress", "parent": parent.Key})

	out, isErr := e.call(ctx, "save_issue", map[string]any{"id": child.Key, "parent": ""})
	if isErr {
		t.Fatalf("clear parent: %s", out)
	}
	if got := readIssue(t, e, ctx, child.Key); got.ParentKey != nil {
		t.Fatalf("parentKey after clear = %v, want null", got.ParentKey)
	}
	if p := readIssue(t, e, ctx, parent.Key); p.ChildCount != 0 {
		t.Fatalf("parent childCount after clear = %d, want 0", p.ChildCount)
	}
}

// Leaving the argument out keeps the parent while the rest of the call saves.
func TestSaveIssueOmittingParentKeepsIt(t *testing.T) {
	e := newEnv(t)
	uid := e.user()
	w := e.workspace(uid)
	ctx := e.ctxFor(uid, w.ID)

	parent := saveIssue(t, e, ctx, map[string]any{"title": "parent", "state": "In Progress"})
	child := saveIssue(t, e, ctx, map[string]any{"title": "child", "state": "In Progress", "parent": parent.Key})

	saveIssue(t, e, ctx, map[string]any{"id": child.Key, "title": "renamed child"})

	got := readIssue(t, e, ctx, child.Key)
	if got.Title != "renamed child" {
		t.Fatalf("title = %q, want the update to land", got.Title)
	}
	if got.ParentKey == nil || *got.ParentKey != parent.Key {
		t.Fatalf("parentKey = %v, want it unchanged at %s", got.ParentKey, parent.Key)
	}
}

// An issue cannot be its own parent.
func TestSaveIssueSelfParentRejected(t *testing.T) {
	e := newEnv(t)
	uid := e.user()
	w := e.workspace(uid)
	ctx := e.ctxFor(uid, w.ID)

	is := saveIssue(t, e, ctx, map[string]any{"title": "self", "state": "In Progress"})

	out, isErr := e.call(ctx, "save_issue", map[string]any{"id": is.Key, "parent": is.Key})
	if !isErr || !strings.Contains(out, "invalid_parent") {
		t.Fatalf("own parent: err=%v %s", isErr, out)
	}
	if got := readIssue(t, e, ctx, is.Key); got.ParentKey != nil {
		t.Fatalf("parentKey = %v, want null", got.ParentKey)
	}
}

// A parent in another workspace gets the same rejection the HTTP API gives.
func TestSaveIssueForeignParentRejected(t *testing.T) {
	e := newEnv(t)
	uid := e.user()
	wsA := e.workspace(uid)
	wsB := e.workspace(uid)
	ctxA := e.ctxFor(uid, wsA.ID)
	ctxB := e.ctxFor(uid, wsB.ID)

	isA := saveIssue(t, e, ctxA, map[string]any{"title": "in A", "state": "In Progress"})
	isB := saveIssue(t, e, ctxB, map[string]any{"title": "in B", "state": "In Progress"})

	out, isErr := e.call(ctxA, "save_issue", map[string]any{"id": isA.Key, "parent": isB.Key})
	if !isErr || !strings.Contains(out, "invalid_parent") {
		t.Fatalf("foreign parent: err=%v %s", isErr, out)
	}
	if got := readIssue(t, e, ctxA, isA.Key); got.ParentKey != nil {
		t.Fatalf("parentKey = %v, want null", got.ParentKey)
	}
}

// A parent that already sits under the issue would make a loop.
func TestSaveIssueParentCycleRejected(t *testing.T) {
	e := newEnv(t)
	uid := e.user()
	w := e.workspace(uid)
	ctx := e.ctxFor(uid, w.ID)

	a := saveIssue(t, e, ctx, map[string]any{"title": "a", "state": "In Progress"})
	b := saveIssue(t, e, ctx, map[string]any{"title": "b", "state": "In Progress", "parent": a.Key})

	out, isErr := e.call(ctx, "save_issue", map[string]any{"id": a.Key, "parent": b.Key})
	if !isErr || !strings.Contains(out, "invalid_parent") {
		t.Fatalf("cycle: err=%v %s", isErr, out)
	}
	if got := readIssue(t, e, ctx, a.Key); got.ParentKey != nil {
		t.Fatalf("parentKey = %v, want null", got.ParentKey)
	}
}

// An unknown parent rejects the whole call: the title in the same call is not
// saved either.
func TestSaveIssueUnknownParentRejected(t *testing.T) {
	e := newEnv(t)
	uid := e.user()
	w := e.workspace(uid)
	ctx := e.ctxFor(uid, w.ID)

	is := saveIssue(t, e, ctx, map[string]any{"title": "original", "state": "In Progress"})

	out, isErr := e.call(ctx, "save_issue", map[string]any{"id": is.Key, "title": "changed", "parent": "NOPE-999"})
	if !isErr || !strings.Contains(out, "invalid_parent") {
		t.Fatalf("unknown parent: err=%v %s", isErr, out)
	}
	if got := readIssue(t, e, ctx, is.Key); got.Title != "original" || got.ParentKey != nil {
		t.Fatalf("issue = %+v, want it untouched", got)
	}
}
