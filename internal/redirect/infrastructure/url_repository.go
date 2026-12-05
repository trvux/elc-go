package infrastructure

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/trvux/elc-go/internal/platform/apperr"
	"github.com/trvux/elc-go/internal/redirect/domain"
)

var _ domain.URLRepository = (*PostgresRepository)(nil)

const urlColumns = `path, status, keep_gone, COALESCE(target, ''), COALESCE(entity_table, ''), note, changed_at`

func scanURL(row scanner) (*domain.URL, error) {
	u := &domain.URL{}
	if err := row.Scan(&u.Path, &u.Status, &u.KeepGone, &u.Target, &u.EntityTable, &u.Note, &u.ChangedAt); err != nil {
		return nil, err
	}
	return u, nil
}

func (r *PostgresRepository) ListURLs(ctx context.Context, f domain.URLFilter) (*domain.URLPage, error) {
	page := &domain.URLPage{Items: []*domain.URL{}, Counts: map[domain.URLStatus]int{}}
	// strpos, not ILIKE: slugs contain "_" and "%" must not act as wildcards.
	const match = `($1 = '' OR strpos(lower(path), lower($1)) > 0)`

	counts, err := r.pool.Query(ctx, "SELECT status, count(*) FROM urls WHERE "+match+" GROUP BY status", f.Search)
	if err != nil {
		return nil, fmt.Errorf("url repository count: %w", err)
	}
	defer counts.Close()
	for counts.Next() {
		var status domain.URLStatus
		var n int
		if err := counts.Scan(&status, &n); err != nil {
			return nil, fmt.Errorf("url repository count scan: %w", err)
		}
		page.Counts[status] = n
		if f.Status == "" || f.Status == status {
			page.Total += n
		}
	}
	if err := counts.Err(); err != nil {
		return nil, fmt.Errorf("url repository count rows: %w", err)
	}

	rows, err := r.pool.Query(ctx, "SELECT "+urlColumns+" FROM urls WHERE "+match+
		" AND ($2 = '' OR status = $2) ORDER BY changed_at DESC, path LIMIT $3 OFFSET $4",
		f.Search, string(f.Status), f.Limit, f.Offset)
	if err != nil {
		return nil, fmt.Errorf("url repository list: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		u, err := scanURL(rows)
		if err != nil {
			return nil, fmt.Errorf("url repository list scan: %w", err)
		}
		page.Items = append(page.Items, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("url repository list rows: %w", err)
	}
	return page, nil
}

func (r *PostgresRepository) Decide(ctx context.Context, path string, d domain.Decision, note string) (*domain.URL, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("url repository decide begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	// The same lock elc_url_refresh takes (migration 000004).
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('elc_url'), hashtext($1))", path); err != nil {
		return nil, fmt.Errorf("url repository decide lock: %w", err)
	}
	current, err := scanURL(tx.QueryRow(ctx, "SELECT "+urlColumns+" FROM urls WHERE path = $1 FOR UPDATE", path))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NewNotFoundError("url")
	}
	if err != nil {
		return nil, fmt.Errorf("url repository decide read: %w", err)
	}
	status, keepGone, err := domain.Decide(current.Status, current.KeepGone, d)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx,
		"UPDATE urls SET status = $2, keep_gone = $3, note = COALESCE(NULLIF($4, ''), note), changed_at = now() WHERE path = $1",
		path, string(status), keepGone, note); err != nil {
		return nil, fmt.Errorf("url repository decide write: %w", err)
	}
	if d == domain.DecisionUndo {
		// The row may be a draft again rather than undecided.
		if _, err := tx.Exec(ctx, "SELECT elc_url_refresh($1)", path); err != nil {
			return nil, fmt.Errorf("url repository decide refresh: %w", err)
		}
	}
	updated, err := scanURL(tx.QueryRow(ctx, "SELECT "+urlColumns+" FROM urls WHERE path = $1", path))
	if err != nil {
		return nil, fmt.Errorf("url repository decide reread: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("url repository decide commit: %w", err)
	}
	return updated, nil
}
