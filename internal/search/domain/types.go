// Package search is the public header search: a few published items of each
// kind, each with the path the url ledger gives it.
package search

import (
	"context"
	"time"
)

type Kind string

const (
	KindProduct  Kind = "product"
	KindProject  Kind = "project"
	KindService  Kind = "service"
	KindNews     Kind = "news"
	KindBranch   Kind = "branch"
	KindPage     Kind = "page"
	KindCategory Kind = "category"
)

// PerKind is how many hits one kind may return.
const PerKind = 5

// MinQueryRunes is the shortest query that is searched; shorter ones return nothing.
const MinQueryRunes = 2

// MaxQueryRunes cuts a longer query: nobody types more, and a pasted page would only cost CPU.
const MaxQueryRunes = 100

// Timeout is how long one kind may take. A kind that is slower is dropped like a failing one.
const Timeout = 3 * time.Second

// Hit is one result row. Path comes from the `urls` table, never built from a slug.
type Hit struct {
	Kind  Kind    `json:"kind"`
	ID    string  `json:"id"`
	Title string  `json:"title"`
	Meta  *string `json:"meta,omitempty"`
	Path  string  `json:"path"`
}

// Finder searches one kind. It returns published, not-deleted items only,
// at most limit of them, each with a live path.
type Finder interface {
	Kind() Kind
	Find(ctx context.Context, q string, limit int) ([]Hit, error)
}
