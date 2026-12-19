package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/u-huey/elc-go/internal/redirect/domain"
)

// Routing 1.7 (elc-temp#70): draft, versions and history (migration 000009).

var _ domain.ReleaseRepository = (*PostgresRepository)(nil)

// releaseLock serialises publishes and draft edits: version numbers have no gaps,
// a draft saved during a publish waits for it instead of being dropped with it.
// Slug changes take the shared side (migration 000009), so a version's history
// boundary is exact.
const releaseLock = `SELECT pg_advisory_xact_lock(hashtext('elc_redirect_release'))`

const draftColumns = `from_path, action, to_path, is_active, note, restored_from, drafted_by, drafted_at`

func (r *PostgresRepository) ListDrafts(ctx context.Context) ([]domain.Draft, error) {
	rows, err := r.db.Query(ctx, `SELECT `+draftColumns+` FROM redirect_drafts ORDER BY drafted_at, from_path`)
	if err != nil {
		return nil, fmt.Errorf("redirect drafts list: %w", err)
	}
	defer rows.Close()
	out := []domain.Draft{}
	for rows.Next() {
		var d domain.Draft
		var action string
		if err := rows.Scan(&d.FromPath, &action, &d.ToPath, &d.IsActive, &d.Note, &d.RestoredFrom, &d.DraftedBy, &d.DraftedAt); err != nil {
			return nil, fmt.Errorf("redirect drafts scan: %w", err)
		}
		d.Action = domain.DraftAction(action)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *PostgresRepository) PutDraft(ctx context.Context, d *domain.Draft) error {
	err := r.db.QueryRow(ctx, `INSERT INTO redirect_drafts (`+draftColumns+`) VALUES ($1, $2, $3, $4, $5, $6, $7, now())
		ON CONFLICT (from_path) DO UPDATE SET action = EXCLUDED.action, to_path = EXCLUDED.to_path,
			is_active = EXCLUDED.is_active, note = EXCLUDED.note, restored_from = EXCLUDED.restored_from,
			drafted_by = EXCLUDED.drafted_by, drafted_at = now()
		RETURNING drafted_at`,
		d.FromPath, string(d.Action), d.ToPath, d.IsActive, d.Note, d.RestoredFrom, d.DraftedBy).Scan(&d.DraftedAt)
	if err != nil {
		return fmt.Errorf("redirect drafts put: %w", err)
	}
	return nil
}

func (r *PostgresRepository) DiscardDrafts(ctx context.Context, fromPath string) error {
	_, err := r.db.Exec(ctx, `DELETE FROM redirect_drafts WHERE $1 = '' OR from_path = $1`, fromPath)
	if err != nil {
		return fmt.Errorf("redirect drafts discard: %w", err)
	}
	return nil
}

func (r *PostgresRepository) WithDraftLock(ctx context.Context, fn func(tx domain.ReleaseRepository) error) error {
	if r.inTx {
		return fn(r)
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("redirect draft begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(ctx, releaseLock); err != nil {
		return fmt.Errorf("redirect draft lock: %w", err)
	}
	if err := fn(&PostgresRepository{pool: r.pool, db: tx, inTx: true}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("redirect draft commit: %w", err)
	}
	return nil
}

func (r *PostgresRepository) InRelease(ctx context.Context, actor, note string, commit bool,
	fn func(tx domain.ReleaseRepository, v *domain.Version) error) (*domain.Release, error) {
	if r.inTx {
		return nil, errors.New("redirect release: already inside a release")
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("redirect release begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	if _, err := tx.Exec(ctx, releaseLock); err != nil {
		return nil, fmt.Errorf("redirect release lock: %w", err)
	}
	v := &domain.Version{PublishedBy: actor, Note: note}
	if err := tx.QueryRow(ctx, `INSERT INTO redirect_versions (id, published_by, note)
		VALUES ((SELECT COALESCE(max(id), 0) + 1 FROM redirect_versions), $1, $2) RETURNING id, published_at`,
		actor, note).Scan(&v.ID, &v.PublishedAt); err != nil {
		return nil, fmt.Errorf("redirect release version: %w", err)
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('elc.actor', $1, true), set_config('elc.version_id', $2, true)`,
		actor, strconv.FormatInt(v.ID, 10)); err != nil {
		return nil, fmt.Errorf("redirect release settings: %w", err)
	}

	inner := &PostgresRepository{pool: r.pool, db: tx, inTx: true}
	if err := fn(inner, v); err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `UPDATE redirect_versions SET restored_from = $2,
		history_seq = (SELECT COALESCE(max(seq), 0) FROM redirect_history) WHERE id = $1`, v.ID, v.RestoredFrom); err != nil {
		return nil, fmt.Errorf("redirect release finish: %w", err)
	}
	changes, err := inner.History(ctx, domain.HistoryFilter{VersionID: v.ID, Limit: 100000})
	if err != nil {
		return nil, err
	}
	v.Changes = len(changes)
	if err := tx.QueryRow(ctx, `SELECT COALESCE(NULLIF(name, ''), email) FROM users WHERE id::text = $1`, actor).
		Scan(&v.PublishedByName); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("redirect release actor: %w", err)
	}

	rel := &domain.Release{Version: v, Changes: changes}
	if commit {
		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("redirect release commit: %w", err)
		}
		rel.Committed = true
	}
	return rel, nil
}

const versionSelect = `SELECT v.id, v.published_by, COALESCE(NULLIF(u.name, ''), u.email, ''), v.published_at, v.note, v.restored_from,
	(SELECT count(*) FROM redirect_history h WHERE h.version_id = v.id)
	FROM redirect_versions v LEFT JOIN users u ON u.id::text = v.published_by`

func scanVersion(row scanner) (domain.Version, error) {
	var v domain.Version
	err := row.Scan(&v.ID, &v.PublishedBy, &v.PublishedByName, &v.PublishedAt, &v.Note, &v.RestoredFrom, &v.Changes)
	return v, err
}

func (r *PostgresRepository) ListVersions(ctx context.Context, limit, offset int) ([]domain.Version, int, error) {
	var total int
	if err := r.db.QueryRow(ctx, `SELECT count(*) FROM redirect_versions`).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("redirect versions count: %w", err)
	}
	rows, err := r.db.Query(ctx, versionSelect+` ORDER BY v.id DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("redirect versions list: %w", err)
	}
	defer rows.Close()
	out := []domain.Version{}
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("redirect versions scan: %w", err)
		}
		out = append(out, v)
	}
	return out, total, rows.Err()
}

func (r *PostgresRepository) GetVersion(ctx context.Context, id int64) (*domain.Version, error) {
	v, err := scanVersion(r.db.QueryRow(ctx, versionSelect+` WHERE v.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("redirect version get: %w", err)
	}
	return &v, nil
}

func (r *PostgresRepository) History(ctx context.Context, f domain.HistoryFilter) ([]domain.Change, error) {
	rows, err := r.db.Query(ctx, `SELECT h.seq, h.from_path, h.before, h.after, h.actor,
			COALESCE(NULLIF(u.name, ''), u.email, ''), h.version_id, h.changed_at
		FROM redirect_history h LEFT JOIN users u ON u.id::text = h.actor
		WHERE ($1 = '' OR h.from_path = $1) AND ($2 = 0 OR h.version_id = $2)
		ORDER BY h.seq DESC LIMIT $3`, f.FromPath, f.VersionID, f.Limit)
	if err != nil {
		return nil, fmt.Errorf("redirect history: %w", err)
	}
	defer rows.Close()
	out := []domain.Change{}
	for rows.Next() {
		var c domain.Change
		var before, after []byte
		if err := rows.Scan(&c.Seq, &c.FromPath, &before, &after, &c.Actor, &c.ActorName, &c.VersionID, &c.ChangedAt); err != nil {
			return nil, fmt.Errorf("redirect history scan: %w", err)
		}
		if c.Before, err = decodeState(before); err != nil {
			return nil, err
		}
		if c.After, err = decodeState(after); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func decodeState(raw []byte) (*domain.RedirectState, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var s domain.RedirectState
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("redirect history state: %w", err)
	}
	return &s, nil
}

// The state of a path at version id: the last change at or before the version's
// boundary; or, for a path first changed after it, what that first change found.
const restorePlanQuery = `
WITH b AS (SELECT history_seq AS seq FROM redirect_versions WHERE id = $1),
paths AS (
	SELECT DISTINCT h.from_path FROM redirect_history h, b WHERE h.seq > b.seq AND h.version_id IS NOT NULL
)
SELECT p.from_path,
	COALESCE(
		(SELECT jsonb_build_object('s', h.after) FROM redirect_history h, b
		 WHERE h.from_path = p.from_path AND h.seq <= b.seq ORDER BY h.seq DESC LIMIT 1),
		(SELECT jsonb_build_object('s', h.before) FROM redirect_history h, b
		 WHERE h.from_path = p.from_path AND h.seq > b.seq ORDER BY h.seq LIMIT 1)
	) -> 's',
	EXISTS (SELECT 1 FROM redirect_history h, b WHERE h.from_path = p.from_path AND h.seq > b.seq AND h.version_id IS NULL),
	EXISTS (SELECT 1 FROM redirect_history h, b WHERE h.from_path = p.from_path AND h.seq > b.seq AND h.actor = 'auto:slug')
FROM paths p ORDER BY p.from_path`

func (r *PostgresRepository) RestorePlan(ctx context.Context, id int64) ([]domain.RestoreItem, error) {
	rows, err := r.db.Query(ctx, restorePlanQuery, id)
	if err != nil {
		return nil, fmt.Errorf("redirect restore plan: %w", err)
	}
	defer rows.Close()
	out := []domain.RestoreItem{}
	for rows.Next() {
		var it domain.RestoreItem
		var state []byte
		if err := rows.Scan(&it.FromPath, &state, &it.ChangedOutside, &it.SlugChanged); err != nil {
			return nil, fmt.Errorf("redirect restore plan scan: %w", err)
		}
		if it.State, err = decodeState(state); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}
