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

type SitemapRepository interface {
	SitemapEntries(ctx context.Context) ([]SitemapEntry, error)
}
