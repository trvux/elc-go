//go:build integration

package infrastructure

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/u-huey/elc-go/internal/redirect/domain"
)

const zzPath = "/zz-route-test"

// These tests commit: NOTIFY is only delivered on commit. Local database only.
func routingPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	t.Cleanup(func() { exec(t, pool, `DELETE FROM urls WHERE path = $1`, zzPath) })
	return pool
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// listen starts a Listener and returns its notifications and its final error.
func listen(t *testing.T) (<-chan struct{}, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	changes, done := make(chan struct{}, 16), make(chan error, 1)
	go func() {
		done <- NewListener(os.Getenv("DATABASE_URL")).Listen(ctx, func() { changes <- struct{}{} })
	}()
	wantChange(t, changes, "after LISTEN")
	return changes, done
}

func wantChange(t *testing.T, changes <-chan struct{}, step string) {
	t.Helper()
	select {
	case <-changes:
	case <-time.After(2 * time.Second):
		t.Fatalf("%s: no change within 2s", step)
	}
}

func TestURLChangeNotifies(t *testing.T) {
	pool := routingPool(t)
	changes, _ := listen(t)
	exec(t, pool, `INSERT INTO urls (path, status, target) VALUES ($1, 'redirect', '/a')`, zzPath)
	wantChange(t, changes, "insert")
	exec(t, pool, `UPDATE urls SET target = '/b' WHERE path = $1`, zzPath)
	wantChange(t, changes, "update")
	exec(t, pool, `DELETE FROM urls WHERE path = $1`, zzPath)
	wantChange(t, changes, "delete")
}

func TestListenReturnsOnLostConnection(t *testing.T) {
	pool := routingPool(t)
	_, done := listen(t)
	exec(t, pool, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity
		WHERE query = 'LISTEN elc_routing' AND datname = current_database()`)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Listen returned nil after losing its connection")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Listen did not return within 2s")
	}
}

func TestRoutingRows(t *testing.T) {
	pool := routingPool(t)
	exec(t, pool, `INSERT INTO urls (path, status, target) VALUES ($1, 'redirect', '/a')`, zzPath)
	rows, err := NewPostgresRepository(pool).RoutingRows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := domain.RouteRow{Path: zzPath, Status: domain.StatusRedirect, Target: "/a"}
	if !slices.Contains(rows, want) {
		t.Fatalf("%v missing from %d rows", want, len(rows))
	}
}

func TestRoutingRowsCarryKeepGone(t *testing.T) {
	pool := routingPool(t)
	exec(t, pool, `INSERT INTO urls (path, status, keep_gone) VALUES ($1, 'draft', true)`, zzPath)
	rows, err := NewPostgresRepository(pool).RoutingRows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := (domain.RouteRow{Path: zzPath, Status: domain.StatusDraft, KeepGone: true}); !slices.Contains(rows, want) {
		t.Fatalf("%v missing from %d rows", want, len(rows))
	}
}
