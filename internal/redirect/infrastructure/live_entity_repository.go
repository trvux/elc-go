package infrastructure

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/u-huey/elc-go/internal/redirect/domain"
)

var _ domain.LiveEntityRepository = (*PostgresRepository)(nil)

func (r *PostgresRepository) LiveEntity(ctx context.Context, path string) (*domain.LiveEntity, error) {
	var e domain.LiveEntity
	err := r.db.QueryRow(ctx,
		`SELECT entity_table, entity_id::text FROM urls
		 WHERE path = $1 AND status = 'live' AND entity_table IS NOT NULL AND entity_id IS NOT NULL`, path).
		Scan(&e.Table, &e.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("live entity: %w", err)
	}
	return &e, nil
}
