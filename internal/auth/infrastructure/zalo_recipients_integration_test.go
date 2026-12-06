//go:build integration

package infrastructure

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/trvux/elc-go/internal/auth/domain"
)

// zaloPool refuses to run unless the database is named *_test AND ZALO_TEST_DESTRUCTIVE=1 is
// set: these tests delete users, so a restored copy of production that happens to end in _test
// must not be enough.
func zaloPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	if os.Getenv("ZALO_TEST_DESTRUCTIVE") != "1" {
		t.Skip("set ZALO_TEST_DESTRUCTIVE=1 (and use a throwaway *_test database): this test deletes users")
	}
	pool, err := pgxpool.New(context.Background(), os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var name string
	if err := pool.QueryRow(context.Background(), `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(name, "_test") {
		t.Skipf("database %q is not a *_test database; create one and run migration 000009 there", name)
	}
	return pool
}

func countRows(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestZaloDeletingTheUserDeletesTheLinkAndItsCodes(t *testing.T) {
	pool := zaloPool(t)
	ctx := context.Background()
	uid := mustSeedUserID(ctx, t, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO zalo_recipients (user_id, chat_id, display_name) VALUES ($1, 'zz-chat-1', 'An')`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO zalo_link_codes (code_hash, user_id, expires_at) VALUES ('zz-hash-1', $1, now() + interval '10 minutes')`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, uid); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM zalo_recipients WHERE user_id = $1`, uid); n != 0 {
		t.Errorf("%d link rows survived the user", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM zalo_link_codes WHERE user_id = $1`, uid); n != 0 {
		t.Errorf("%d code rows survived the user", n)
	}
}

func TestZaloAChatIDCannotBelongToTwoUsers(t *testing.T) {
	pool := zaloPool(t)
	ctx := context.Background()
	a, b := mustSeedUserID(ctx, t, pool), mustSeedUserID(ctx, t, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO zalo_recipients (user_id, chat_id) VALUES ($1, 'zz-chat-2')`, a); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO zalo_recipients (user_id, chat_id) VALUES ($1, 'zz-chat-2')`, b); err == nil {
		t.Error("the same chat_id was linked to two users")
	}
}

// The down migration must run, and must leave no table behind. It runs in a transaction that is
// rolled back, so the other tests keep their tables.
func TestZaloDownMigrationRuns(t *testing.T) {
	pool := zaloPool(t)
	ctx := context.Background()
	down, err := os.ReadFile("../migrations/000009_zalo_recipients.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, string(down)); err != nil {
		t.Fatalf("down failed: %v", err)
	}
	var left int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_name IN ('zalo_recipients', 'zalo_link_codes')`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("%d zalo tables left after down", left)
	}
}

func TestZaloRepositoryLinkRules(t *testing.T) {
	pool := zaloPool(t)
	ctx := context.Background()
	repo := NewPostgresZaloLinkRepository(pool)
	now := time.Now()
	a, b := mustSeedUserID(ctx, t, pool), mustSeedUserID(ctx, t, pool)
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM zalo_recipients WHERE chat_id LIKE 'zz-%'`) })

	// a good code links, and the second delivery of the same message is "already", not a second link
	if err := repo.ReplaceCode(ctx, a, "zz-h-a1", now.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	res, err := repo.Link(ctx, "zz-h-a1", "zz-chat-a", "An", now)
	if err != nil || res.Outcome != domain.ZaloLinkedNow || res.AccountName == "" {
		t.Fatalf("first link: %+v, %v", res, err)
	}
	if res, _ = repo.Link(ctx, "zz-h-a1", "zz-chat-a", "An", now); res.Outcome != domain.ZaloAlreadyLinked {
		t.Errorf("second delivery: %+v", res)
	}
	// someone else sending a used code gets nothing
	if res, _ = repo.Link(ctx, "zz-h-a1", "zz-chat-other", "X", now); res.Outcome != domain.ZaloNoMatch {
		t.Errorf("used code from another chat: %+v", res)
	}
	linked, name, err := repo.GetLink(ctx, a)
	if err != nil || !linked || name != "An" {
		t.Errorf("GetLink: %v %q %v", linked, name, err)
	}

	// an expired code links nothing
	if err := repo.ReplaceCode(ctx, b, "zz-h-b1", now.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if res, _ = repo.Link(ctx, "zz-h-b1", "zz-chat-b", "Bình", now); res.Outcome != domain.ZaloNoMatch {
		t.Errorf("expired: %+v", res)
	}
	// a chat that belongs to a, with a good code of b: refused, and a keeps it
	if err := repo.ReplaceCode(ctx, b, "zz-h-b2", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if res, _ = repo.Link(ctx, "zz-h-b2", "zz-chat-a", "Bình", now); res.Outcome != domain.ZaloChatTaken {
		t.Errorf("taken chat: %+v", res)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM zalo_recipients WHERE user_id = $1 AND chat_id = 'zz-chat-a'`, a); n != 1 {
		t.Error("a lost its chat")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM zalo_link_codes WHERE code_hash = 'zz-h-b2' AND used_at IS NOT NULL`); n != 0 {
		t.Error("a refused code was spent")
	}
	// a new code replaces the old ones
	if err := repo.ReplaceCode(ctx, b, "zz-h-b3", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM zalo_link_codes WHERE user_id = $1`, b); n != 1 {
		t.Errorf("%d codes for b, want 1", n)
	}
	// unlink removes the link and the waiting code
	if err := repo.Unlink(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := repo.Unlink(ctx, b); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, pool, `SELECT (SELECT count(*) FROM zalo_recipients WHERE user_id IN ($1,$2)) + (SELECT count(*) FROM zalo_link_codes WHERE user_id IN ($1,$2))`, a, b); n != 0 {
		t.Errorf("%d rows left after unlink", n)
	}
}
