package domain

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/trvux/elc-go/internal/platform/apperr"
)

const maxSearchTerm = 200

// personal matches what a shopper may type about themselves: an email, a
// Vietnamese phone number however it is spaced, or 8+ digits in a row.
var personal = regexp.MustCompile(`@|(?:\+84|\b0)(?:[ .\-]?\d){8,}|\d{8,}`)

// NewSearchEvent keeps the term, lower-cased and single-spaced, where a viewed
// item keeps its id. keep is false for a term that must not be stored.
func NewSearchEvent(term *string, results *int, pagePath, sessionID *string) (event *Event, keep bool, err error) {
	if term == nil || results == nil || *results < 0 {
		return nil, false, apperr.NewValidationError("validation failed", map[string][]string{
			"search": {"search_term and a result_count of 0 or more are required"},
		})
	}
	clean := strings.ToLower(strings.Join(strings.Fields(*term), " "))
	if clean == "" || utf8.RuneCountInString(clean) > maxSearchTerm || personal.MatchString(clean) ||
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
