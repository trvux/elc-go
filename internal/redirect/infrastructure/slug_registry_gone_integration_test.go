//go:build integration

package infrastructure

import (
	"strings"
	"testing"
)

// Routing 1.9 (elc-go#45): slug_registry, its triggers and functions are gone, and the
// database rule of 1.8 alone decides who may share a slug.

func TestSlugRegistryObjectsAreGone(t *testing.T) {
	tx, ctx := txTest(t)
	var tbl, fn *string
	if err := tx.QueryRow(ctx, `SELECT to_regclass('slug_registry')::text, to_regproc('check_slug_conflict')::text`).Scan(&tbl, &fn); err != nil {
		t.Fatal(err)
	}
	if tbl != nil || fn != nil {
		t.Errorf("slug_registry table=%v check_slug_conflict=%v, want both gone", tbl, fn)
	}
	var left []string
	rows, err := tx.Query(ctx, `SELECT p.proname FROM pg_proc p WHERE p.prosrc ILIKE '%slug_registry%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		left = append(left, n)
	}
	if len(left) > 0 {
		t.Errorf("functions still mention slug_registry: %v", left)
	}
}

// Different prefixes may share a slug (before 1.9 slug_registry refused this).
func TestProductAndProjectMaySameSlug(t *testing.T) {
	tx, ctx := txTest(t)
	mustExec(t, tx, ctx, `INSERT INTO products (name, slug, status, category_id, brand_id) VALUES ('ZZ SP', 'zz-same', 'draft', (SELECT id FROM categories LIMIT 1), (SELECT id FROM brands LIMIT 1))`)
	mustExec(t, tx, ctx, `INSERT INTO projects (title, slug) VALUES ('ZZ DA', 'zz-same')`)
}

// Same prefix, same slug: still refused with SQLSTATE 23505 (the API turns it into 409).
func TestProductAndBrandSameSlugStill409(t *testing.T) {
	tx, ctx := txTest(t)
	mustExec(t, tx, ctx, `INSERT INTO products (name, slug, status, category_id, brand_id) VALUES ('ZZ SP', 'zz-same', 'draft', (SELECT id FROM categories LIMIT 1), (SELECT id FROM brands LIMIT 1))`)
	if msg := failsWith(t, tx, ctx, `INSERT INTO brands (name, slug) VALUES ('ZZ Hãng', 'zz-same')`); !strings.Contains(msg, "SQLSTATE 23505") {
		t.Errorf("a brand on a product's path must fail with SQLSTATE 23505, got %q", msg)
	}
}
