//go:build searchit

// Its own tag: the older `integration` tests of this package no longer compile.
// Run: DATABASE_URL=... go test -tags searchit ./internal/product/infrastructure/
package infrastructure

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/trvux/elc-go/internal/product/domain"
)

// Everything runs in one transaction that is rolled back. Every row carries the
// made-up brand "Zzbrand", so real products never match.
func TestProductSearch(t *testing.T) {
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	id := func(sql string, args ...any) (out string) {
		t.Helper()
		if err := tx.QueryRow(ctx, sql+" RETURNING id::text", args...).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	wall := id(`INSERT INTO categories (name, slug) VALUES ('Máy lạnh treo tường','zz-wall')`)
	duct := id(`INSERT INTO categories (name, slug) VALUES ('Máy lạnh giấu trần','zz-duct')`)
	brand := id(`INSERT INTO brands (name, slug) VALUES ('Zzbrand','zz-brand')`)
	add := func(slug, name, category, description string) {
		id(`INSERT INTO products (name, slug, category_id, brand_id, status, description)
			VALUES ($1,$2,$3,$4,'published', jsonb_build_object('text', $5::text))`,
			name, slug, category, brand, description)
	}
	add("wall15", "Máy lạnh Zzbrand Inverter 1.5HP FTKB35ZV", wall, "")
	add("wall25", "Máy lạnh Zzbrand Inverter 2.5HP FTKB60ZV", wall, "qkvgas 2.5hp")
	add("wall115", "Máy lạnh Zzbrand 11.5HP XX", wall, "")
	add("duct15", "Máy lạnh giấu trần Zzbrand 1.5HP FDB13", duct, "thay được máy treo tường, chống zzkhoda")

	// A database restored without the generated column (000018) leaves
	// search_vector empty on insert; fill it the same way.
	var generated bool
	if err := tx.QueryRow(ctx, `SELECT is_generated = 'ALWAYS' FROM information_schema.columns
		WHERE table_name = 'products' AND column_name = 'search_vector'`).Scan(&generated); err != nil {
		t.Fatal(err)
	}
	if !generated {
		if _, err := tx.Exec(ctx, `UPDATE products SET search_vector = to_tsvector('simple',
			immutable_unaccent(name || ' ' || product_description_text(description))) WHERE brand_id = $1`, brand); err != nil {
			t.Fatal(err)
		}
	}

	status := domain.ProductStatusPublished
	search := func(q string) []string {
		t.Helper()
		filter, err := resolveSearch(ctx, tx, domain.ProductFilter{Search: q, Status: &status})
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		// The facet queries filter "products p" without any join.
		conditions, args := buildFilterConditions(filter, facetExclude{})
		rows, err := tx.Query(ctx, "SELECT p.slug FROM products p WHERE "+strings.Join(conditions, " AND ")+" ORDER BY p.slug", args...)
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		return got
	}

	for q, want := range map[string][]string{
		"zzbrand 1.5hp treo tường":  {"wall15"},
		"Zzbrand 1,5 HP treo tuong": {"wall15"},
		"zzbrand 1.5hp":             {"duct15", "wall15"},
		"zzbrand giấu trần":         {"duct15"},
		"zzbrand ftkb35":            {"wall15"},
		"zzbrand invreter 2.5hp":    {"wall25"}, // typo in a long word
		"zzkhoda":                   {"duct15"}, // description only, nothing else matches
		"zzbrand (treo)":            {"wall115", "wall15", "wall25"},
		"zzbrand 9hp":               {},
		"zzbrand – 1.5hp":           {"duct15", "wall15"},
		"zzkhoda – chống":           {"duct15"},                                // a dash must not negate the description search
		"zzbrand ×":                 {"duct15", "wall115", "wall15", "wall25"}, // a lone symbol is ignored
		"zzbrand x×y":               {},                                        // unaccent turns × into a regex "*"
		"zzbrand （treo":             {"wall115", "wall15", "wall25"},
		"zzbrand 800×300":           {},
		"zzbrand 1.5 ngựa":          {"duct15", "wall15"},
		"zzbrand 2,5ngua":           {"wall25"},
		"zzbrand 1.5hp ❤️":          {"duct15", "wall15"}, // the invisible variation selector is not a word
		"zzbrand ☺️ 1.5hp":          {"duct15", "wall15"},
		"zzbrand 1 ngựa rưỡi":       {"duct15", "wall15"},
		"zzbrand 2ngua ruoi":        {"wall25"},
		"zzbrand 2 HP rưỡi":         {"wall25"},
		"zzbrand 12.000 btu":        {"duct15", "wall15"},
		"zzbrand 24000btu":          {"wall25"}, // 2.5hp or 3hp
		"24000btu qkvgas":           {"wall25"}, // description only: either size, not both
		"zzbrand 12000-21000 btu":   {"duct15", "wall15", "wall25"},
		"???":                       {}, // a search with no word matches nothing, not everything
	} {
		if got := search(q); !slices.Equal(got, want) {
			t.Errorf("%q: got %v, want %v", q, got, want)
		}
	}
}
