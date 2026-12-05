package domain

import (
	"context"
	"time"
)

// SitemapGroup is the sitemap file of the web app a path is listed in.
type SitemapGroup string

const (
	SitemapPages      SitemapGroup = "pages"
	SitemapProducts   SitemapGroup = "products"
	SitemapCategories SitemapGroup = "categories"
	SitemapPosts      SitemapGroup = "posts"
)

type SitemapEntry struct {
	Path    string
	Group   SitemapGroup
	LastMod *time.Time // content's updated_at, nil when unknown
}

// NoindexReason says why a live page is served noindex; empty means index it.
type NoindexReason string

const (
	NoindexHidden     NoindexReason = "hidden"      // category or group hidden by staff
	NoindexNoProducts NoindexReason = "no_products" // listing with no published product
)

type SitemapRepository interface {
	// NoindexReason is empty for a path the ledger does not list as live.
	NoindexReason(ctx context.Context, path string) (NoindexReason, error)
	SitemapEntries(ctx context.Context) ([]SitemapEntry, error)
}
