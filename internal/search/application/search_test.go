package application

import (
	"context"
	"errors"
	"testing"

	search "github.com/trvux/elc-go/internal/search/domain"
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
