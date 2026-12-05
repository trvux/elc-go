package application

import (
	"context"
	"strings"
	"testing"

	"github.com/trvux/elc-go/internal/event/domain"
)

func logSearch(t *testing.T, term string, results int) []*domain.Event {
	t.Helper()
	repo := newFakeEventRepository()
	err := LogEvent(context.Background(), repo, domain.CreateEventInput{
		Name: domain.EventSearch, SearchTerm: &term, ResultCount: &results,
	})
	if err != nil {
		t.Fatalf("%q: %v", term, err)
	}
	stored := []*domain.Event{}
	for _, e := range repo.events {
		stored = append(stored, e)
	}
	return stored
}

// One spelling per term, so the counts add up.
func TestLogEvent_SearchStoresTheNormalizedTerm(t *testing.T) {
	for term, want := range map[string]string{
		"  Daikin   1.5HP ": "daikin 1.5hp",
		"9000-12000 btu":    "9000-12000 btu",
		"12 000 btu":        "12 000 btu",
	} {
		stored := logSearch(t, term, 3)
		if len(stored) != 1 || *stored[0].EntityID() != want {
			t.Errorf("%q: stored %v", term, stored)
		}
	}
}

// Shoppers may type who they are into the box; none of that is kept.
func TestLogEvent_SearchDropsPersonalOrUselessTerms(t *testing.T) {
	for _, term := range []string{
		"0901234567", "090 123 4567", "090.123.4567", "+84 90 123 4567", "gọi em 0901-234-567",
		"a@b.com", "12345678", "   ", strings.Repeat("a", 201), "a\x00",
	} {
		if stored := logSearch(t, term, 0); len(stored) != 0 {
			t.Errorf("%q was stored", term)
		}
	}
}

func TestLogEvent_SearchNeedsTermAndCount(t *testing.T) {
	term, negative := "daikin", -1
	for _, in := range []domain.CreateEventInput{
		{Name: domain.EventSearch},
		{Name: domain.EventSearch, SearchTerm: &term},
		{Name: domain.EventSearch, SearchTerm: &term, ResultCount: &negative},
	} {
		if err := LogEvent(context.Background(), newFakeEventRepository(), in); err == nil {
			t.Errorf("%+v: want a validation error", in)
		}
	}
}
