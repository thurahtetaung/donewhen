package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/johnreginald/donewhen/internal/auth"
	"github.com/johnreginald/donewhen/internal/config"
	"github.com/johnreginald/donewhen/internal/events"
	"github.com/johnreginald/donewhen/internal/models"
	"github.com/johnreginald/donewhen/internal/store"
)

func attributionResponse[T any](t *testing.T, w *httptest.ResponseRecorder, status int) T {
	t.Helper()
	var value T
	if w.Code != status {
		t.Fatalf("HTTP %d, want %d: %s", w.Code, status, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return value
}

func assertSnapshot(t *testing.T, got models.ActorSnapshot, name, detail string) {
	t.Helper()
	var want models.ActorSnapshot
	if name != "" {
		want.ActorName = &name
	}
	if detail != "" {
		want.ActorDetail = &detail
	}
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.Marshal(got)
		t.Fatalf("attribution = %s, want name %q and detail %q", gotJSON, name, detail)
	}
}

func TestActorAttributionAcrossTokenChanges(t *testing.T) {
	e := newEnv(t, config.Config{})
	owner, email := e.user("")
	ws := e.workspace(owner)
	asOwner := browser(e.session(owner))
	onWorkspace := header(auth.WorkspaceHeader, ws.ID)
	ctx := context.Background()
	mint := func(name string) (store.APIToken, reqOpt) {
		t.Helper()
		result := attributionResponse[struct {
			Token  store.APIToken `json:"token"`
			Secret string         `json:"secret"`
		}](t, e.do("POST", "/api/tokens", map[string]string{"name": name, "workspace": ws.ID}, asOwner), http.StatusCreated)
		return result.Token, bearer(result.Secret)
	}
	shared, asShared := mint("  dev-server-hoardr  ")
	_, asBuilder := mint("builder")
	issue := attributionResponse[models.Issue](t, e.do("POST", "/api/issues",
		map[string]string{"title": "Attribution", "stateName": "In Progress"}, asOwner, onWorkspace), http.StatusCreated)
	path := "/api/issues/" + issue.Key

	post := func(body, kind, name, detail string, opts ...reqOpt) {
		t.Helper()
		c := attributionResponse[models.Comment](t,
			e.do("POST", path+"/comments", map[string]string{"bodyMd": body}, opts...), http.StatusCreated)
		if c.Actor != kind {
			t.Fatalf("actor = %q, want %q", c.Actor, kind)
		}
		assertSnapshot(t, c.ActorSnapshot, name, detail)
	}
	post("first", auth.ActorAI, "dev-server-hoardr", "claude-code", asShared, header(auth.ActorDetailHeader, "  claude-code  "))
	post("second", auth.ActorAI, "dev-server-hoardr", "codex", asShared, header(auth.ActorDetailHeader, "codex"))
	post("other token", auth.ActorAI, "builder", "claude-code/gpt-6", asBuilder, header(auth.ActorDetailHeader, "claude-code/gpt-6"))
	post("owner", auth.ActorHuman, email, "", asOwner, onWorkspace, header(auth.ActorDetailHeader, "ignored"))
	post("too long", auth.ActorAI, "dev-server-hoardr", "", asShared, header(auth.ActorDetailHeader, strings.Repeat("x", 33)))
	post("markup", auth.ActorAI, "dev-server-hoardr", "", asShared, header(auth.ActorDetailHeader, "<b>label</b>"))
	post("no declaration", auth.ActorAI, "dev-server-hoardr", "", asShared)

	// A read with a declaration leaves the recorded snapshots alone.
	before := attributionResponse[[]models.Comment](t,
		e.do("GET", path+"/comments", nil, asShared, header(auth.ActorDetailHeader, "read-only")), http.StatusOK)
	tokenPath := "/api/tokens/" + shared.ID
	rename := map[string]string{"name": "  build-box  "}
	attributionResponse[map[string]string](t, e.do("PATCH", tokenPath, rename, asShared), http.StatusForbidden)
	other, _ := e.user("")
	attributionResponse[map[string]string](t, e.do("PATCH", tokenPath, rename, browser(e.session(other))), http.StatusNotFound)
	for _, name := range []string{"  ", "<b>box</b>", strings.Repeat("界", 25)} {
		attributionResponse[map[string]string](t, e.do("PATCH", tokenPath, map[string]string{"name": name}, asOwner), http.StatusBadRequest)
	}
	for _, name := range []string{"<box>", strings.Repeat("界", 25)} {
		attributionResponse[map[string]string](t, e.do("POST", "/api/tokens", map[string]string{"name": name}, asOwner), http.StatusBadRequest)
	}
	updated := attributionResponse[store.APIToken](t, e.do("PATCH", tokenPath, rename, asOwner), http.StatusOK)
	if updated.Name != "build-box" || updated.LastUsedAt == nil || updated.WorkspaceID == nil || *updated.WorkspaceID != ws.ID {
		t.Fatalf("renamed token = %+v", updated)
	}
	post("after rename", auth.ActorAI, "build-box", "", asShared)
	tokens := attributionResponse[[]store.APIToken](t, e.do("GET", "/api/tokens", nil, asOwner), http.StatusOK)
	if len(tokens) != 2 || tokens[0].ID != shared.ID || tokens[0].Name != "build-box" || tokens[0].LastUsedAt == nil {
		t.Fatalf("token list = %+v", tokens)
	}

	sub := e.srv.bus.Subscribe(ws.ID)
	defer sub.Close()
	attributionResponse[models.Issue](t, e.do("PATCH", path,
		map[string]string{"stateName": "Blocked", "blockedReason": "Waiting"},
		asShared, header(auth.ActorDetailHeader, "codex")), http.StatusOK)
	select {
	case event := <-sub.Events:
		if event.Type != events.IssueStateChanged || event.Actor != auth.ActorAI {
			t.Fatalf("unexpected event: %+v", event)
		}
		assertSnapshot(t, event.ActorSnapshot, "build-box", "codex")
	default:
		t.Fatal("missing state change event")
	}
	blocked := attributionResponse[[]models.BlockedItem](t, e.do("GET", "/api/blocked", nil, asOwner, onWorkspace), http.StatusOK)
	if len(blocked) != 1 {
		t.Fatalf("blocked items = %v", blocked)
	}
	assertSnapshot(t, blocked[0].ActorSnapshot, "build-box", "codex")
	attributionResponse[map[string]string](t, e.do("DELETE", tokenPath, nil, asOwner), http.StatusOK)
	attributionResponse[map[string]string](t, e.do("GET", path+"/comments", nil, asShared), http.StatusUnauthorized)

	if _, err := e.pool.Exec(ctx, `INSERT INTO comments (issue_id, body_md, actor) VALUES ($1,'historical','ai')`, issue.ID); err != nil {
		t.Fatal(err)
	}
	after := attributionResponse[[]models.Comment](t, e.do("GET", path+"/comments", nil, asOwner, onWorkspace), http.StatusOK)
	if len(after) != len(before)+3 || !reflect.DeepEqual(after[:len(before)], before) {
		t.Fatalf("comment history changed after rename or revoke: %v", after)
	}
	assertSnapshot(t, after[len(before)].ActorSnapshot, "build-box", "")
	assertSnapshot(t, after[len(before)+1].ActorSnapshot, "build-box", "codex")
	assertSnapshot(t, after[len(before)+2].ActorSnapshot, "", "")

	activity := attributionResponse[[]models.Activity](t, e.do("GET", path+"/activity", nil, asOwner, onWorkspace), http.StatusOK)
	byBody := make(map[string]models.Activity)
	for _, row := range activity {
		switch row.Kind {
		case "commented":
			byBody[row.Detail] = row
		case "state_changed":
			assertSnapshot(t, row.ActorSnapshot, "build-box", "codex")
		}
	}
	for _, c := range after[:len(before)+1] {
		row := byBody[c.BodyMD]
		if row.Actor != c.Actor || !reflect.DeepEqual(row.ActorSnapshot, c.ActorSnapshot) {
			t.Errorf("activity attribution differs from comment %q", c.BodyMD)
		}
	}
}
