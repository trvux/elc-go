package domain

import (
	"context"
	"time"
)

// Routing 1.7 (elc-temp#70): hand edits wait in a shared draft until published;
// a publish is a numbered version; every change to a redirect is kept.

// Actors that are not a person, as written by the history trigger (migration 000009).
const (
	ActorSlugChange = "auto:slug" // the slug-change trigger (migration 000002)
	ActorSQL        = "sql"       // SQL typed by hand, a migration
)

type DraftAction string

const (
	DraftUpsert DraftAction = "upsert" // create the redirect, or change it
	DraftDelete DraftAction = "delete"
)

// Draft is one pending change, keyed by its source path.
type Draft struct {
	FromPath     string
	Action       DraftAction
	ToPath       string // empty for a delete
	IsActive     bool
	Note         string
	RestoredFrom *int64 // set when a restore wrote this row
	DraftedBy    string
	DraftedAt    time.Time
}

// RedirectState is a redirect row as the history keeps it.
type RedirectState struct {
	ToPath   string `json:"to_path"`
	IsActive bool   `json:"is_active"`
	Source   string `json:"source"`
	Note     string `json:"note"`
}

// Change is one row of history. Before or After is nil when the redirect did not exist.
type Change struct {
	Seq       int64
	FromPath  string
	Before    *RedirectState
	After     *RedirectState
	Actor     string // user id, ActorSlugChange or ActorSQL
	ActorName string // the user's name or email, empty for the other actors
	VersionID *int64 // nil for changes made outside a publish
	ChangedAt time.Time
}

type Version struct {
	ID              int64
	PublishedBy     string
	PublishedByName string
	PublishedAt     time.Time
	Note            string
	RestoredFrom    *int64
	Changes         int
}

// Release is the outcome of a publish, or of its preview (nothing kept).
type Release struct {
	Version   *Version
	Changes   []Change
	Committed bool
}

// RestoreItem is what restoring a version does to one path: put State back
// (nil = no redirect). ChangedOutside: SQL by hand changed the path since, and
// the restore would undo that too. SlugChanged: a slug change did, and the
// restore leaves the path alone.
type RestoreItem struct {
	FromPath       string
	State          *RedirectState
	ChangedOutside bool
	SlugChanged    bool
}

type HistoryFilter struct {
	FromPath  string
	VersionID int64 // 0 = any
	Limit     int
}

// ReleaseRepository keeps the draft, the versions and the history.
type ReleaseRepository interface {
	Repository
	ListDrafts(ctx context.Context) ([]Draft, error)
	// PutDraft saves d and sets its DraftedAt.
	PutDraft(ctx context.Context, d *Draft) error
	// DiscardDrafts removes the draft row for fromPath, or every row when fromPath is "".
	DiscardDrafts(ctx context.Context, fromPath string) error
	// WithDraftLock runs fn in one transaction that holds the release lock, so draft
	// edits never interleave with a publish or with each other.
	WithDraftLock(ctx context.Context, fn func(tx ReleaseRepository) error) error
	// InRelease runs fn in one transaction that holds the release lock and records
	// every change to redirects under a new version published by actor. The
	// transaction commits only when commit is true and fn returns nil; otherwise
	// nothing is kept and the result is a preview. fn may set v.RestoredFrom.
	InRelease(ctx context.Context, actor, note string, commit bool, fn func(tx ReleaseRepository, v *Version) error) (*Release, error)
	ListVersions(ctx context.Context, limit, offset int) ([]Version, int, error)
	GetVersion(ctx context.Context, id int64) (*Version, error)
	History(ctx context.Context, f HistoryFilter) ([]Change, error)
	// RestorePlan lists the paths that versions after id changed, with their state at id.
	RestorePlan(ctx context.Context, id int64) ([]RestoreItem, error)
}
