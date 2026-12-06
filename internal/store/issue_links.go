package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/johnreginald/donewhen/internal/models"
)

// IssueLocation identifies a ticket without reading its content.
type IssueLocation struct {
	ID          string
	Key         string
	WorkspaceID string
	Workspace   string
}

// IssueLocation looks in the current workspace first, then across workspaces.
// Callers must check access before reading the returned ticket's content.
func (s *Store) IssueLocation(ctx context.Context, workspaceID, ref string) (IssueLocation, error) {
	return locateIssue(ctx, s.pool, workspaceID, ref)
}

func locateIssue(ctx context.Context, q queryer, workspaceID, ref string) (IssueLocation, error) {
	slug, key, qualified := strings.Cut(strings.TrimSpace(ref), "/")
	if !qualified {
		key, slug = slug, ""
	}
	var loc IssueLocation
	err := q.QueryRow(ctx, `
		SELECT i.id, i.key, w.id, w.slug
		FROM issues i JOIN workspaces w ON w.id = i.workspace_id
		WHERE (upper(i.key) = upper($1) OR i.id::text = lower($1))
		  AND (NOT $4 OR lower(w.slug) = lower($2))
		ORDER BY (w.id::text = $3) DESC
		LIMIT 1`, key, slug, workspaceID, qualified).Scan(&loc.ID, &loc.Key, &loc.WorkspaceID, &loc.Workspace)
	if errors.Is(err, pgx.ErrNoRows) {
		return loc, ErrNotFound
	}
	return loc, err
}

func (loc IssueLocation) AccessError() error {
	return issueAccessError{loc}
}

type issueAccessError struct{ IssueLocation }

func (e issueAccessError) Error() string {
	return fmt.Sprintf("ticket %s belongs to workspace %q · no access", e.Key, e.Workspace)
}

func (e issueAccessError) Unwrap() error { return ErrNotMember }

// linkFields is used with $2 bound to the caller's reachable workspace IDs.
// A link exposes the key and workspace even when its issue details are private.
func linkFields(issue, workspace string) string {
	return fmt.Sprintf(`%[1]s.id, %[1]s.key, %[2]s.id, %[2]s.slug, %[2]s.slug || '/' || %[1]s.key,
		CASE WHEN %[2]s.id = ANY($2::uuid[]) THEN %[1]s.title ELSE '' END,
		NOT (%[2]s.id = ANY($2::uuid[]))`, issue, workspace)
}

func linkDest(l *models.IssueLink) []any {
	return []any{&l.ID, &l.Key, &l.WorkspaceID, &l.Workspace, &l.QualifiedKey, &l.Title, &l.NoAccess}
}

func linkScope(workspaceID string, visible []string) []string {
	if slices.Contains(visible, workspaceID) {
		return visible
	}
	return append([]string{workspaceID}, visible...)
}

// ResolveIssueLinks resolves prose keys in one query. Unknown keys are omitted.
func (s *Store) ResolveIssueLinks(ctx context.Context, workspaceID string, keys, visible []string) (map[string]models.IssueLink, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT refs.ref, `+linkFields("i", "w")+`
		FROM unnest($1::text[]) AS refs(ref)
		JOIN issues i ON upper(i.key) = upper(CASE WHEN strpos(refs.ref, '/') > 0
			THEN split_part(refs.ref, '/', 2) ELSE refs.ref END)
		JOIN workspaces w ON w.id = i.workspace_id
		WHERE strpos(refs.ref, '/') = 0 OR lower(w.slug) = lower(split_part(refs.ref, '/', 1))`,
		keys, linkScope(workspaceID, visible))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]models.IssueLink)
	for rows.Next() {
		var ref string
		var link models.IssueLink
		if err := rows.Scan(append([]any{&ref}, linkDest(&link)...)...); err != nil {
			return nil, err
		}
		out[ref] = link
	}
	return out, rows.Err()
}

type IssueRelations struct {
	BlockedBy  []Blocker          `json:"blockedBy"`
	Blocking   []Blocker          `json:"blocking"`
	References []models.IssueLink `json:"references"`
}

func (s *Store) IssueRelations(ctx context.Context, wsID, issueID string, visible []string) (IssueRelations, error) {
	by, err := s.ListBlockers(ctx, wsID, issueID, visible...)
	if err != nil {
		return IssueRelations{}, err
	}
	blocks, err := s.ListBlocking(ctx, wsID, issueID, visible...)
	if err != nil {
		return IssueRelations{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+linkFields("t", "w")+`
		FROM issue_references ir
		JOIN issues src ON src.id = ir.issue_id
		JOIN issues t ON t.id = ir.reference_id
		JOIN workspaces w ON w.id = t.workspace_id
		WHERE src.id = $1 AND src.workspace_id = $3
		ORDER BY w.slug, t.number`, issueID, linkScope(wsID, visible), wsID)
	if err != nil {
		return IssueRelations{}, err
	}
	defer rows.Close()
	refs := []models.IssueLink{}
	for rows.Next() {
		var link models.IssueLink
		if err := rows.Scan(linkDest(&link)...); err != nil {
			return IssueRelations{}, err
		}
		refs = append(refs, link)
	}
	return IssueRelations{BlockedBy: by, Blocking: blocks, References: refs}, rows.Err()
}

type IssueRelationsInput struct {
	// Nil keeps the relation unchanged and an empty slice clears it.
	BlockedBy  []string
	References []string
	// Nil is for trusted store callers. Request handlers supply the caller's
	// reachable workspace IDs, including the issue's own workspace.
	LinkWorkspaceIDs []string
}

func setRelationsTx(ctx context.Context, tx pgx.Tx, wsID, issueID, issueKey string, in IssueRelationsInput) error {
	if in.BlockedBy != nil {
		if err := setIssueLinksTx(ctx, tx, wsID, issueID, issueKey, in.BlockedBy, in.LinkWorkspaceIDs, true); err != nil {
			return err
		}
	}
	if in.References != nil {
		return setIssueLinksTx(ctx, tx, wsID, issueID, issueKey, in.References, in.LinkWorkspaceIDs, false)
	}
	return nil
}

func setIssueLinksTx(ctx context.Context, tx pgx.Tx, wsID, issueID, issueKey string, refs, allowed []string, hard bool) error {
	table, column, code := "issue_references", "reference_id", "invalid_reference"
	if hard {
		table, column, code = "issue_blockers", "blocker_id", "invalid_blocker"
	}
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		if strings.TrimSpace(ref) == "" {
			continue
		}
		loc, err := locateIssue(ctx, tx, wsID, ref)
		if errors.Is(err, ErrNotFound) {
			return invalid("%s: no ticket %q", code, ref)
		}
		if err != nil {
			return err
		}
		if allowed != nil && loc.WorkspaceID != wsID && !slices.Contains(allowed, loc.WorkspaceID) {
			// Replacing a list can retain a link the caller can only see as a key.
			var existing bool
			err := tx.QueryRow(ctx, fmt.Sprintf(`SELECT EXISTS (
				SELECT 1 FROM %s WHERE issue_id = $1 AND %s = $2)`, table, column), issueID, loc.ID).Scan(&existing)
			if err != nil {
				return err
			}
			if !existing {
				return invalid("%s: ticket %s belongs to workspace %q · no access", code, loc.Key, loc.Workspace)
			}
		}
		if hard {
			if loc.ID == issueID {
				return invalid("a ticket cannot block itself (%s)", issueKey)
			}
			if cyc, err := dependsOn(ctx, tx, loc.ID, issueID); err != nil {
				return err
			} else if cyc {
				return invalid("%s already waits on %s; making it a blocker would block both forever", loc.Key, issueKey)
			}
		}
		ids = append(ids, loc.ID)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE issue_id = $1`, issueID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, fmt.Sprintf(`INSERT INTO %s (issue_id, %s)
		SELECT $1, unnest($2::uuid[]) ON CONFLICT DO NOTHING`, table, column), issueID, ids)
	return err
}
