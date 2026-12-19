package presentation

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/u-huey/elc-go/internal/redirect/domain"
)

type fakeLive struct {
	rows map[string]*domain.LiveEntity
	err  error
}

func (f fakeLive) LiveEntity(_ context.Context, path string) (*domain.LiveEntity, error) {
	return f.rows[path], f.err
}

func getLive(repo domain.LiveEntityRepository, target string) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	RegisterLiveEntityRoutes(r, NewLiveEntityHandler(repo))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w
}

func TestResolveReturnsTypeAndID(t *testing.T) {
	repo := fakeLive{rows: map[string]*domain.LiveEntity{
		"/san-pham/a": {Table: "group_categories", ID: "11111111-1111-1111-1111-111111111111"},
	}}
	w := getLive(repo, "/urls/resolve?path=/san-pham/a")
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	body := w.Body.String()
	for _, want := range []string{`"entity_type":"group"`, `"entity_id":"11111111-1111-1111-1111-111111111111"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body %s lacks %s", body, want)
		}
	}
}

func TestResolveNotFound(t *testing.T) {
	repo := fakeLive{rows: map[string]*domain.LiveEntity{
		"/tin-tuc/a": {Table: "news", ID: "x"}, // not a page type this endpoint resolves
	}}
	for _, target := range []string{
		"/urls/resolve?path=/san-pham/none",
		"/urls/resolve?path=/tin-tuc/a",
		"/urls/resolve",
	} {
		if w := getLive(repo, target); w.Code != 404 {
			t.Errorf("%s: status %d, want 404", target, w.Code)
		}
	}
}

func TestResolveRepoError(t *testing.T) {
	if w := getLive(fakeLive{err: errors.New("db down")}, "/urls/resolve?path=/san-pham/a"); w.Code != 500 {
		t.Errorf("status %d, want 500", w.Code)
	}
}
