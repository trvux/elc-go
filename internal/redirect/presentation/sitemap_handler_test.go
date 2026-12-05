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

	"github.com/trvux/elc-go/internal/redirect/domain"
)

type fakeSitemap struct {
	entries []domain.SitemapEntry
	err     error
}

func (f fakeSitemap) SitemapEntries(context.Context) ([]domain.SitemapEntry, error) {
	return f.entries, f.err
}

func getSitemap(repo domain.SitemapRepository) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	RegisterSitemapRoutes(r, NewSitemapHandler(repo))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sitemap", nil))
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
