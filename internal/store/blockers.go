package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/johnreginald/donewhen/internal/models"
)

// Blocker is a ticket on either end of a "blocked by" link.
type Blocker struct {
	models.IssueLink
	State    string `json:"state,omitempty"`
	Category string `json:"category,omitempty"`
	// Done: no longer in the way — Done or Canceled.
	Done bool `json:"done"`
}

// BlockLink is one "blocked by" edge touching a workspace.
type BlockLink struct {
	IssueID   string           `json:"issueId"`
	BlockerID string           `json:"blockerId"`
	Done      bool             `json:"done"`
	Issue     models.IssueLink `json:"issue"`
	Blocker   models.IssueLink `json:"blocker"`
}

func (s *Store) listLinked(ctx context.Context, wsID, issueID, other, self string, visible []string) ([]Blocker, error) {
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT `+linkFields("b", "w")+`,
			CASE WHEN w.id = ANY($2::uuid[]) THEN st.name ELSE '' END,
			CASE WHEN w.id = ANY($2::uuid[]) THEN st.category ELSE '' END,
			st.category IN ('completed', 'canceled')
		FROM issue_blockers ib
		JOIN issues src ON src.id = ib.%s
		JOIN issues b ON b.id = ib.%s
		JOIN workspaces w ON w.id = b.workspace_id
		JOIN workflow_states st ON st.id = b.state_id
		WHERE src.id = $1 AND src.workspace_id = $3
		ORDER BY (w.id = $3) DESC, w.slug, b.number`, self, other), issueID, linkScope(wsID, visible), wsID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Blocker{}
	for rows.Next() {
		var b Blocker
		if err := rows.Scan(append(linkDest(&b.IssueLink), &b.State, &b.Category, &b.Done)...); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ListBlockers lists the tickets that block an issue.
func (s *Store) ListBlockers(ctx context.Context, wsID, issueID string, visible ...string) ([]Blocker, error) {
	return s.listLinked(ctx, wsID, issueID, "blocker_id", "issue_id", visible)
}

// ListBlocking lists the tickets an issue blocks.
func (s *Store) ListBlocking(ctx context.Context, wsID, issueID string, visible ...string) ([]Blocker, error) {
	return s.listLinked(ctx, wsID, issueID, "issue_id", "blocker_id", visible)
}

// ListBlockLinks lists edges with an issue or a blocker in the workspace.
func (s *Store) ListBlockLinks(ctx context.Context, wsID string, visible ...string) ([]BlockLink, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT st.category IN ('completed', 'canceled'), `+linkFields("i", "iw")+`, `+linkFields("b", "bw")+`
		FROM issue_blockers ib
		JOIN issues i ON i.id = ib.issue_id
		JOIN workspaces iw ON iw.id = i.workspace_id
		JOIN issues b ON b.id = ib.blocker_id
		JOIN workspaces bw ON bw.id = b.workspace_id
		JOIN workflow_states st ON st.id = b.state_id
		WHERE i.workspace_id = $1 OR b.workspace_id = $1
		ORDER BY (bw.id = $1) DESC, bw.slug, b.number, iw.slug, i.number`, wsID, linkScope(wsID, visible))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BlockLink{}
	for rows.Next() {
		var l BlockLink
		if err := rows.Scan(append(append([]any{&l.Done}, linkDest(&l.Issue)...), linkDest(&l.Blocker)...)...); err != nil {
			return nil, err
		}
		l.IssueID, l.BlockerID = l.Issue.ID, l.Blocker.ID
		out = append(out, l)
	}
	return out, rows.Err()
}

// Blocker writes share a transaction lock across workspaces, so two concurrent
// writes cannot each miss the other's edge during the cycle check.
func lockBlockers(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('issue_blockers'))`)
	return err
}

// SetBlockers replaces the blocker list for a trusted store caller.
func (s *Store) SetBlockers(ctx context.Context, wsID, issueID string, refs []string) ([]Blocker, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err := lockBlockers(ctx, tx); err != nil {
		return nil, err
	}
	var id, key string
	err = tx.QueryRow(ctx, `SELECT id, key FROM issues WHERE id::text = $1 AND workspace_id = $2 FOR NO KEY UPDATE`,
		issueID, wsID).Scan(&id, &key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := setIssueLinksTx(ctx, tx, wsID, id, key, refs, nil, true); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.ListBlockers(ctx, wsID, id)
}

// dependsOn reports whether from waits on to, directly or through others.
func dependsOn(ctx context.Context, tx pgx.Tx, from, to string) (bool, error) {
	var found bool
	err := tx.QueryRow(ctx, `
		WITH RECURSIVE up(id) AS (
			SELECT blocker_id FROM issue_blockers WHERE issue_id = $1
			UNION
			SELECT ib.blocker_id FROM issue_blockers ib JOIN up ON ib.issue_id = up.id
		)
		SELECT EXISTS (SELECT 1 FROM up WHERE id = $2)`, from, to).Scan(&found)
	return found, err
}

func checkReadyBlockers(ctx context.Context, tx pgx.Tx, issueID, stateID string) error {
	var keys []string
	if err := tx.QueryRow(ctx, `SELECT ARRAY(
		SELECT b.key FROM issue_blockers ib
		JOIN issues b ON b.id = ib.blocker_id
		JOIN workflow_states bs ON bs.id = b.state_id
		JOIN workflow_states target ON target.id = $2
		WHERE ib.issue_id = $1 AND lower(target.name) = 'ready'
		  AND bs.category NOT IN ('completed', 'canceled')
		ORDER BY b.key)`, issueID, stateID).Scan(&keys); err != nil {
		return err
	}
	if len(keys) != 0 {
		return fmt.Errorf("%w: open_blockers: cannot move to Ready while waiting on %s", ErrConflict, strings.Join(keys, ", "))
	}
	return nil
}

// LinkedWorkspaces finds the other boards whose issue links may need a refresh.
func (s *Store) LinkedWorkspaces(ctx context.Context, wsID, issueID string) ([]string, error) {
	var ids []string
	err := s.pool.QueryRow(ctx, `
		WITH src AS (SELECT id FROM issues WHERE id = $1 AND workspace_id = $2)
		SELECT ARRAY(
			SELECT i.workspace_id FROM issue_blockers ib
			JOIN src ON src.id = ib.blocker_id JOIN issues i ON i.id = ib.issue_id
			WHERE i.workspace_id <> $2
			UNION
			SELECT i.workspace_id FROM issue_blockers ib
			JOIN src ON src.id = ib.issue_id JOIN issues i ON i.id = ib.blocker_id
			WHERE i.workspace_id <> $2
			UNION
			SELECT i.workspace_id FROM issue_references ir
			JOIN src ON src.id = ir.reference_id JOIN issues i ON i.id = ir.issue_id
			WHERE i.workspace_id <> $2
		)`, issueID, wsID).Scan(&ids)
	return ids, err
}
