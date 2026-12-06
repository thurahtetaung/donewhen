package push

import (
	"strings"
	"testing"

	"github.com/johnreginald/donewhen/internal/events"
	"github.com/johnreginald/donewhen/internal/models"
)

func TestBuildNamesTheAIActor(t *testing.T) {
	n := &Notifier{}
	is := &models.Issue{ID: "i1", Key: "PP-1", Title: "Do it"}
	to := &models.WorkflowState{Name: "In Review"}

	p, ok := n.build(events.Event{Type: events.IssueStateChanged, Actor: "ai", Issue: is, To: to}, "Claude")
	if !ok || p.Title != "Claude moved PP-1 to In Review" {
		t.Fatalf("fallback move: ok=%v title=%q", ok, p.Title)
	}
	name, detail := "dev-server-hoardr", "codex"
	p, ok = n.build(events.Event{Type: events.IssueStateChanged, Actor: "ai", Issue: is, To: to,
		ActorSnapshot: models.ActorSnapshot{ActorName: &name, ActorDetail: &detail},
	}, "Clanker")
	if !ok || p.Title != "dev-server-hoardr moved PP-1 to In Review" || p.Body != is.Title {
		t.Fatalf("named move: ok=%v title=%q body=%q", ok, p.Title, p.Body)
	}
	p, _ = n.build(events.Event{Type: events.IssueStateChanged, Actor: "human", Issue: is, To: to}, "Claude")
	if !strings.Contains(p.Body, "moved by you") {
		t.Fatalf("human move: body=%q", p.Body)
	}
}

func TestBuildSkipsIssuesAPersonCreated(t *testing.T) {
	n := &Notifier{}
	is := &models.Issue{ID: "i1", Key: "PP-1", Title: "Do it"}

	if _, ok := n.build(events.Event{Type: events.IssueCreated, Actor: "human", Issue: is}, "Claude"); ok {
		t.Fatal("a human-created issue must not push")
	}
	p, ok := n.build(events.Event{Type: events.IssueCreated, Actor: "ai", Issue: is}, "Claude")
	if !ok || !strings.Contains(p.Body, "created by Claude") {
		t.Fatalf("ai create: ok=%v body=%q", ok, p.Body)
	}
}
