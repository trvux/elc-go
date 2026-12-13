// Package infrastructure holds one finder per kind. Every finder joins the
// `urls` ledger on a live row, so the path is the ledger's and only content the
// site actually serves can show up.
package infrastructure

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	productinfra "github.com/trvux/elc-go/internal/product/infrastructure"
	search "github.com/trvux/elc-go/internal/search/domain"
)

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// likeEscaper makes a user's text literal inside LIKE.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func likePattern(q string) string { return "%" + likeEscaper.Replace(q) + "%" }

func scanHits(rows pgx.Rows, kind search.Kind) ([]search.Hit, error) {
	defer rows.Close()
	hits := []search.Hit{}
	for rows.Next() {
		h := search.Hit{Kind: kind}
		if err := rows.Scan(&h.ID, &h.Title, &h.Meta, &h.Path); err != nil {
			return nil, err
		}
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

// ProductFinder matches name, model code, category and brand with the same
// rules as GET /products, then keeps the published ones that have a live path.
type ProductFinder struct{ pool querier }

func NewProductFinder(pool querier) *ProductFinder { return &ProductFinder{pool} }
func (*ProductFinder) Kind() search.Kind           { return search.KindProduct }

func (f *ProductFinder) Find(ctx context.Context, q string, limit int) ([]search.Hit, error) {
	ids, err := productinfra.SearchPublishedIDs(ctx, f.pool, q)
	if err != nil {
		return nil, fmt.Errorf("search products: %w", err)
	}
	if len(ids) == 0 {
		return []search.Hit{}, nil
	}
	rows, err := f.pool.Query(ctx, `
SELECT p.id::text, p.name,
       NULLIF(concat_ws(' · ', NULLIF(br.name, ''), NULLIF(c.name, '')), ''),
       u.path
FROM products p
JOIN urls u ON u.entity_table = 'products' AND u.entity_id = p.id AND u.status = 'live'
LEFT JOIN brands br ON br.id = p.brand_id
LEFT JOIN categories c ON c.id = p.category_id
WHERE p.id = ANY($1::uuid[]) AND p.deleted_at IS NULL AND p.status = 'published'
ORDER BY p.name, p.id
LIMIT $2`, ids, limit)
	if err != nil {
		return nil, fmt.Errorf("search products: %w", err)
	}
	return scanHits(rows, search.KindProduct)
}

// titleFinder serves kinds that are found by their title.
type titleFinder struct {
	pool  querier
	kind  search.Kind
	query string // $1 = LIKE pattern, $2 = limit; returns id, title, meta, path
}

func (f *titleFinder) Kind() search.Kind { return f.kind }

func (f *titleFinder) Find(ctx context.Context, q string, limit int) ([]search.Hit, error) {
	rows, err := f.pool.Query(ctx, f.query, likePattern(q), limit)
	if err != nil {
		return nil, fmt.Errorf("search %s: %w", f.kind, err)
	}
	return scanHits(rows, f.kind)
}

const titleMatch = `immutable_unaccent(x.title) ILIKE immutable_unaccent($1)`

// NewProjectFinder returns the project title as written: a project shown on the
// site has its client's consent, so the title is public. Drafts and deleted
// projects never reach it. Meta is project type · province.
func NewProjectFinder(pool querier) *titleFinder {
	return &titleFinder{pool: pool, kind: search.KindProject, query: `
SELECT x.id::text, x.title,
       NULLIF(concat_ws(' · ', NULLIF(pt.name, ''), NULLIF(x.province, '')), ''),
       u.path
FROM projects x
JOIN urls u ON u.entity_table = 'projects' AND u.entity_id = x.id AND u.status = 'live'
LEFT JOIN project_type pt ON pt.id = x.project_type_id
WHERE x.deleted_at IS NULL AND x.is_published IS NOT FALSE AND ` + titleMatch + `
ORDER BY x.is_featured DESC NULLS LAST, x.title, x.id
LIMIT $2`}
}

func NewServiceFinder(pool querier) *titleFinder {
	return &titleFinder{pool: pool, kind: search.KindService, query: `
SELECT x.id::text, x.title, NULL::text, u.path
FROM services x
JOIN urls u ON u.entity_table = 'services' AND u.entity_id = x.id AND u.status = 'live'
WHERE x.deleted_at IS NULL AND x.is_published IS NOT FALSE AND ` + titleMatch + `
ORDER BY x.title, x.id
LIMIT $2`}
}

func NewNewsFinder(pool querier) *titleFinder {
	return &titleFinder{pool: pool, kind: search.KindNews, query: `
SELECT x.id::text, x.title, NULL::text, u.path
FROM news x
JOIN urls u ON u.entity_table = 'news' AND u.entity_id = x.id AND u.status = 'live'
WHERE x.deleted_at IS NULL AND x.is_published IS NOT FALSE AND ` + titleMatch + `
ORDER BY x.created_at DESC NULLS LAST, x.id
LIMIT $2`}
}
