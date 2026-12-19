package presentation

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/u-huey/elc-go/internal/redirect/domain"
)

type fakeSitemap struct {
	entries []domain.SitemapEntry
	err     error
	reasons map[string]domain.NoindexReason
}

func (f fakeSitemap) SitemapEntries(context.Context) ([]domain.SitemapEntry, error) {
	return f.entries, f.err
}

func (f fakeSitemap) NoindexReason(_ context.Context, path string) (domain.NoindexReason, error) {
	return f.reasons[path], f.err
}

func getSitemap(repo domain.SitemapRepository) *httptest.ResponseRecorder {
	return get(repo, "/sitemap")
}

func get(repo domain.SitemapRepository, target string) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	RegisterSitemapRoutes(r, NewSitemapHandler(repo))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w
}

func TestSitemapIsPublicJSON(t *testing.T) {
	mod := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	w := getSitemap(fakeSitemap{entries: []domain.SitemapEntry{
		{Path: "/tin-tuc/a", Group: domain.SitemapPosts, LastMod: &mod},
		{Path: "/b", Group: domain.SitemapPages},
	}})
	want := `{"items":[{"path":"/tin-tuc/a","group":"posts","last_mod":"2026-01-02T03:04:05Z"},{"path":"/b","group":"pages"}]}`
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != want {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
}

// An error must not look like an empty site to the web app.
func TestSitemapRepositoryError(t *testing.T) {
	if w := getSitemap(fakeSitemap{err: errors.New("boom")}); w.Code != http.StatusInternalServerError {
		t.Fatalf("got %d", w.Code)
	}
}

func TestIndexability(t *testing.T) {
	repo := fakeSitemap{reasons: map[string]domain.NoindexReason{"/san-pham/a": domain.NoindexHidden}}
	for target, want := range map[string]string{
		"/indexability?path=%2Fsan-pham%2Fa": `{"index":false,"reason":"hidden"}`,
		"/indexability?path=%2Fsan-pham%2Fb": `{"index":true}`,
	} {
		w := get(repo, target)
		if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != want {
			t.Errorf("%s: got %d %s", target, w.Code, w.Body.String())
		}
	}
}

// A bad request or a failure must never read as "index it".
func TestIndexabilityErrors(t *testing.T) {
	for _, target := range []string{"/indexability", "/indexability?path=a", "/indexability?path=%2Fa%00"} {
		if w := get(fakeSitemap{}, target); w.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d", target, w.Code)
		}
	}
	if w := get(fakeSitemap{err: errors.New("boom")}, "/indexability?path=%2Fa"); w.Code != http.StatusInternalServerError {
		t.Errorf("got %d", w.Code)
	}
}
