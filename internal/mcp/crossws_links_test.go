package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/johnreginald/donewhen/internal/store"
)

func TestSaveIssueWithCrossWorkspaceLinks(t *testing.T) {
	e := newEnv(t)
	uid := e.user()
	a, b := e.workspace(uid), e.workspace(uid)
	ctx := e.ctxFor(uid, "")
	pinned := e.ctxFor(uid, a.ID)
	target := e.issue(a.ID, "dependent")
	local := e.issue(a.ID, "same workspace")
	foreign := e.issue(b.ID, "foreign blocker title")
	qualified := b.Slug + "/" + foreign

	out, isErr := e.call(ctx, "save_issue", map[string]any{
		"id": target, "blockedBy": []string{local, foreign}, "references": []string{qualified},
	})
	var data struct {
		QualifiedKey string `json:"qualifiedKey"`
		store.IssueRelations
	}
	if isErr || json.Unmarshal([]byte(out), &data) != nil || data.QualifiedKey != a.Slug+"/"+target ||
		len(data.BlockedBy) != 2 || data.BlockedBy[1].QualifiedKey != qualified || data.BlockedBy[1].Title != "foreign blocker title" ||
		len(data.References) != 1 || data.References[0].QualifiedKey != qualified {
		t.Fatalf("save_issue: %s", out)
	}

	out, isErr = e.call(ctx, "get_issue", map[string]any{"id": qualified})
	if isErr || !strings.Contains(out, `"blocking":[`) || !strings.Contains(out, a.Slug+"/"+target) {
		t.Fatalf("reverse blocker from qualified get_issue: %s", out)
	}
	data.IssueRelations = store.IssueRelations{}
	out, isErr = e.call(pinned, "get_issue", map[string]any{"id": target})
	if isErr || json.Unmarshal([]byte(out), &data) != nil || len(data.BlockedBy) != 2 ||
		!data.BlockedBy[1].NoAccess || !data.References[0].NoAccess || strings.Contains(out, "foreign blocker title") {
		t.Fatalf("pinned get_issue: %s", out)
	}

	for _, tc := range []struct {
		ctxPinned bool
		args      map[string]any
		want      []string
	}{
		{false, map[string]any{"id": target, "title": "rejected", "blockedBy": []string{"NOPE-999"}}, []string{`no ticket "NOPE-999"`}},
		{true, map[string]any{"id": local, "blockedBy": []string{foreign}}, []string{foreign, b.Slug, "no access"}},
		{true, map[string]any{"id": local, "references": []string{foreign}}, []string{foreign, b.Slug, "no access"}},
		{true, map[string]any{"id": target, "state": "Ready"}, []string{"open_blockers", foreign}},
		{false, map[string]any{"id": foreign, "blockedBy": []string{target}}, []string{"block both forever", foreign, target}},
	} {
		caller := ctx
		if tc.ctxPinned {
			caller = pinned
		}
		out, isErr = e.call(caller, "save_issue", tc.args)
		if !isErr || strings.Contains(out, "foreign blocker title") || strings.Contains(out, "in this workspace") {
			t.Fatalf("save_issue(%v): %s", tc.args, out)
		}
		for _, want := range tc.want {
			if !strings.Contains(out, want) {
				t.Fatalf("save_issue(%v): %q missing %q", tc.args, out, want)
			}
		}
	}
	out, isErr = e.call(pinned, "save_issue", map[string]any{"id": target, "state": "Ready", "blockedBy": []string{}})
	var after struct {
		Title string `json:"title"`
		store.IssueRelations
	}
	if isErr || json.Unmarshal([]byte(out), &after) != nil || after.Title != "dependent" ||
		len(after.BlockedBy) != 0 || len(after.References) != 1 || !after.References[0].NoAccess {
		t.Fatalf("moving to Ready with only a soft reference: %s", out)
	}
	out, isErr = e.call(ctx, "list_issues", nil)
	if isErr || !strings.Contains(out, a.Slug+"/"+target) || !strings.Contains(out, qualified) {
		t.Fatalf("list_issues qualified keys: %s", out)
	}
}
