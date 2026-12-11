//go:build integration

package infrastructure

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Routing 1.8 (elc-temp#71): one path, one content row, enforced by the database.
// Every test rolls back, so it is safe on any database, but run it on a *_test one.
// The slug_registry triggers (still there until 1.9) would catch most pairs first, so
// they are switched off inside the transaction to prove the new rule on its own.

func txTest(t *testing.T) (pgx.Tx, context.Context) {
	t.Helper()
	pool := routingPool(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	for _, s := range []string{
		disableIfPresent("brands", "trg_brand_slug_registry"),
		disableIfPresent("group_categories", "trg_group_slug_registry"),
	} {
		if _, err := tx.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	return tx, ctx
}

// disableIfPresent: the slug_registry triggers only exist on databases that came
// from Supabase, and go away with slug_registry itself (elc-go#45).
func disableIfPresent(table, trigger string) string {
	return fmt.Sprintf(`DO $$ BEGIN
		IF EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = '%[2]s') THEN
			ALTER TABLE %[1]s DISABLE TRIGGER %[2]s;
		END IF;
	END $$`, table, trigger)
}

func mustExec(t *testing.T, tx pgx.Tx, ctx context.Context, sql string) {
	t.Helper()
	if _, err := tx.Exec(ctx, sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// failsWith runs sql in a savepoint and returns the error message ("" if it succeeded).
func failsWith(t *testing.T, tx pgx.Tx, ctx context.Context, sql string) string {
	t.Helper()
	sp, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Exec(ctx, sql); err != nil {
		_ = sp.Rollback(ctx)
		return err.Error()
	}
	_ = sp.Rollback(ctx)
	return ""
}

func TestUniquePathRejectsSecondContent(t *testing.T) {
	tx, ctx := txTest(t)
	mustExec(t, tx, ctx, `INSERT INTO brands (name, slug) VALUES ('ZZ Hãng', 'zz-dup')`)
	msg := failsWith(t, tx, ctx, `INSERT INTO group_categories (name, slug) VALUES ('ZZ Nhóm', 'zz-dup')`)
	if !strings.Contains(msg, "SQLSTATE 23505") {
		t.Errorf("message %q lacks SQLSTATE 23505 (the API maps it to 409)", msg)
	}
	for _, want := range []string{"/san-pham/zz-dup", "thương hiệu", "ZZ Hãng", "nhóm danh mục", "ZZ Nhóm"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q lacks %q", msg, want)
		}
	}
}

func TestUniquePathCountsDrafts(t *testing.T) {
	tx, ctx := txTest(t)
	mustExec(t, tx, ctx, `INSERT INTO products (name, slug, status, category_id, brand_id) VALUES ('ZZ SP', 'zz-dup', 'draft', (SELECT id FROM categories LIMIT 1), (SELECT id FROM brands LIMIT 1))`)
	if failsWith(t, tx, ctx, `INSERT INTO brands (name, slug) VALUES ('ZZ Hãng', 'zz-dup')`) == "" {
		t.Error("a draft product must still hold its path")
	}
}

func TestUniquePathIgnoresDeletedAndNonContent(t *testing.T) {
	tx, ctx := txTest(t)
	mustExec(t, tx, ctx, `INSERT INTO brands (name, slug, deleted_at) VALUES ('ZZ Cũ', 'zz-dup', now())`)
	mustExec(t, tx, ctx, `INSERT INTO group_categories (name, slug) VALUES ('ZZ Nhóm', 'zz-dup')`)
	// a redirect or a gone row starting at the path does not hold it either
	mustExec(t, tx, ctx, `INSERT INTO urls (path, status, note) VALUES ('/san-pham/zz-other', 'gone', 'x')`)
	mustExec(t, tx, ctx, `INSERT INTO brands (name, slug) VALUES ('ZZ Mới', 'zz-other')`)
}

func TestUniquePathBlocksRestoreAndRename(t *testing.T) {
	tx, ctx := txTest(t)
	mustExec(t, tx, ctx, `INSERT INTO brands (name, slug, deleted_at) VALUES ('ZZ Cũ', 'zz-dup', now())`)
	mustExec(t, tx, ctx, `INSERT INTO group_categories (name, slug) VALUES ('ZZ Nhóm', 'zz-dup')`)
	if failsWith(t, tx, ctx, `UPDATE brands SET deleted_at = NULL WHERE slug = 'zz-dup'`) == "" {
		t.Error("restoring a deleted row onto a taken path must fail")
	}
	mustExec(t, tx, ctx, `INSERT INTO brands (name, slug) VALUES ('ZZ Khác', 'zz-free')`)
	if failsWith(t, tx, ctx, `UPDATE brands SET slug = 'zz-dup' WHERE slug = 'zz-free'`) == "" {
		t.Error("renaming onto a taken path must fail")
	}
}

func TestDifferentPrefixesStayAllowed(t *testing.T) {
	tx, ctx := txTest(t)
	mustExec(t, tx, ctx, `INSERT INTO branches (name, slug, address, phone, email, maps_url, maps_embed, description) VALUES ('ZZ CN', 'zz-van-phong', 'ZZ', '0900000000', 'zz@example.com', '', '', '{}')`)
	mustExec(t, tx, ctx, `INSERT INTO project_type (name, slug) VALUES ('ZZ Loại', 'zz-van-phong')`)
}

// The migration's pre-check lists paths that already have two live owners.
func TestDuplicateReportListsExistingDuplicates(t *testing.T) {
	tx, ctx := txTest(t)
	mustExec(t, tx, ctx, `SET LOCAL session_replication_role = replica`) // no triggers: build a duplicate by hand
	mustExec(t, tx, ctx, `INSERT INTO brands (name, slug) VALUES ('ZZ Hãng', 'zz-dup')`)
	mustExec(t, tx, ctx, `INSERT INTO group_categories (name, slug) VALUES ('ZZ Nhóm', 'zz-dup')`)
	mustExec(t, tx, ctx, `SET LOCAL session_replication_role = origin`)
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM elc_urls_duplicate_paths() WHERE path = '/san-pham/zz-dup'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("duplicate report has %d rows for the path, want 1", n)
	}
}

// Routing 1.8: the lookup the web app's pages use, on real rows of every page type.
func TestLiveEntityForEveryPageType(t *testing.T) {
	pool := routingPool(t)
	repo := NewPostgresRepository(pool)
	ctx := context.Background()
	for _, table := range []string{"products", "categories", "group_categories", "brands", "hp_pages", "projects", "project_type"} {
		var path, id string
		err := pool.QueryRow(ctx, `SELECT path, entity_id::text FROM urls WHERE status = 'live' AND entity_table = $1 LIMIT 1`, table).Scan(&path, &id)
		if err != nil {
			t.Errorf("%s: no live row to test with: %v", table, err)
			continue
		}
		e, err := repo.LiveEntity(ctx, path)
		if err != nil || e == nil || e.Table != table || e.ID != id {
			t.Errorf("%s %s: got %+v, %v; want %s %s", table, path, e, err, table, id)
		}
		if up, err := repo.LiveEntity(ctx, strings.ToUpper(path)); err != nil || up != nil {
			t.Errorf("%s: upper-case path must not resolve, got %+v, %v", path, up, err)
		}
	}
	var gone string
	if err := pool.QueryRow(ctx, `SELECT path FROM urls WHERE status <> 'live' LIMIT 1`).Scan(&gone); err != nil {
		t.Fatal(err)
	}
	if e, err := repo.LiveEntity(ctx, gone); err != nil || e != nil {
		t.Errorf("non-live path %s resolved to %+v, %v", gone, e, err)
	}
}
