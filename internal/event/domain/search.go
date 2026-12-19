package domain

import (
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/u-huey/elc-go/internal/platform/apperr"
)

const (
	maxSearchTerm = 200
	maxResults    = 1_000_000 // far past any catalog, well inside int4
)

// A phone number has 9 digits or more however it is typed: spaced, with words
// between, full-width, or without the leading 0. Product queries stay under
// that once cooling capacities are set aside.
const phoneDigits = 9

var (
	longRun = regexp.MustCompile(`\d{8,}`)
	// mobile is a number starting 03/05/07/08/09 (or 84 then 3/5/7/8/9), checked before capacities are
	// set aside: its own groups may look like one ("0909 100 000").
	mobile = regexp.MustCompile(`(?:^|\D)(?:0|84[^\d\pL]{0,3})[35789](?:[^\d\pL]{0,3}\d){8}`)
	// capacity is a round BTU figure: "9000", "12.000", "48 000", "120 000".
	capacity = regexp.MustCompile(`\b(?:[1-9]\d?[ .,]?\d00|1\d0[ .,]?000)(?:btu\b|\b)`)
)

// personal reports what a shopper may have typed about themselves.
func personal(term string) bool {
	if strings.Contains(term, "@") || longRun.MatchString(term) || mobile.MatchString(term) {
		return true
	}
	digits := 0
	for _, r := range capacity.ReplaceAllString(term, " ") {
		if unicode.IsDigit(r) {
			digits++
		}
	}
	return digits >= phoneDigits
}

// NewSearchEvent keeps the term, lower-cased and single-spaced, where a viewed
// item keeps its id. keep is false for a term that must not be stored.
func NewSearchEvent(term *string, results *int, pagePath, sessionID *string) (event *Event, keep bool, err error) {
	if term == nil || results == nil || *results < 0 || *results > maxResults {
		return nil, false, apperr.NewValidationError("validation failed", map[string][]string{
			"search": {"search_term and a result_count from 0 to 1000000 are required"},
		})
	}
	clean := strings.ToLower(strings.Join(strings.Fields(*term), " "))
	if clean == "" || utf8.RuneCountInString(clean) > maxSearchTerm || personal(clean) ||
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

// SearchTerm is one row of that report: a term on one listing page. The search
// only covers that page, so the same term can find nothing on one of them.
type SearchTerm struct {
	Term        string
	PagePath    string
	Searches    int
	ZeroResults int // searches that found nothing
	LastResults int
	LastAt      time.Time
}
