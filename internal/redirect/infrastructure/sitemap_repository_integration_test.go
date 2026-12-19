//go:build integration

package infrastructure

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/u-huey/elc-go/internal/redirect/domain"
)

// Everything runs in one transaction that is rolled back; the ledger triggers
// fill `urls` for the rows inserted here.
func TestSitemapEntries(t *testing.T) {
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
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
	group := id(`INSERT INTO group_categories (name, slug) VALUES ('g','zz-group')`)
	emptyGroup := id(`INSERT INTO group_categories (name, slug) VALUES ('g2','zz-group-empty')`)
	cat := id(`INSERT INTO categories (name, slug, group_id) VALUES ('c','zz-cat',$1)`, group)
	id(`INSERT INTO categories (name, slug, group_id) VALUES ('c2','zz-cat-empty',$1)`, emptyGroup)
	hidden := id(`INSERT INTO categories (name, slug, is_hidden) VALUES ('c3','zz-cat-hidden',true)`)
	brand := id(`INSERT INTO brands (name, slug) VALUES ('b','zz-brand')`)
	id(`INSERT INTO brands (name, slug) VALUES ('b2','zz-brand-empty')`)
	product := `INSERT INTO products (name, slug, category_id, brand_id, status, facet_tokens) VALUES ('p',$1,$2,$3,$4,$5)`
	id(product, "zz-product", cat, brand, "published", []string{"zz:1"})
	id(product, "zz-product-draft", cat, brand, "draft", []string{"zz:2"})
	id(product, "zz-product-hidden-cat", hidden, brand, "published", []string{})
	hp := `INSERT INTO hp_pages (name, slug, category_ids, brand_ids, attribute_code, attribute_values) VALUES ('h',$1,$2::uuid[],$3::uuid[],'zz',$4)`
	id(hp, "zz-hp", []string{cat}, []string{brand}, []string{"1"})
	id(hp, "zz-hp-empty", []string{cat}, []string{brand}, []string{"2"})
	id(`INSERT INTO news (title, slug, is_published) VALUES ('n','zz-news',true)`)
	id(`INSERT INTO news (title, slug, is_published) VALUES ('n2','zz-news-draft',false)`)

	entries, err := sitemapEntries(ctx, tx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range entries {
		got[e.Path] = string(e.Group)
		if e.Path == "/tin-tuc/zz-news" && e.LastMod == nil {
			t.Error("news has no lastmod")
		}
	}
	want := map[string]string{
		"/san-pham/zz-group": "categories", "/san-pham/zz-group-empty": "",
		"/san-pham/zz-cat": "categories", "/san-pham/zz-cat-empty": "", "/san-pham/zz-cat-hidden": "",
		"/san-pham/zz-brand": "categories", "/san-pham/zz-brand-empty": "",
		"/san-pham/zz-product": "products", "/san-pham/zz-product-draft": "",
		"/san-pham/zz-product-hidden-cat": "products",
		"/san-pham/zz-hp":                 "categories", "/san-pham/zz-hp-empty": "",
		"/tin-tuc/zz-news": "posts", "/tin-tuc/zz-news-draft": "",
	}
	for path, group := range want {
		if got[path] != group {
			t.Errorf("%s: got group %q, want %q", path, got[path], group)
		}
	}

	reasons := map[string]domain.NoindexReason{
		"/san-pham/zz-group":              "",
		"/san-pham/zz-group-empty":        domain.NoindexNoProducts,
		"/san-pham/zz-cat-hidden":         domain.NoindexHidden,
		"/san-pham/zz-brand-empty":        domain.NoindexNoProducts,
		"/san-pham/zz-hp-empty":           domain.NoindexNoProducts,
		"/san-pham/zz-product-hidden-cat": "",
		"/san-pham/zz-not-in-ledger":      "",
	}
	for path, reason := range reasons {
		got, err := noindexReason(ctx, tx, path)
		if err != nil || got != reason {
			t.Errorf("%s: got reason %q (%v), want %q", path, got, err, reason)
		}
	}

	page, err := listURLs(ctx, tx, domain.URLFilter{Search: "/zz-", Noindex: true, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]domain.NoindexReason{}
	for _, u := range page.Items {
		listed[u.Path] = u.NoindexReason
	}
	// zz-cat-empty, zz-cat-hidden, zz-group-empty, zz-brand-empty, zz-hp-empty
	if page.Total != 5 || page.Noindex != 5 || len(listed) != 5 || listed["/san-pham/zz-cat-hidden"] != domain.NoindexHidden {
		t.Errorf("noindex list: total=%d count=%d items=%v", page.Total, page.Noindex, listed)
	}
	all, err := listURLs(ctx, tx, domain.URLFilter{Search: "/zz-", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if all.Noindex != 5 || all.Total <= 5 {
		t.Errorf("unfiltered: total=%d noindex=%d", all.Total, all.Noindex)
	}
}
