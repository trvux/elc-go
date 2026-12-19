package infrastructure

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/u-huey/elc-go/internal/redirect/domain"
)

var _ domain.SitemapRepository = (*PostgresRepository)(nil)

// contentCTE is the one place that decides which pages are served noindex; the
// web app asks for the answer (GET /indexability, GET /sitemap). reason is a
// domain.NoindexReason: hidden categories and groups, and
// brand/category/group/hp_page listings with no published product.
const contentCTE = `
WITH published AS (
    SELECT category_id, brand_id, facet_tokens FROM products
    WHERE status = 'published' AND deleted_at IS NULL
),
content (tbl, id, grp, updated_at, reason) AS (
    SELECT 'branches', id, 'pages', updated_at, '' FROM branches
    UNION ALL SELECT 'pages', id, 'pages', updated_at, '' FROM pages
    UNION ALL SELECT 'services', id, 'pages', updated_at, '' FROM services
    UNION ALL SELECT 'products', id, 'products', updated_at, '' FROM products
    UNION ALL SELECT 'news', id, 'posts', updated_at, '' FROM news
    UNION ALL SELECT 'projects', id, 'posts', updated_at, '' FROM projects
    UNION ALL SELECT 'project_type', id, 'posts', updated_at, '' FROM project_type
    UNION ALL SELECT 'brands', b.id, 'categories', b.updated_at,
        CASE WHEN EXISTS (SELECT 1 FROM published p WHERE p.brand_id = b.id)
            THEN '' ELSE 'no_products' END
        FROM brands b
    UNION ALL SELECT 'categories', c.id, 'categories', c.updated_at,
        CASE WHEN c.is_hidden THEN 'hidden'
            WHEN EXISTS (SELECT 1 FROM published p WHERE p.category_id = c.id) THEN ''
            ELSE 'no_products' END
        FROM categories c
    UNION ALL SELECT 'group_categories', g.id, 'categories', g.updated_at,
        CASE WHEN g.is_hidden THEN 'hidden'
            WHEN EXISTS (
                SELECT 1 FROM categories c JOIN published p ON p.category_id = c.id
                WHERE c.group_id = g.id AND c.is_hidden IS NOT TRUE AND c.deleted_at IS NULL) THEN ''
            ELSE 'no_products' END
        FROM group_categories g
    UNION ALL SELECT 'hp_pages', h.id, 'categories', h.updated_at,
        CASE WHEN EXISTS (SELECT 1 FROM published p
            WHERE (COALESCE(cardinality(h.category_ids), 0) = 0 OR p.category_id = ANY (h.category_ids))
              AND (COALESCE(cardinality(h.brand_ids), 0) = 0 OR p.brand_id = ANY (h.brand_ids))
              AND (COALESCE(h.attribute_code, '') = '' OR COALESCE(cardinality(h.attribute_values), 0) = 0
                   OR p.facet_tokens && ARRAY(SELECT h.attribute_code || ':' || v FROM unnest(h.attribute_values) v)))
            THEN '' ELSE 'no_products' END
        FROM hp_pages h
)`

const sitemapQuery = contentCTE + `
SELECT u.path, c.grp, c.updated_at
FROM urls u
JOIN content c ON c.tbl = u.entity_table AND c.id = u.entity_id
WHERE u.status = 'live' AND c.reason = ''
ORDER BY u.path`

const noindexQuery = contentCTE + `
SELECT c.reason
FROM urls u
JOIN content c ON c.tbl = u.entity_table AND c.id = u.entity_id
WHERE u.status = 'live' AND u.path = $1`

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (r *PostgresRepository) SitemapEntries(ctx context.Context) ([]domain.SitemapEntry, error) {
	return sitemapEntries(ctx, r.pool)
}

func sitemapEntries(ctx context.Context, q querier) ([]domain.SitemapEntry, error) {
	rows, err := q.Query(ctx, sitemapQuery)
	if err != nil {
		return nil, fmt.Errorf("sitemap repository query: %w", err)
	}
	defer rows.Close()
	entries := []domain.SitemapEntry{}
	for rows.Next() {
		var e domain.SitemapEntry
		if err := rows.Scan(&e.Path, &e.Group, &e.LastMod); err != nil {
			return nil, fmt.Errorf("sitemap repository scan: %w", err)
		}
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sitemap repository rows: %w", err)
	}
	return entries, nil
}

func (r *PostgresRepository) NoindexReason(ctx context.Context, path string) (domain.NoindexReason, error) {
	return noindexReason(ctx, r.pool, path)
}

func noindexReason(ctx context.Context, q querier, path string) (domain.NoindexReason, error) {
	var reason domain.NoindexReason
	err := q.QueryRow(ctx, noindexQuery, path).Scan(&reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("sitemap repository noindex: %w", err)
	}
	return reason, nil
}
