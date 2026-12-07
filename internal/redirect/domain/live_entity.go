package domain

import "context"

// LiveEntity is the content row a live path points to (routing 1.8, elc-temp#71).
type LiveEntity struct {
	Table string
	ID    string
}

// LiveEntityRepository finds what answers a path from the URL ledger.
type LiveEntityRepository interface {
	// LiveEntity is nil unless the ledger lists the path as live, matched exactly.
	LiveEntity(ctx context.Context, path string) (*LiveEntity, error)
}

// liveEntityKinds maps the content tables of pages the web app builds by looking a path up
// to the type name it dispatches on.
var liveEntityKinds = map[string]string{
	"products":         "product",
	"categories":       "category",
	"group_categories": "group",
	"brands":           "brand",
	"hp_pages":         "hp_page",
	"projects":         "project",
	"project_type":     "project_type",
}

// LiveEntityKind is the page type of a content table, false for tables the web app does not resolve by path.
func LiveEntityKind(table string) (string, bool) {
	k, ok := liveEntityKinds[table]
	return k, ok
}
