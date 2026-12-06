package db

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestActorAttributionMigration(t *testing.T) {
	const version = "0051_actor_attribution.sql"
	ctx := context.Background()
	fresh := scratchPool(t)
	if err := MigrateConfirmed(ctx, fresh, ""); err != nil {
		t.Fatal(err)
	}

	upgraded := scratchPool(t)
	if _, err := upgraded.Exec(ctx, `CREATE TABLE schema_migrations (
		version text PRIMARY KEY,
		applied_at timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		t.Fatal(err)
	}
	versions, err := migrationNames()
	if err != nil {
		t.Fatal(err)
	}
	for _, old := range versions {
		if old >= version {
			break
		}
		sql, err := migrationFS.ReadFile("migrations/" + old)
		if err != nil {
			t.Fatal(err)
		}
		if err := pgx.BeginFunc(ctx, upgraded, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, old)
			return err
		}); err != nil {
			t.Fatalf("apply %s: %v", old, err)
		}
	}

	one := func(query string, args ...any) string {
		t.Helper()
		var id string
		if err := upgraded.QueryRow(ctx, query, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	ws := one(`INSERT INTO workspaces (slug, name, key_prefix) VALUES ('history','History','HIST') RETURNING id`)
	state := one(`INSERT INTO workflow_states (workspace_id, name, category) VALUES ($1,'Backlog','backlog') RETURNING id`, ws)
	issue := one(`INSERT INTO issues (workspace_id, number, key, title, state_id) VALUES ($1,1,'HIST-1','example',$2) RETURNING id`, ws, state)
	activity := one(`INSERT INTO activity (workspace_id, issue_id, actor, kind) VALUES ($1,$2,'ai','created') RETURNING id`, ws, issue)
	comment := one(`INSERT INTO comments (issue_id, body_md, actor) VALUES ($1,'example','ai') RETURNING id`, issue)
	document := one(`INSERT INTO documents (workspace_id, title, author) VALUES ($1,'example','ai') RETURNING id`, ws)

	if pending, err := PendingDestructive(ctx, upgraded); err != nil || len(pending) != 0 {
		t.Fatalf("pending destructive migrations = %v (%v)", pending, err)
	}
	if err := MigrateConfirmed(ctx, upgraded, ""); err != nil {
		t.Fatal(err)
	}
	columns := func(pool *pgxpool.Pool) string {
		t.Helper()
		var schema string
		err := pool.QueryRow(ctx, `
			SELECT jsonb_agg(
				jsonb_build_array(table_name, column_name, ordinal_position, udt_name, is_nullable, column_default)
				ORDER BY table_name, ordinal_position
			)::text
			FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name IN ('activity','comments','documents')`).Scan(&schema)
		if err != nil {
			t.Fatal(err)
		}
		return schema
	}
	if columns(fresh) != columns(upgraded) {
		t.Fatal("fresh and upgraded columns differ")
	}
	for table, id := range map[string]string{"activity": activity, "comments": comment, "documents": document} {
		var name, detail *string
		if err := upgraded.QueryRow(ctx, `SELECT actor_name, actor_detail FROM `+table+` WHERE id=$1`, id).Scan(&name, &detail); err != nil {
			t.Fatal(err)
		}
		if name != nil || detail != nil {
			t.Fatalf("%s history was modified", table)
		}
	}
}
