package presentation

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/u-huey/elc-go/internal/search/application"
	search "github.com/u-huey/elc-go/internal/search/domain"
)

type stubFinder struct{ hits []search.Hit }

func (stubFinder) Kind() search.Kind { return search.KindProduct }
func (s stubFinder) Find(context.Context, string, int) ([]search.Hit, error) {
	return s.hits, nil
}

func get(h *Handler, target string) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	RegisterRoutes(r, h)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.RemoteAddr = "203.0.113.7:1234"
	r.ServeHTTP(w, req)
	return w
}

func newHandler(hits ...search.Hit) *Handler {
	return NewHandler(application.New(nil, stubFinder{hits: hits}))
}

func TestShortQueryIsEmptyArrayNotNull(t *testing.T) {
	w := get(newHandler(search.Hit{Kind: search.KindProduct, ID: "1", Title: "t", Path: "/p"}), "/search?q=a")
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("got %d %q", w.Code, w.Body)
	}
}

func TestReturnsRowsWithoutAuth(t *testing.T) {
	meta := "Daikin · Điều hòa"
	w := get(newHandler(search.Hit{Kind: search.KindProduct, ID: "1", Title: "FCNQ18MV1", Meta: &meta, Path: "/san-pham/fcnq18mv1"}), "/search?q=fcnq")
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	for _, want := range []string{`"kind":"product"`, `"id":"1"`, `"title":"FCNQ18MV1"`, `"meta":"Daikin · Điều hòa"`, `"path":"/san-pham/fcnq18mv1"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %s", want, w.Body)
		}
	}
}

func TestMetaOmittedWhenAbsent(t *testing.T) {
	w := get(newHandler(search.Hit{Kind: search.KindNews, ID: "2", Title: "Tin", Path: "/tin-tuc/a"}), "/search?q=tin")
	if strings.Contains(w.Body.String(), `"meta"`) {
		t.Errorf("meta should be omitted: %s", w.Body)
	}
}

func TestRateLimitedPerIP(t *testing.T) {
	h := newHandler()
	var last int
	for i := 0; i < rateLimit+1; i++ {
		last = get(h, "/search?q=abc").Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("request %d: want 429, got %d", rateLimit+1, last)
	}
}
