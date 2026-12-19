package infrastructure

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/u-huey/elc-go/internal/redirect/domain"
)

func (r *PostgresRepository) RoutingRows(ctx context.Context) ([]domain.RouteRow, error) {
	rows, err := r.pool.Query(ctx, "SELECT path, status, COALESCE(target, ''), keep_gone FROM urls")
	if err != nil {
		return nil, fmt.Errorf("url repository routing rows: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[domain.RouteRow])
	if err != nil {
		return nil, fmt.Errorf("url repository routing rows: %w", err)
	}
	return out, nil
}

// Listener waits for the notifications of migration 000005. It holds its own
// connection: a pooled one would lose the LISTEN when returned.
type Listener struct{ dsn string }

func NewListener(dsn string) *Listener { return &Listener{dsn: dsn} }

// Listen calls onChange once as soon as it is listening, which covers anything
// missed while disconnected, then once per notification. It returns when the
// connection is lost or ctx ends.
func (l *Listener) Listen(ctx context.Context, onChange func()) error {
	conn, err := pgx.Connect(ctx, l.dsn)
	if err != nil {
		return fmt.Errorf("routing listener connect: %w", err)
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(ctx, "LISTEN elc_routing"); err != nil {
		return fmt.Errorf("routing listener listen: %w", err)
	}
	for {
		onChange()
		if _, err := conn.WaitForNotification(ctx); err != nil {
			return fmt.Errorf("routing listener wait: %w", err)
		}
	}
}
