//go:build integration

package infrastructure

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/u-huey/elc-go/internal/event/domain"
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
		page    string
	}{
		{"zz found", 4, "/san-pham/may-lanh"}, {"zz found", 2, "/san-pham/may-lanh"}, {"zz found", 2, "/san-pham/may-lanh"},
		{"zz missing", 0, "/san-pham/lg"},
	} {
		event, keep, err := domain.NewSearchEvent(&s.term, &s.results, &s.page, nil)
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
	if len(all) != 2 || all[0].PagePath != "/san-pham/may-lanh" || all[0].Term != "zz found" || all[0].Searches != 3 || all[0].ZeroResults != 0 {
		t.Errorf("all: %+v", all)
	}
	other, results, page := "zz found", 0, "/san-pham/lg"
	event, _, _ := domain.NewSearchEvent(&other, &results, &page, nil)
	if err := createEvent(ctx, tx, event); err != nil {
		t.Fatal(err)
	}
	if rows, err := searchTerms(ctx, tx, domain.SearchTermFilter{Since: since, Limit: 10}); err != nil || len(rows) != 3 {
		t.Errorf("per page: %+v %v", rows, err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM tracking_events WHERE event_name = 'search' AND event_label = 'zz found' AND page_path = $1", page); err != nil {
		t.Fatal(err)
	}
	zero, err := searchTerms(ctx, tx, domain.SearchTermFilter{Since: since, Limit: 10, ZeroOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(zero) != 1 || zero[0].Term != "zz missing" || zero[0].ZeroResults != 1 || zero[0].LastResults != 0 {
		t.Errorf("zero: %+v", zero)
	}
}
