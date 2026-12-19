package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	search "github.com/u-huey/elc-go/internal/search/domain"
)

type fakeFinder struct {
	kind  search.Kind
	hits  []search.Hit
	err   error
	calls int
	limit int
}

func (f *fakeFinder) Kind() search.Kind { return f.kind }
func (f *fakeFinder) Find(_ context.Context, _ string, limit int) ([]search.Hit, error) {
	f.calls++
	f.limit = limit
	return f.hits, f.err
}

func hit(k search.Kind, id string) search.Hit {
	return search.Hit{Kind: k, ID: id, Title: id, Path: "/x/" + id}
}

func TestShortQueryReturnsEmptyWithoutSearching(t *testing.T) {
	f := &fakeFinder{kind: search.KindProduct, hits: []search.Hit{hit(search.KindProduct, "a")}}
	svc := New(nil, f)
	for _, q := range []string{"", "a", "  a ", "ạ"} {
		got := svc.Search(context.Background(), q)
		if got == nil || len(got) != 0 {
			t.Errorf("q=%q: want empty non-nil, got %#v", q, got)
		}
	}
	if f.calls != 0 {
		t.Errorf("finder called %d times for short queries", f.calls)
	}
}

func TestOneFailingKindIsDropped(t *testing.T) {
	ok := &fakeFinder{kind: search.KindProduct, hits: []search.Hit{hit(search.KindProduct, "p1")}}
	bad := &fakeFinder{kind: search.KindNews, err: errors.New("db down")}
	got := New(nil, ok, bad).Search(context.Background(), "daikin")
	if len(got) != 1 || got[0].ID != "p1" {
		t.Fatalf("want only the product hit, got %#v", got)
	}
}

func TestAllKindsFailingStillReturnsEmptyList(t *testing.T) {
	got := New(nil, &fakeFinder{kind: search.KindNews, err: errors.New("x")}).Search(context.Background(), "abc")
	if got == nil || len(got) != 0 {
		t.Fatalf("want empty non-nil, got %#v", got)
	}
}

func TestResultsKeepFinderOrderAndLimitAtFive(t *testing.T) {
	var many []search.Hit
	for _, id := range []string{"1", "2", "3", "4", "5", "6", "7"} {
		many = append(many, hit(search.KindProject, id))
	}
	a := &fakeFinder{kind: search.KindProduct, hits: []search.Hit{hit(search.KindProduct, "p")}}
	b := &fakeFinder{kind: search.KindProject, hits: many} // a finder that ignores the limit
	got := New(nil, a, b).Search(context.Background(), "abc")
	if a.limit != search.PerKind || b.limit != search.PerKind {
		t.Errorf("finders asked for limit %d/%d, want %d", a.limit, b.limit, search.PerKind)
	}
	if len(got) != 1+search.PerKind {
		t.Fatalf("want %d hits, got %d", 1+search.PerKind, len(got))
	}
	if got[0].Kind != search.KindProduct || got[1].Kind != search.KindProject {
		t.Errorf("order not kept: %#v", got)
	}
}

// blockingFinder waits for its context, like a query that hangs.
type blockingFinder struct{ kind search.Kind }

func (b blockingFinder) Kind() search.Kind { return b.kind }
func (b blockingFinder) Find(ctx context.Context, _ string, _ int) ([]search.Hit, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestSlowKindIsDroppedAfterTimeout(t *testing.T) {
	ok := &fakeFinder{kind: search.KindProduct, hits: []search.Hit{hit(search.KindProduct, "p1")}}
	svc := New(nil, ok, blockingFinder{kind: search.KindNews})
	svc.timeout = 50 * time.Millisecond
	start := time.Now()
	got := svc.Search(context.Background(), "daikin")
	if time.Since(start) > 2*time.Second {
		t.Fatalf("search waited %v for a hung kind", time.Since(start))
	}
	if len(got) != 1 || got[0].ID != "p1" {
		t.Fatalf("want only the fast kind, got %#v", got)
	}
}

func TestCancelledRequestReturnsEmptyList(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got := New(nil, blockingFinder{kind: search.KindNews}).Search(ctx, "daikin")
	if got == nil || len(got) != 0 {
		t.Fatalf("want empty non-nil, got %#v", got)
	}
}

type recordingFinder struct{ q string }

func (*recordingFinder) Kind() search.Kind { return search.KindProduct }
func (r *recordingFinder) Find(_ context.Context, q string, _ int) ([]search.Hit, error) {
	r.q = q
	return nil, nil
}

func TestLongQueryIsCutAt100Runes(t *testing.T) {
	r := &recordingFinder{}
	New(nil, r).Search(context.Background(), strings.Repeat("đ", 500))
	if n := utf8.RuneCountInString(r.q); n != search.MaxQueryRunes {
		t.Fatalf("finder got %d runes, want %d", n, search.MaxQueryRunes)
	}
	if !utf8.ValidString(r.q) {
		t.Fatal("cut in the middle of a character")
	}
}
