package infrastructure

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/u-huey/elc-go/internal/event/domain"
)

type PostgresEventRepository struct {
	pool *pgxpool.Pool
}

var _ domain.EventRepository = (*PostgresEventRepository)(nil)

func NewPostgresEventRepository(pool *pgxpool.Pool) *PostgresEventRepository {
	return &PostgresEventRepository{pool: pool}
}

type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (r *PostgresEventRepository) Create(ctx context.Context, event *domain.Event) error {
	return createEvent(ctx, r.pool, event)
}

func createEvent(ctx context.Context, q querier, event *domain.Event) error {
	var entityType *string
	if event.EntityType() != nil {
		s := string(*event.EntityType())
		entityType = &s
	}

	var metadata *string
	if event.ResultCount() != nil {
		s := fmt.Sprintf(`{"results": %d}`, *event.ResultCount())
		metadata = &s
	}

	_, err := q.Exec(ctx, `
		INSERT INTO tracking_events (event_name, event_category, event_label, page_path, session_id, metadata)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb)
	`, string(event.Name()), entityType, event.EntityID(), event.PagePath(), event.SessionID(), metadata)
	if err != nil {
		return fmt.Errorf("event repository create: %w", err)
	}
	return nil
}

func (r *PostgresEventRepository) TopViewed(ctx context.Context, filter domain.TopViewedFilter) ([]domain.EntityViewCount, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 10
	}

	rows, err := r.pool.Query(ctx, `
		SELECT event_label, COUNT(*) AS view_count
		FROM tracking_events
		WHERE event_name = $1 AND event_category = $2 AND created_at >= $3 AND event_label IS NOT NULL
		GROUP BY event_label
		ORDER BY view_count DESC
		LIMIT $4
	`, string(domain.EventViewItem), string(filter.EntityType), filter.Since, limit)
	if err != nil {
		return nil, fmt.Errorf("event repository topViewed: %w", err)
	}
	defer rows.Close()

	var result []domain.EntityViewCount
	for rows.Next() {
		var row domain.EntityViewCount
		if err := rows.Scan(&row.EntityID, &row.Count); err != nil {
			return nil, fmt.Errorf("event repository topViewed scan: %w", err)
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func (r *PostgresEventRepository) SearchTerms(ctx context.Context, filter domain.SearchTermFilter) ([]domain.SearchTerm, error) {
	return searchTerms(ctx, r.pool, filter)
}

func searchTerms(ctx context.Context, q querier, filter domain.SearchTermFilter) ([]domain.SearchTerm, error) {
	rows, err := q.Query(ctx, `
		SELECT event_label,
		       COALESCE(page_path, ''),
		       COUNT(*),
		       COUNT(*) FILTER (WHERE (metadata->>'results')::int = 0),
		       (array_agg((metadata->>'results')::int ORDER BY created_at DESC))[1],
		       MAX(created_at)
		FROM tracking_events
		WHERE event_name = $1 AND created_at >= $2 AND event_label IS NOT NULL
		GROUP BY event_label, COALESCE(page_path, '')
		HAVING NOT $3 OR COUNT(*) FILTER (WHERE (metadata->>'results')::int = 0) > 0
		ORDER BY COUNT(*) DESC, MAX(created_at) DESC
		LIMIT $4
	`, string(domain.EventSearch), filter.Since, filter.ZeroOnly, filter.Limit)
	if err != nil {
		return nil, fmt.Errorf("event repository searchTerms: %w", err)
	}
	defer rows.Close()

	result := []domain.SearchTerm{}
	for rows.Next() {
		var t domain.SearchTerm
		if err := rows.Scan(&t.Term, &t.PagePath, &t.Searches, &t.ZeroResults, &t.LastResults, &t.LastAt); err != nil {
			return nil, fmt.Errorf("event repository searchTerms scan: %w", err)
		}
		result = append(result, t)
	}
	return result, rows.Err()
}
