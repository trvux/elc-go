//go:build integration

// Run: DATABASE_URL=... go test -tags integration ./internal/search/infrastructure/
package infrastructure

import (
	"context"
	"os"
	"slices"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5"

	search "github.com/u-huey/elc-go/internal/search/domain"
)

// One rolled-back transaction. Every row carries "zzq" so real content never matches.
func TestFindersReturnOnlyPublishedWithLedgerPath(t *testing.T) {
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

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	id := func(sql string, args ...any) (out string) {
		t.Helper()
		if err := tx.QueryRow(ctx, sql+" RETURNING id::text", args...).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	titles := func(hits []search.Hit) []string {
		var out []string
		for _, h := range hits {
			out = append(out, h.Title)
		}
		slices.Sort(out)
		return out
	}
	find := func(f search.Finder, q string) []search.Hit {
		t.Helper()
		hits, err := f.Find(ctx, q, search.PerKind)
		if err != nil {
			t.Fatal(err)
		}
		return hits
	}

	cat := id(`INSERT INTO categories (name, slug) VALUES ('Zzq Danh mục','zzq-cat')`)
	brand := id(`INSERT INTO brands (name, slug) VALUES ('Zzq Hãng','zzq-brand')`)
	product := func(slug, name, status string) string {
		return id(`INSERT INTO products (name, slug, category_id, brand_id, status)
			VALUES ($1,$2,$3,$4,$5::product_status)`, name, slug, cat, brand, status)
	}
	live := product("zzq-fcnq18mv1", "Zzq FCNQ18MV1 âm trần", "published")
	product("zzq-draft", "Zzq nháp FCNQ18MV1", "draft")
	product("zzq-gone", "Zzq xoá FCNQ18MV1", "published")
	exec(`UPDATE products SET deleted_at = now() WHERE slug = 'zzq-gone'`)

	pf := NewProductFinder(tx)
	hits := find(pf, "FCNQ18MV1")
	if len(hits) != 1 || hits[0].ID != live {
		t.Fatalf("product: want only the published one, got %#v", hits)
	}
	if hits[0].Path != "/san-pham/zzq-fcnq18mv1" {
		t.Errorf("product path %q is not the ledger path", hits[0].Path)
	}
	if hits[0].Meta == nil || *hits[0].Meta != "Zzq Hãng · Zzq Danh mục" {
		t.Errorf("product meta = %v, want hãng · danh mục", hits[0].Meta)
	}

	// Path comes from the ledger, not from the slug: point the row elsewhere.
	exec(`UPDATE urls SET path = '/san-pham/zzq-ledger' WHERE entity_table = 'products' AND entity_id = $1 AND status = 'live'`, live)
	if hits := find(pf, "FCNQ18MV1"); len(hits) != 1 || hits[0].Path != "/san-pham/zzq-ledger" {
		t.Fatalf("product path must come from urls, got %#v", hits)
	}
	// No live ledger row, no hit.
	exec(`UPDATE urls SET status = 'draft' WHERE entity_table = 'products' AND entity_id = $1`, live)
	if hits := find(pf, "FCNQ18MV1"); len(hits) != 0 {
		t.Fatalf("product without a live ledger row must not be returned: %#v", hits)
	}

	ptype := id(`INSERT INTO project_type (name, slug) VALUES ('Zzq Văn phòng','zzq-type')`)
	exec(`INSERT INTO projects (title, slug, project_type_id, province, is_published, client_name)
		VALUES ('Zzq Công ty Alpha', 'zzq-pub', $1, 'Đà Nẵng', true, 'Công ty Alpha'),
		       ('Zzq Công ty Beta nháp', 'zzq-draft-p', $1, 'Huế', false, 'Beta'),
		       ('Zzq Công ty Gamma xoá', 'zzq-del-p', $1, 'Huế', true, 'Gamma')`, ptype)
	exec(`UPDATE projects SET deleted_at = now() WHERE slug = 'zzq-del-p'`)
	ph := find(NewProjectFinder(tx), "zzq công ty")
	if got := titles(ph); !slices.Equal(got, []string{"Zzq Công ty Alpha"}) {
		t.Fatalf("project titles = %v, want only the published one", got)
	}
	if ph[0].Meta == nil || *ph[0].Meta != "Zzq Văn phòng · Đà Nẵng" || ph[0].Path != "/du-an/zzq-pub" {
		t.Errorf("project meta/path = %v / %q", ph[0].Meta, ph[0].Path)
	}
	// Accent-insensitive.
	if got := find(NewProjectFinder(tx), "zzq cong ty alpha"); len(got) != 1 {
		t.Errorf("unaccented query found %d projects, want 1", len(got))
	}

	exec(`INSERT INTO services (title, slug, is_published) VALUES ('Zzq Bảo trì', 'zzq-svc', true), ('Zzq Bảo trì nháp', 'zzq-svc-d', false)`)
	if got := titles(find(NewServiceFinder(tx), "zzq bảo trì")); !slices.Equal(got, []string{"Zzq Bảo trì"}) {
		t.Errorf("service titles = %v", got)
	}
	exec(`INSERT INTO news (title, slug, is_published) VALUES ('Zzq Tin mới', 'zzq-news', true), ('Zzq Tin nháp', 'zzq-news-d', false)`)
	if got := titles(find(NewNewsFinder(tx), "zzq tin")); !slices.Equal(got, []string{"Zzq Tin mới"}) {
		t.Errorf("news titles = %v", got)
	}

	// LIKE characters in the query are literal.
	if got := find(NewNewsFinder(tx), "z%q"); len(got) != 0 {
		t.Errorf("%% must not act as a wildcard, got %v", titles(got))
	}
	// The limit is honoured.
	for _, s := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		exec(`INSERT INTO news (title, slug, is_published) VALUES ($1, $2, true)`, "Zzq Nhiều "+s, "zzq-many-"+s)
	}
	if got := find(NewNewsFinder(tx), "zzq nhiều"); len(got) != search.PerKind {
		t.Errorf("limit: got %d, want %d", len(got), search.PerKind)
	}
}

func TestBranchPageCategoryFinders(t *testing.T) {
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
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	find := func(f search.Finder, q string) []search.Hit {
		t.Helper()
		hits, err := f.Find(ctx, q, search.PerKind)
		if err != nil {
			t.Fatal(err)
		}
		return hits
	}
	names := func(hits []search.Hit) []string {
		var out []string
		for _, h := range hits {
			out = append(out, h.Title)
		}
		slices.Sort(out)
		return out
	}

	// Branches: found by name, address, ward or province; every word must match.
	branch := func(name, slug, address, province, ward string, published bool) {
		exec(`INSERT INTO branches (name, slug, address, province_name, ward_name, is_published,
			phone, email, maps_url, maps_embed, description)
			VALUES ($1,$2,$3,$4,$5,$6,'0','a@b.c','u','e','{}'::jsonb)`, name, slug, address, province, ward, published)
	}
	branch("Zzq Chi nhánh Đà Nẵng", "zzq-dn", "12 Nguyễn Văn Linh", "Thành phố Đà Nẵng", "Hải Châu", true)
	branch("Zzq Chi nhánh Huế", "zzq-hue", "5 Lê Lợi", "Thành phố Huế", "Phú Hội", true)
	branch("Zzq Chi nhánh nháp Đà Nẵng", "zzq-dn-d", "1 Nháp", "Thành phố Đà Nẵng", "", false)
	branch("Zzq Chi nhánh xoá Đà Nẵng", "zzq-dn-x", "2 Xoá", "Thành phố Đà Nẵng", "", true)
	exec(`UPDATE branches SET deleted_at = now() WHERE slug = 'zzq-dn-x'`)
	bf := NewBranchFinder(tx)
	if got := names(find(bf, "da nang zzq")); !slices.Equal(got, []string{"Zzq Chi nhánh Đà Nẵng"}) {
		t.Errorf("branch by province = %v", got)
	}
	if got := find(bf, "nguyễn văn linh zzq"); len(got) != 1 || got[0].Path != "/thong-tin/zzq-dn" {
		t.Errorf("branch by address = %#v", got)
	}
	if h := find(bf, "hải châu zzq"); len(h) != 1 || h[0].Meta == nil || *h[0].Meta != "12 Nguyễn Văn Linh, Hải Châu, Thành phố Đà Nẵng" {
		t.Errorf("branch meta = %#v", h)
	}
	if got := find(bf, "huế đà nẵng zzq"); len(got) != 0 {
		t.Errorf("all words must match, got %v", names(got))
	}

	// Pages: static info pages, by title.
	exec(`INSERT INTO pages (title, slug, is_published) VALUES
		('Zzq Chính sách bảo hành', 'zzq-bao-hanh', true), ('Zzq Chính sách nháp', 'zzq-nhap', false)`)
	pg := find(NewPageFinder(tx), "zzq chính sách")
	if len(pg) != 1 || pg[0].Title != "Zzq Chính sách bảo hành" || pg[0].Path != "/zzq-bao-hanh" || pg[0].Meta != nil {
		t.Errorf("pages = %#v", pg)
	}

	// Categories: not hidden, not deleted, and with a published product (the
	// sitemap's own rule, so search never offers a page the site leaves out).
	var group, brand string
	if err := tx.QueryRow(ctx, `INSERT INTO group_categories (name, slug) VALUES ('Zzq Nhóm','zzq-grp') RETURNING id::text`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO brands (name, slug) VALUES ('Zzq Hãng','zzq-b') RETURNING id::text`).Scan(&brand); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO categories (name, slug, group_id, is_hidden) VALUES
		('Zzq Máy lạnh âm trần', 'zzq-am-tran', $1, false),
		('Zzq Máy lạnh ẩn', 'zzq-an', $1, true),
		('Zzq Máy lạnh trống', 'zzq-trong', $1, false),
		('Zzq Máy lạnh xoá', 'zzq-xoa', $1, false)`, group)
	exec(`UPDATE categories SET deleted_at = now() WHERE slug = 'zzq-xoa'`)
	for _, slug := range []string{"zzq-am-tran", "zzq-an", "zzq-xoa"} {
		exec(`INSERT INTO products (name, slug, category_id, brand_id, status)
			SELECT 'Zzq sp ' || $1, 'zzq-sp-' || $1, id, $2, 'published' FROM categories WHERE slug = $1`, slug, brand)
	}
	cats := find(NewCategoryFinder(tx), "zzq máy lạnh")
	if len(cats) != 1 || cats[0].Title != "Zzq Máy lạnh âm trần" || cats[0].Path != "/san-pham/zzq-am-tran" {
		t.Fatalf("categories = %#v", cats)
	}
	if cats[0].Meta == nil || *cats[0].Meta != "Zzq Nhóm" {
		t.Errorf("category meta = %v, want group name", cats[0].Meta)
	}
}

// hardeningFixture is one rolled-back transaction holding one published item of
// every kind, all named "Zzq ...".
func hardeningFixture(t *testing.T) (context.Context, pgx.Tx, func(string, ...any)) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal("connect failed")
	}
	t.Cleanup(func() { conn.Close(ctx) })
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback(ctx) }) //nolint:errcheck
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO group_categories (name, slug) VALUES ('Zzq Nhóm','zzq-grp')`)
	exec(`INSERT INTO categories (name, slug, group_id) SELECT 'Zzq Danh mục','zzq-cat', id FROM group_categories WHERE slug='zzq-grp'`)
	exec(`INSERT INTO brands (name, slug) VALUES ('Zzq Hãng','zzq-brand')`)
	exec(`INSERT INTO products (name, slug, category_id, brand_id, status)
		SELECT 'Zzq Máy', 'zzq-may', c.id, b.id, 'published' FROM categories c, brands b WHERE c.slug='zzq-cat' AND b.slug='zzq-brand'`)
	exec(`INSERT INTO project_type (name, slug) VALUES ('Zzq Loại','zzq-type')`)
	exec(`INSERT INTO projects (title, slug, is_published) VALUES ('Zzq Dự án','zzq-proj', true)`)
	exec(`INSERT INTO services (title, slug, is_published) VALUES ('Zzq Dịch vụ','zzq-svc', true)`)
	exec(`INSERT INTO news (title, slug, is_published) VALUES ('Zzq Tin','zzq-news', true)`)
	exec(`INSERT INTO pages (title, slug, is_published) VALUES ('Zzq Trang','zzq-page', true)`)
	exec(`INSERT INTO branches (name, slug, address, province_name, is_published, phone, email, maps_url, maps_embed, description)
		VALUES ('Zzq Chi nhánh','zzq-branch','1 Phố','Zzq Tỉnh',true,'0','a@b.c','u','e','{}'::jsonb)`)
	return ctx, tx, exec
}

type kindCase struct {
	table, slug string
	finder      func(querier) search.Finder
	query       string
}

var allKinds = []kindCase{
	{"products", "zzq-may", func(q querier) search.Finder { return NewProductFinder(q) }, "zzq máy"},
	{"projects", "zzq-proj", func(q querier) search.Finder { return NewProjectFinder(q) }, "zzq dự án"},
	{"services", "zzq-svc", func(q querier) search.Finder { return NewServiceFinder(q) }, "zzq dịch vụ"},
	{"news", "zzq-news", func(q querier) search.Finder { return NewNewsFinder(q) }, "zzq tin"},
	{"branches", "zzq-branch", func(q querier) search.Finder { return NewBranchFinder(q) }, "zzq chi nhánh"},
	{"pages", "zzq-page", func(q querier) search.Finder { return NewPageFinder(q) }, "zzq trang"},
	{"categories", "zzq-cat", func(q querier) search.Finder { return NewCategoryFinder(q) }, "zzq danh mục"},
}

func TestEveryKindNeedsALiveLedgerRow(t *testing.T) {
	ctx, tx, exec := hardeningFixture(t)
	for _, k := range allKinds {
		hits, err := k.finder(tx).Find(ctx, k.query, search.PerKind)
		if err != nil || len(hits) != 1 {
			t.Fatalf("%s: before: %v %#v", k.table, err, hits)
		}
		exec(`UPDATE urls SET status = 'draft' WHERE entity_table = $1 AND entity_id = $2::uuid`, k.table, hits[0].ID)
		hits, err = k.finder(tx).Find(ctx, k.query, search.PerKind)
		if err != nil || len(hits) != 0 {
			t.Errorf("%s: a row whose ledger entry is not live was returned: %v %#v", k.table, err, hits)
		}
	}
}

func TestTwoLiveLedgerRowsGiveOneHit(t *testing.T) {
	ctx, tx, exec := hardeningFixture(t)
	for i, k := range allKinds {
		hits, err := k.finder(tx).Find(ctx, k.query, search.PerKind)
		if err != nil || len(hits) != 1 {
			t.Fatalf("%s: before: %v %#v", k.table, err, hits)
		}
		first := hits[0].Path
		exec(`INSERT INTO urls (path, status, entity_table, entity_id) VALUES ($1, 'live', $2, $3::uuid)`,
			"/zzq-second-"+strconv.Itoa(i), k.table, hits[0].ID)
		hits, err = k.finder(tx).Find(ctx, k.query, search.PerKind)
		if err != nil || len(hits) != 1 {
			t.Errorf("%s: want one hit for one entity, got %d: %v", k.table, len(hits), err)
			continue
		}
		if hits[0].Path != first && hits[0].Path > first {
			t.Errorf("%s: path %q is not stable (first was %q)", k.table, hits[0].Path, first)
		}
	}
}

func TestLikeCharactersAreLiteral(t *testing.T) {
	ctx, tx, _ := hardeningFixture(t)
	for _, k := range allKinds {
		for _, q := range []string{"%%", "__", "zzq%", "z_q"} {
			if k.table == "products" && q == "zzq%" {
				continue // product search drops punctuation like /products does; it is not a wildcard
			}
			hits, err := k.finder(tx).Find(ctx, q, search.PerKind)
			if err != nil || len(hits) != 0 {
				t.Errorf("%s q=%q: want nothing, got %v %#v", k.table, q, err, hits)
			}
		}
	}
}

func TestProductMetaLeavesOutHiddenCategoryAndDeletedBrand(t *testing.T) {
	ctx, tx, exec := hardeningFixture(t)
	meta := func() *string {
		t.Helper()
		hits, err := NewProductFinder(tx).Find(ctx, "zzq máy", search.PerKind)
		if err != nil || len(hits) != 1 {
			t.Fatalf("product must still be found: %v %#v", err, hits)
		}
		return hits[0].Meta
	}
	if m := meta(); m == nil || *m != "Zzq Hãng · Zzq Danh mục" {
		t.Fatalf("meta = %v", m)
	}
	exec(`UPDATE categories SET is_hidden = true WHERE slug = 'zzq-cat'`)
	if m := meta(); m == nil || *m != "Zzq Hãng" {
		t.Errorf("hidden category leaked into meta: %v", m)
	}
	exec(`UPDATE categories SET is_hidden = false, deleted_at = now() WHERE slug = 'zzq-cat'`)
	if m := meta(); m == nil || *m != "Zzq Hãng" {
		t.Errorf("deleted category leaked into meta: %v", m)
	}
	exec(`UPDATE categories SET deleted_at = NULL WHERE slug = 'zzq-cat'`)
	exec(`UPDATE brands SET deleted_at = now() WHERE slug = 'zzq-brand'`)
	if m := meta(); m == nil || *m != "Zzq Danh mục" {
		t.Errorf("deleted brand leaked into meta: %v", m)
	}
	exec(`UPDATE categories SET is_hidden = true WHERE slug = 'zzq-cat'`)
	if m := meta(); m != nil {
		t.Errorf("meta should be absent, got %q", *m)
	}
}

func TestCategoryMetaLeavesOutHiddenGroup(t *testing.T) {
	ctx, tx, exec := hardeningFixture(t)
	exec(`UPDATE group_categories SET is_hidden = true WHERE slug = 'zzq-grp'`)
	hits, err := NewCategoryFinder(tx).Find(ctx, "zzq danh mục", search.PerKind)
	if err != nil || len(hits) != 1 || hits[0].Meta != nil {
		t.Errorf("hidden group name leaked: %v %#v", err, hits)
	}
}
