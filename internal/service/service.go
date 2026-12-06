// Package service wraps the store with domain-event emission so that every
// issue mutation — whether it comes from the REST API or the MCP server —
// publishes the same events to the bus (SSE + Web Push).
//
// Like the store, every method takes an explicit workspace id: the event a
// mutation publishes carries it, which is what keeps one workspace's live
// updates out of another's board.
package service

import (
	"context"
	"log"

	"github.com/johnreginald/donewhen/internal/events"
	"github.com/johnreginald/donewhen/internal/models"
	"github.com/johnreginald/donewhen/internal/store"
)

type Service struct {
	Store *store.Store
	Bus   *events.Bus
}

func New(s *store.Store, bus *events.Bus) *Service {
	return &Service{Store: s, Bus: bus}
}

func (s *Service) statePtr(ctx context.Context, wsID, id string) *models.WorkflowState {
	if id == "" {
		return nil
	}
	st, err := s.Store.GetState(ctx, wsID, id)
	if err != nil {
		return nil
	}
	return &st
}

func (s *Service) stateName(ctx context.Context, wsID, id string) string {
	if st := s.statePtr(ctx, wsID, id); st != nil {
		return st.Name
	}
	return ""
}

// logActivity writes one timeline entry, best-effort (never fails the caller).
// Only for entries that have no transaction of their own; changes to an issue
// are written by the store inside the change's transaction.
func (s *Service) logActivity(ctx context.Context, wsID string, a models.Activity) {
	_ = s.Store.RecordActivity(ctx, wsID, a)
}

// CreateIssue persists a new issue and publishes issue.created.
func (s *Service) CreateIssue(ctx context.Context, wsID string, in store.IssueInput, actor string) (models.Issue, error) {
	var gate store.GateOutcome
	in.ForceGate = in.ForceGate && actor != "ai" // AI callers never force
	in.GateOut = &gate
	in.Actor = actor
	snapshot, err := s.Store.SnapshotActor(ctx, wsID, actor)
	if err != nil {
		return models.Issue{}, err
	}
	is, err := s.Store.CreateIssue(store.WithActorSnapshot(ctx, snapshot), wsID, in)
	if err != nil {
		return is, err
	}
	s.Bus.Publish(events.Event{
		Type:          events.IssueCreated,
		WorkspaceID:   wsID,
		Actor:         actor,
		ActorSnapshot: snapshot,
		Issue:         &is,
		To:            s.statePtr(ctx, wsID, is.StateID),
	})
	if len(in.BlockedBy) != 0 {
		s.publishLinkChanges(wsID, is.ID, actor, true, s.linkedWorkspaces(ctx, wsID, is.ID))
	}
	return is, nil
}

// UpdateIssue applies a patch and publishes issue.state_changed when the state
// moved, otherwise issue.updated.
func (s *Service) UpdateIssue(ctx context.Context, wsID, id string, p store.IssuePatch, actor string) (models.Issue, error) {
	var before models.Issue // read inside the update transaction, under the row lock
	var gate store.GateOutcome
	p.ForceGate = p.ForceGate && actor != "ai" // AI callers never force
	p.GateOut = &gate
	p.BeforeOut = &before
	p.Actor = actor
	var linkedBefore []string
	if p.BlockedBy != nil {
		linkedBefore = s.linkedWorkspaces(ctx, wsID, id)
	}
	snapshot, err := s.Store.SnapshotActor(ctx, wsID, actor)
	if err != nil {
		return models.Issue{}, err
	}
	is, err := s.Store.UpdateIssue(store.WithActorSnapshot(ctx, snapshot), wsID, id, p)
	if err != nil {
		return is, err
	}
	if before.StateID != is.StateID {
		s.Bus.Publish(events.Event{
			Type:          events.IssueStateChanged,
			WorkspaceID:   wsID,
			Actor:         actor,
			ActorSnapshot: snapshot,
			Issue:         &is,
			From:          s.statePtr(ctx, wsID, before.StateID),
			To:            s.statePtr(ctx, wsID, is.StateID),
		})
	} else {
		s.Bus.Publish(events.Event{
			Type:          events.IssueUpdated,
			WorkspaceID:   wsID,
			Actor:         actor,
			ActorSnapshot: snapshot,
			Issue:         &is,
		})
	}
	if p.BlockedBy != nil || before.StateID != is.StateID || before.Title != is.Title {
		s.publishLinkChanges(wsID, id, actor, p.BlockedBy != nil, append(linkedBefore, s.linkedWorkspaces(ctx, wsID, id)...))
	}
	return is, nil
}

func (s *Service) linkedWorkspaces(ctx context.Context, wsID, issueID string) []string {
	ids, err := s.Store.LinkedWorkspaces(ctx, wsID, issueID)
	if err != nil {
		log.Printf("issue links: %v", err)
	}
	return ids
}

func (s *Service) publishLinkChanges(wsID, issueID, actor string, local bool, others []string) {
	if local {
		s.Bus.Publish(events.Event{Type: events.IssueBlockers, WorkspaceID: wsID, IssueID: issueID, Actor: actor})
	}
	seen := make(map[string]bool)
	for _, id := range others {
		if !seen[id] {
			// Other boards only need to refetch their link summaries.
			s.Bus.Publish(events.Event{Type: events.IssueBlockers, WorkspaceID: id})
			seen[id] = true
		}
	}
}

// IssueChanged publishes issue.updated with a fresh read, for edits made
// outside UpdateIssue (like criteria) that change what a card shows.
func (s *Service) IssueChanged(ctx context.Context, wsID, issueID, actor string) {
	is, err := s.Store.GetIssue(ctx, wsID, issueID)
	if err != nil {
		return
	}
	snapshot, _ := s.Store.SnapshotActor(ctx, wsID, actor)
	s.Bus.Publish(events.Event{
		Type:          events.IssueUpdated,
		WorkspaceID:   wsID,
		Actor:         actor,
		ActorSnapshot: snapshot,
		Issue:         &is,
	})
}

// DeleteIssue removes an issue and publishes issue.deleted.
func (s *Service) DeleteIssue(ctx context.Context, wsID, id string, actor string) error {
	before, _ := s.Store.GetIssue(ctx, wsID, id) // snapshot for the record
	linked := s.linkedWorkspaces(ctx, wsID, id)
	if err := s.Store.DeleteIssue(ctx, wsID, id); err != nil {
		return err
	}
	snapshot, _ := s.Store.SnapshotActor(ctx, wsID, actor)
	s.Bus.Publish(events.Event{
		Type: events.IssueDeleted, WorkspaceID: wsID, Actor: actor, ActorSnapshot: snapshot, IssueID: id,
	})
	s.publishLinkChanges(wsID, id, actor, false, linked)
	s.logActivity(ctx, wsID, models.Activity{
		IssueKey: before.Key, IssueTitle: before.Title, Actor: actor, ActorSnapshot: snapshot, Kind: "deleted",
	})
	return nil
}

// AddComment stores a comment and publishes comment.added.
func (s *Service) AddComment(ctx context.Context, wsID, issueID, body, actor string) (models.Comment, error) {
	c, err := s.Store.CreateComment(ctx, wsID, issueID, body, actor)
	if err != nil {
		return c, err
	}
	is, err := s.Store.GetIssue(ctx, wsID, issueID)
	if err == nil {
		s.Bus.Publish(events.Event{
			Type:          events.CommentAdded,
			WorkspaceID:   wsID,
			Actor:         c.Actor,
			ActorSnapshot: c.ActorSnapshot,
			Issue:         &is,
			Comment:       &c,
		})
	}
	return c, nil
}
