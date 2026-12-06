package store

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/johnreginald/donewhen/internal/models"
)

const maxActorDetailLen = 32

func displayName(raw string, maxLen int) (string, bool) {
	name := strings.TrimSpace(raw)
	valid := name != "" && utf8.ValidString(name) && utf8.RuneCountInString(name) <= maxLen &&
		!strings.ContainsAny(name, "<>") && strings.IndexFunc(name, unicode.IsControl) < 0
	return name, valid
}

type actorSnapshotKey struct{}

func WithActorSnapshot(ctx context.Context, snapshot models.ActorSnapshot) context.Context {
	return context.WithValue(ctx, actorSnapshotKey{}, snapshot)
}

func WithActorDetail(ctx context.Context, raw string) context.Context {
	detail, ok := displayName(raw, maxActorDetailLen)
	if !ok {
		return ctx
	}
	snapshot := actorSnapshotFrom(ctx)
	snapshot.ActorDetail = &detail
	return WithActorSnapshot(ctx, snapshot)
}

func actorSnapshotFrom(ctx context.Context) models.ActorSnapshot {
	snapshot, _ := ctx.Value(actorSnapshotKey{}).(models.ActorSnapshot)
	return snapshot
}

type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func snapshotActor(ctx context.Context, db rowQuerier, wsID, actor string) (models.ActorSnapshot, error) {
	snapshot := actorSnapshotFrom(ctx)
	if actor != "ai" {
		snapshot.ActorDetail = nil
		return snapshot, nil
	}
	if snapshot.ActorName != nil {
		return snapshot, nil
	}
	err := db.QueryRow(ctx, `SELECT coalesce(nullif(ai_name, ''), 'Clanker') FROM workspaces WHERE id=$1`, wsID).Scan(&snapshot.ActorName)
	if errors.Is(err, pgx.ErrNoRows) {
		return snapshot, ErrNotFound
	}
	return snapshot, err
}

// SnapshotActor resolves attribution for a write that also publishes an event.
func (s *Store) SnapshotActor(ctx context.Context, wsID, actor string) (models.ActorSnapshot, error) {
	return snapshotActor(ctx, s.pool, wsID, actor)
}
