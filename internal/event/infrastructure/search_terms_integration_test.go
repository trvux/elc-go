//go:build integration

package infrastructure

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/trvux/elc-go/internal/event/domain"
)

// Everything runs in one transaction that is rolled back.
func TestSearchTerms(t *testing.T) {
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, "DELETE FROM tracking_events WHERE event_name = 'search'"); err != nil {
		t.Fatal(err)
	}

	for _, s := range []struct {
		term    string
		results int
	}{{"zz found", 4}, {"zz found", 2}, {"zz found", 2}, {"zz missing", 0}} {
		event, keep, err := domain.NewSearchEvent(&s.term, &s.results, nil, nil)
		if err != nil || !keep {
			t.Fatal(keep, err)
		}
		if err := createEvent(ctx, tx, event); err != nil {
			t.Fatal(err)
		}
	}

	since := time.Now().Add(-time.Hour)
	all, err := searchTerms(ctx, tx, domain.SearchTermFilter{Since: since, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Term != "zz found" || all[0].Searches != 3 || all[0].ZeroResults != 0 {
		t.Errorf("all: %+v", all)
	}
	zero, err := searchTerms(ctx, tx, domain.SearchTermFilter{Since: since, Limit: 10, ZeroOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(zero) != 1 || zero[0].Term != "zz missing" || zero[0].ZeroResults != 1 || zero[0].LastResults != 0 {
		t.Errorf("zero: %+v", zero)
	}
}
