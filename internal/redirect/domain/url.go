package domain

import (
	"context"
	"time"
)

// URLStatus is the state of one row of the URL ledger (migration 000003).
type URLStatus string

const (
	StatusLive      URLStatus = "live"
	StatusRedirect  URLStatus = "redirect"
	StatusDraft     URLStatus = "draft"
	StatusGone      URLStatus = "gone"
	StatusUndecided URLStatus = "undecided"
)

func (s URLStatus) IsValid() bool {
	switch s {
	case StatusLive, StatusRedirect, StatusDraft, StatusGone, StatusUndecided:
		return true
	default:
		return false
	}
}

// Decision is what staff may say about a path nothing answers. The database also marks
// a path gone by itself when what answered it disappears (migration 000006).
type Decision string

const (
	DecisionGone Decision = "gone" // stays 410
	DecisionUndo Decision = "undo" // forget the earlier decision
)

func (d Decision) IsValid() bool { return d == DecisionGone || d == DecisionUndo }

// Decide returns the status and keep_gone flag a row gets from a decision.
func Decide(status URLStatus, keepGone bool, d Decision) (URLStatus, bool, error) {
	switch d {
	case DecisionGone:
		if status != StatusUndecided && status != StatusDraft {
			return "", false, validationErr("decision", "chỉ đánh dấu 410 cho đường dẫn chưa quyết hoặc bản nháp")
		}
		return StatusGone, true, nil
	case DecisionUndo:
		if status != StatusGone && !keepGone {
			return "", false, validationErr("decision", "đường dẫn này không có quyết định 410 để hoàn tác")
		}
		return StatusUndecided, false, nil
	default:
		return "", false, validationErr("decision", "phải là gone hoặc undo")
	}
}

// URL is one public path the site has ever had.
type URL struct {
	Path        string
	Status      URLStatus
	KeepGone    bool
	Target      string // empty unless it redirects
	EntityTable string // empty when no content ever owned it
	Note        string
	ChangedAt   time.Time
	// NoindexReason is filled by ListURLs, for live paths only.
	NoindexReason NoindexReason
}

type URLFilter struct {
	Status URLStatus // empty = every status
	Search string    // matches path
	// Noindex keeps only live paths served noindex.
	Noindex bool
	Limit   int
	Offset  int
}

// URLPage is one page of the ledger. Counts is per status for the same search,
// ignoring the status filter, so every tab keeps its number.
type URLPage struct {
	Items  []*URL
	Total  int
	Counts map[URLStatus]int
	// Noindex is the number of noindex paths for the same search.
	Noindex int
}

type URLRepository interface {
	ListURLs(ctx context.Context, filter URLFilter) (*URLPage, error)
	// Decide applies the rule in Decide to the stored row atomically.
	// An empty note keeps the stored one.
	Decide(ctx context.Context, path string, d Decision, note string) (*URL, error)
}
