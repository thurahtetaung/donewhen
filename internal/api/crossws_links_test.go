package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/johnreginald/donewhen/internal/config"
	"github.com/johnreginald/donewhen/internal/models"
	"github.com/johnreginald/donewhen/internal/store"
)

func TestCrossWorkspaceLinkDisclosureAndReady(t *testing.T) {
	e := newEnv(t, config.Config{})
	owner, _ := e.user("")
	a, b := e.workspace(owner), e.workspace(owner)
	session := browser(e.session(owner))
	wsA, wsB := header("X-Workspace", a.ID), header("X-Workspace", b.ID)
	pinned := bearer(e.token(owner, a.ID))

	create := func(title, body string, opts ...reqOpt) models.Issue {
		t.Helper()
		w := e.do("POST", "/api/issues", map[string]any{"title": title, "descriptionMd": body, "stateName": "Backlog"}, opts...)
		var issue models.Issue
		if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &issue) != nil {
			t.Fatalf("create: %d %s", w.Code, w.Body.String())
		}
		return issue
	}
	const secretTitle, secretBody = "confidential title", "confidential body"
	foreign := create(secretTitle, secretBody, session, wsB)
	local := create("local", "See "+foreign.Key, session, wsA)
	path := "/api/issues/" + local.Key

	qualified := b.Slug + "/" + foreign.Key
	if w := e.do("PATCH", path, map[string]any{"blockedBy": []string{foreign.Key}, "references": []string{qualified}}, session, wsA); w.Code != 200 {
		t.Fatalf("set links: %d %s", w.Code, w.Body.String())
	}
	if w := e.do("GET", path+"/blockers", nil, session, wsA); w.Code != 200 || !strings.Contains(w.Body.String(), secretTitle) || strings.Contains(w.Body.String(), secretBody) {
		t.Fatalf("visible summaries: %d %s", w.Code, w.Body.String())
	}
	var relations store.IssueRelations
	w := e.do("GET", path+"/blockers", nil, pinned)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &relations) != nil ||
		len(relations.BlockedBy) != 1 || len(relations.References) != 1 ||
		!relations.BlockedBy[0].NoAccess || relations.BlockedBy[0].Done || !relations.References[0].NoAccess ||
		relations.BlockedBy[0].QualifiedKey != qualified || relations.References[0].QualifiedKey != qualified ||
		strings.Contains(w.Body.String(), secretTitle) || strings.Contains(w.Body.String(), secretBody) {
		t.Fatalf("pinned relation summaries: %d %s", w.Code, w.Body.String())
	}

	for _, opts := range [][]reqOpt{{session, wsA}, {pinned}} {
		w := e.do("POST", "/api/issue-links/resolve", map[string]any{"keys": []string{foreign.Key, qualified, "NOPE-8"}}, opts...)
		var links map[string]models.IssueLink
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &links) != nil ||
			len(links) != 2 || links[foreign.Key].QualifiedKey != qualified || links[qualified] != links[foreign.Key] ||
			links[foreign.Key].NoAccess != (len(opts) == 1) || strings.Contains(w.Body.String(), secretBody) ||
			strings.Contains(w.Body.String(), secretTitle) != (len(opts) == 2) {
			t.Fatalf("resolve prose keys: %d %s", w.Code, w.Body.String())
		}
	}

	if w := e.do("GET", "/api/issues/"+foreign.Key, nil, session, wsA); w.Code != 200 || !strings.Contains(w.Body.String(), secretTitle) {
		t.Fatalf("follow link from other workspace: %d %s", w.Code, w.Body.String())
	}
	if w := e.do("GET", "/api/issues/"+foreign.Key, nil, pinned); w.Code != 404 ||
		!strings.Contains(w.Body.String(), b.Slug) || !strings.Contains(w.Body.String(), "no access") ||
		strings.Contains(w.Body.String(), secretTitle) || strings.Contains(w.Body.String(), secretBody) {
		t.Fatalf("follow hidden link: %d %s", w.Code, w.Body.String())
	}
	for _, opts := range [][]reqOpt{{session, wsA}, {session, wsB}, {pinned}} {
		w := e.do("GET", "/api/blockers", nil, opts...)
		var edges []store.BlockLink
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &edges) != nil || len(edges) != 1 ||
			edges[0].Issue.Key != local.Key || edges[0].Blocker.Key != foreign.Key || edges[0].Done ||
			edges[0].Blocker.NoAccess != (len(opts) == 1) || strings.Contains(w.Body.String(), secretTitle) != (len(opts) == 2) ||
			strings.Contains(w.Body.String(), secretBody) {
			t.Fatalf("board edges: %d %s", w.Code, w.Body.String())
		}
	}

	if w := e.do("PATCH", path, map[string]any{"stateName": "Blocked", "blockedReason": "waiting for a dependency"}, pinned); w.Code != 200 {
		t.Fatalf("move to Blocked: %d %s", w.Code, w.Body.String())
	}
	w = e.do("GET", "/api/blocked", nil, pinned)
	var items []models.BlockedItem
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &items) != nil || len(items) != 1 ||
		len(items[0].WaitingOnLinks) != 1 || !items[0].WaitingOnLinks[0].NoAccess ||
		items[0].WaitingOnLinks[0].Key != foreign.Key || strings.Contains(w.Body.String(), secretTitle) {
		t.Fatalf("hidden blocker on Blocked page: %d %s", w.Code, w.Body.String())
	}
	if w := e.do("POST", path+"/move", map[string]any{"state": "Ready"}, pinned); w.Code != 409 ||
		!strings.Contains(w.Body.String(), foreign.Key) || strings.Contains(w.Body.String(), secretTitle) {
		t.Fatalf("pinned board move to Ready: %d %s", w.Code, w.Body.String())
	}
	// Atomically clearing the hard blocker permits Ready while the open reference stays.
	if w := e.do("PATCH", path, map[string]any{"stateName": "Ready", "blockedBy": []string{}}, pinned); w.Code != 200 {
		t.Fatalf("open reference prevented Ready: %d %s", w.Code, w.Body.String())
	}
}
