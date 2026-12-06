package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/johnreginald/donewhen/internal/auth"
	"github.com/johnreginald/donewhen/internal/config"
	"github.com/johnreginald/donewhen/internal/events"
	"github.com/johnreginald/donewhen/internal/models"
	"github.com/johnreginald/donewhen/internal/service"
)

func decodeToolResult[T any](t *testing.T, raw string) T {
	t.Helper()
	var out T
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("decode tool result %q: %v", raw, err)
	}
	return out
}

func TestMCPWriteAttribution(t *testing.T) {
	e := newEnv(t)
	userID := e.user()
	ws := e.workspace(userID)
	other := e.workspace(userID)
	const tokenName = "dev-server-hoardr"
	secret := auth.TokenPrefix + uniq()
	if _, err := e.store.CreateAPIToken(context.Background(), userID, tokenName, auth.HashToken(secret), &ws.ID); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(service.New(e.store, events.NewBus()), e.store, config.Config{})
	init := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{
		"jsonrpc":"2.0","id":1,"method":"initialize","params":{
			"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1"}
		}
	}`))
	init.Header.Set("Authorization", "Bearer "+secret)
	init.Header.Set("Content-Type", "application/json")
	init.Header.Set("Accept", "application/json, text/event-stream")
	session := httptest.NewRecorder()
	h.ServeHTTP(session, init)
	sessionID := session.Header().Get("Mcp-Session-Id")
	if session.Code != http.StatusOK || sessionID == "" {
		t.Fatalf("initialize returned %d: %s", session.Code, session.Body)
	}
	withSession := func(r *http.Request) { r.Header.Set("Mcp-Session-Id", sessionID) }
	call := func(name string, args map[string]any, options ...func(*http.Request)) string {
		t.Helper()
		failed, raw := callTool(t, h, secret, name, args, append(options, withSession)...)
		if failed {
			t.Fatalf("%s failed: %s", name, raw)
		}
		return raw
	}
	check := func(s models.ActorSnapshot, detail string) {
		t.Helper()
		if s.ActorName == nil || *s.ActorName != tokenName {
			t.Fatalf("want token name %q, got %+v", tokenName, s)
		}
		if detail == "" && s.ActorDetail != nil || detail != "" && (s.ActorDetail == nil || *s.ActorDetail != detail) {
			t.Fatalf("unexpected detail, want %q: %+v", detail, s)
		}
	}
	issue := decodeToolResult[models.Issue](t, call("save_issue", map[string]any{
		"title": "Attribution", "state": "In Progress", "agent": "  claude-code  ",
	}))
	for _, detail := range []string{"claude-code", "codex", ""} {
		args := map[string]any{"issueId": issue.Key, "body": "comment"}
		if detail != "" {
			args["agent"] = detail
		}
		comment := decodeToolResult[models.Comment](t, call("save_comment", args))
		check(comment.ActorSnapshot, detail)
	}
	call("save_comment", map[string]any{"issueId": issue.Key, "body": "header"}, func(r *http.Request) {
		r.Header.Set(auth.ActorDetailHeader, "claude-code/gpt-6")
	})
	if failed, raw := callTool(t, h, secret, "save_comment", map[string]any{
		"issueId": issue.Key, "body": "wrong workspace", "agent": "owner", "workspace": other.ID,
	}, withSession); !failed {
		t.Fatalf("pinned token wrote to another workspace: %s", raw)
	}
	comments := decodeToolResult[[]models.Comment](t, call("list_comments", map[string]any{"issueId": issue.Key, "agent": "ignored"}))
	wantDetails := []string{"claude-code", "codex", "", "claude-code/gpt-6"}
	if len(comments) != len(wantDetails) {
		t.Fatalf("comments = %v", comments)
	}
	for i, comment := range comments {
		check(comment.ActorSnapshot, wantDetails[i])
	}
	call("set_criteria", map[string]any{"issue": issue.Key, "items": []string{"complete"}})
	call("check_criterion", map[string]any{"issue": issue.Key, "index": 1, "agent": "codex"})
	call("save_issue", map[string]any{"id": issue.Key, "state": "Done", "agent": "codex"})
	doc := decodeToolResult[models.Document](t, call("save_document", map[string]any{
		"issue": issue.Key, "title": "Design", "agent": "claude-code",
	}))
	check(doc.ActorSnapshot, "claude-code")
	doc = decodeToolResult[models.Document](t, call("save_document", map[string]any{
		"id": doc.ID, "title": "Updated design", "agent": "codex",
	}))
	check(doc.ActorSnapshot, "claude-code")
	activity := decodeToolResult[[]models.Activity](t, call("get_activity", map[string]any{"issue": issue.Key}))
	wantKinds := map[string]string{
		"created": "claude-code", "criterion_checked": "codex", "state_changed": "codex",
		"artifact_written": "claude-code", "artifact_updated": "codex",
	}
	for _, row := range activity {
		if want, ok := wantKinds[row.Kind]; ok {
			check(row.ActorSnapshot, want)
			delete(wantKinds, row.Kind)
		}
	}
	if len(wantKinds) != 0 {
		t.Errorf("missing activity kinds: %v", wantKinds)
	}
}
