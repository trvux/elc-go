package infrastructure

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/trvux/elc-go/internal/redirect/domain"
)

var _ domain.SitemapRepository = (*PostgresRepository)(nil)

// Live paths of the ledger, minus those whose page is served noindex
// (elc-temp app/(public)/san-pham/[slug]/page.tsx): hidden categories and
// groups, and brand/category/group/hp_page listings with no published product.
// Change the rule there and here together.
const sitemapQuery = `
WITH published AS (
    SELECT category_id, brand_id, facet_tokens FROM products
    WHERE status = 'published' AND deleted_at IS NULL
),
content (tbl, id, grp, updated_at, indexable) AS (
    SELECT 'branches', id, 'pages', updated_at, true FROM branches
    UNION ALL SELECT 'pages', id, 'pages', updated_at, true FROM pages
    UNION ALL SELECT 'services', id, 'pages', updated_at, true FROM services
    UNION ALL SELECT 'products', id, 'products', updated_at, true FROM products
    UNION ALL SELECT 'news', id, 'posts', updated_at, true FROM news
    UNION ALL SELECT 'projects', id, 'posts', updated_at, true FROM projects
    UNION ALL SELECT 'project_type', id, 'posts', updated_at, true FROM project_type
    UNION ALL SELECT 'brands', b.id, 'categories', b.updated_at,
        EXISTS (SELECT 1 FROM published p WHERE p.brand_id = b.id)
        FROM brands b
    UNION ALL SELECT 'categories', c.id, 'categories', c.updated_at,
        c.is_hidden IS NOT TRUE AND EXISTS (SELECT 1 FROM published p WHERE p.category_id = c.id)
        FROM categories c
    UNION ALL SELECT 'group_categories', g.id, 'categories', g.updated_at,
        g.is_hidden IS NOT TRUE AND EXISTS (
            SELECT 1 FROM categories c JOIN published p ON p.category_id = c.id
            WHERE c.group_id = g.id AND c.is_hidden IS NOT TRUE AND c.deleted_at IS NULL)
        FROM group_categories g
    UNION ALL SELECT 'hp_pages', h.id, 'categories', h.updated_at,
        EXISTS (SELECT 1 FROM published p
            WHERE (COALESCE(cardinality(h.category_ids), 0) = 0 OR p.category_id = ANY (h.category_ids))
              AND (COALESCE(cardinality(h.brand_ids), 0) = 0 OR p.brand_id = ANY (h.brand_ids))
              AND (COALESCE(h.attribute_code, '') = '' OR COALESCE(cardinality(h.attribute_values), 0) = 0
                   OR p.facet_tokens && ARRAY(SELECT h.attribute_code || ':' || v FROM unnest(h.attribute_values) v)))
        FROM hp_pages h
)
SELECT u.path, c.grp, c.updated_at
FROM urls u
JOIN content c ON c.tbl = u.entity_table AND c.id = u.entity_id
WHERE u.status = 'live' AND c.indexable
ORDER BY u.path`

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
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
