package store

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/johnreginald/donewhen/internal/models"
)

// MaxBlockedReason is the longest reason a move to Blocked may carry.
const MaxBlockedReason = 500

// ErrReasonRequired refuses a move to Blocked that does not say why. It wraps
// ErrInvalid, so a caller that only knows ErrInvalid still gets the message.
var ErrReasonRequired = invalid("a reason (1-%d characters) is required when moving to Blocked", MaxBlockedReason)

// CheckBlockedReason trims a reason and says whether it is acceptable.
func CheckBlockedReason(raw string) (string, error) {
	r := strings.TrimSpace(raw)
	if r == "" || utf8.RuneCountInString(r) > MaxBlockedReason {
		return "", ErrReasonRequired
	}
	return r, nil
}

// blockedReasonTx runs inside UpdateIssue when the issue changes state. It does
// nothing unless the target state is Blocked; then it requires a reason and
// stores it as a blocked_reason comment in the same transaction as the move.
func (s *Store) blockedReasonTx(ctx context.Context, tx pgx.Tx, issueID, stateID, reason, actor string) error {
	var name string
	if err := tx.QueryRow(ctx, `SELECT name FROM workflow_states WHERE id=$1`, stateID).Scan(&name); err != nil {
		return err
	}
	if !strings.EqualFold(name, "Blocked") {
		return nil
	}
	r, err := CheckBlockedReason(reason)
	if err != nil {
		return err
	}
	if actor == "" {
		actor = "human"
	}
	snapshot := actorSnapshotFrom(ctx)
	_, err = tx.Exec(ctx,
		`INSERT INTO comments (issue_id, body_md, actor, kind, actor_name, actor_detail)
		 VALUES ($1,$2,$3,'blocked_reason',$4,$5)`,
		issueID, r, actor, snapshot.ActorName, snapshot.ActorDetail)
	return err
}

// ListBlocked returns every Blocked issue in the workspace, oldest blocked
// first, with the reason it was given, the name of the actor who moved it and
// the issues it still waits on.
func (s *Store) ListBlocked(ctx context.Context, wsID string, visible ...string) ([]models.BlockedItem, error) {
	const lastMove = `SELECT %s FROM activity a
		WHERE a.issue_id = i.id AND a.kind = 'state_changed' AND a.to_val = 'Blocked'
		ORDER BY a.created_at DESC LIMIT 1`
	rows, err := s.pool.Query(ctx, `
		SELECT `+issueCols+`,
			coalesce((`+strings.Replace(lastMove, "%s", "a.created_at", 1)+`), i.updated_at) AS since,
			coalesce((`+strings.Replace(lastMove, "%s", "a.actor", 1)+`), 'human') AS actor,
			(`+strings.Replace(lastMove, "%s", "a.actor_name", 1)+`) AS actor_name,
			(`+strings.Replace(lastMove, "%s", "a.actor_detail", 1)+`) AS actor_detail,
			coalesce((SELECT c.body_md FROM comments c
				WHERE c.issue_id = i.id AND c.kind = 'blocked_reason'
				ORDER BY c.created_at DESC LIMIT 1), '') AS reason
		`+issueFrom+`
		WHERE i.workspace_id = $1
		  AND i.state_id IN (SELECT id FROM workflow_states WHERE workspace_id = $1 AND lower(name) = 'blocked')
		ORDER BY since ASC`, wsID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []models.BlockedItem
	var issues []models.Issue
	for rows.Next() {
		var is models.Issue
		var since time.Time
		var actor, reason string
		var actorName, actorDetail *string
		if err := rows.Scan(append(issueDest(&is), &since, &actor, &actorName, &actorDetail, &reason)...); err != nil {
			return nil, err
		}
		issues = append(issues, is)
		item := models.BlockedItem{Issue: is, Reason: reason, Since: since, Actor: actor}
		item.ActorName = actorName
		item.ActorDetail = actorDetail
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if _, err := s.attachLabels(ctx, issues); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return items, nil
	}
	links, err := s.ListBlockLinks(ctx, wsID, visible...)
	if err != nil {
		return nil, err
	}
	waiting := make(map[string][]models.IssueLink)
	for _, link := range links {
		if !link.Done {
			waiting[link.IssueID] = append(waiting[link.IssueID], link.Blocker)
		}
	}
	for i := range items {
		items[i].Issue = issues[i]
		items[i].WaitingOnLinks = append([]models.IssueLink{}, waiting[items[i].ID]...)
		items[i].WaitingOn = make([]string, 0, len(items[i].WaitingOnLinks))
		for _, link := range items[i].WaitingOnLinks {
			items[i].WaitingOn = append(items[i].WaitingOn, link.Key)
		}
	}
	return items, nil
}
