package domain

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/trvux/elc-go/internal/platform/apperr"
)

const (
	maxSearchTerm = 200
	maxResults    = 1_000_000 // far past any catalog, well inside int4
)

var (
	// personal matches what a shopper may type about themselves: an email, a
	// Vietnamese phone number however it is punctuated, or 8+ digits in a row.
	personal = regexp.MustCompile(`@|(?:^|\D)(?:84|0)(?:[^\d\pL]{0,3}\d){8,}|\d{8,}`)
	// thousands is "12.000" or "48 000": joined before the check, so that two
	// capacities side by side are not read as a phone number. Only round ones, so
	// the "090" of a number after "quận 7" is left alone.
	thousands = regexp.MustCompile(`\b([1-9]\d?)[ .,](\d00)\b`)
)

// NewSearchEvent keeps the term, lower-cased and single-spaced, where a viewed
// item keeps its id. keep is false for a term that must not be stored.
func NewSearchEvent(term *string, results *int, pagePath, sessionID *string) (event *Event, keep bool, err error) {
	if term == nil || results == nil || *results < 0 || *results > maxResults {
		return nil, false, apperr.NewValidationError("validation failed", map[string][]string{
			"search": {"search_term and a result_count from 0 to 1000000 are required"},
		})
	}
	clean := strings.ToLower(strings.Join(strings.Fields(*term), " "))
	if clean == "" || utf8.RuneCountInString(clean) > maxSearchTerm || personal.MatchString(thousands.ReplaceAllString(clean, "$1$2")) ||
		!utf8.ValidString(clean) || strings.ContainsRune(clean, 0) {
		return nil, false, nil
	}
	count := *results
	return &Event{
		name: EventSearch, entityID: &clean, resultCount: &count,
		pagePath: pagePath, sessionID: sessionID, createdAt: time.Now(),
	}, true, nil
}

// SearchTermFilter bounds the report of what shoppers searched for.
type SearchTermFilter struct {
	Since    time.Time
	ZeroOnly bool // only terms that found nothing at least once
	Limit    int
}

// SearchTerm is one row of that report.
type SearchTerm struct {
	Term        string
	Searches    int
	ZeroResults int // searches that found nothing
	LastResults int
	LastAt      time.Time
}
