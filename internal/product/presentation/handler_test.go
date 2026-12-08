package presentation

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/trvux/elc-go/internal/platform/httpserver"
	"github.com/trvux/elc-go/internal/product/domain"
)

// stubRepo answers only the reads these tests exercise; embedding the
// interface makes any other call panic, which is what we want here.
type stubRepo struct {
	domain.ProductRepository
	rows       []*domain.ProductWithRelations
	lastFilter domain.ProductFilter
}

func (s *stubRepo) GetAll(_ context.Context, f domain.ProductFilter) (*domain.ProductListResult, error) {
	s.lastFilter = f
	return &domain.ProductListResult{Products: s.rows, TotalCount: len(s.rows)}, nil
}
func (s *stubRepo) Count(_ context.Context, f domain.ProductFilter) (int, error) {
	s.lastFilter = f
	return len(s.rows), nil
}
func (s *stubRepo) GetByID(_ context.Context, id string) (*domain.ProductWithRelations, error) {
	for _, r := range s.rows {
		if r.ID() == id {
			return r, nil
		}
	}
	return nil, nil
}
func (s *stubRepo) GetBySlug(_ context.Context, slug string) (*domain.ProductWithRelations, error) {
	for _, r := range s.rows {
		if r.Slug() == slug {
			return r, nil
		}
	}
	return nil, nil
}
func (s *stubRepo) GetByIDs(_ context.Context, ids []string) ([]*domain.ProductWithRelations, error) {
	var out []*domain.ProductWithRelations
	for _, r := range s.rows {
		for _, id := range ids {
			if r.ID() == id {
				out = append(out, r)
			}
		}
	}
	return out, nil
}

type fakeVerifier struct{}

func (fakeVerifier) Verify(token string) (httpserver.Claims, error) {
	switch token {
	case "staff":
		return httpserver.Claims{UserID: "u1", Role: "user"}, nil
	case "admin":
		return httpserver.Claims{UserID: "u2", Role: "admin"}, nil
	case "super":
		return httpserver.Claims{UserID: "u3", Role: "super_admin"}, nil
	case "no-perm":
		return httpserver.Claims{UserID: "u4", Role: "nobody"}, nil
	}
	return httpserver.Claims{}, errors.New("bad token")
}

// productIn builds a product with a unique id in the wanted status, the way
// the repository would hand it back from the database.
func productIn(t *testing.T, slug string, status domain.ProductStatus) *domain.ProductWithRelations {
	t.Helper()
	p := domain.RehydrateProduct("id-"+slug, "cat", "brand", "Name "+slug, "", slug, nil, nil, false,
		status, nil, 0, nil, nil, nil, nil, nil, nil, nil, nil, nil, "", time.Now(), time.Now(), nil)
	return &domain.ProductWithRelations{Product: p}
}

func newRouter(repo *stubRepo) http.Handler {
	r := chi.NewRouter()
	RegisterRoutes(r, NewProductHandler(repo, nil), fakeVerifier{})
	return r
}

func do(t *testing.T, h http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func fixture(t *testing.T) (*stubRepo, map[domain.ProductStatus]*domain.ProductWithRelations) {
	by := map[domain.ProductStatus]*domain.ProductWithRelations{}
	repo := &stubRepo{}
	for _, s := range []domain.ProductStatus{
		domain.ProductStatusDraft, domain.ProductStatusProposed,
		domain.ProductStatusPublished, domain.ProductStatusArchived,
	} {
		p := productIn(t, "seed-168-"+string(s), s)
		by[s] = p
		repo.rows = append(repo.rows, p)
	}
	return repo, by
}

var unpublished = []domain.ProductStatus{
	domain.ProductStatusDraft, domain.ProductStatusProposed, domain.ProductStatusArchived,
}

func TestVisitorGetsNotFoundForUnpublished(t *testing.T) {
	repo, by := fixture(t)
	h := newRouter(repo)
	for _, tok := range []string{"", "garbage", "no-perm"} {
		for _, s := range unpublished {
			p := by[s]
			if rec := do(t, h, "GET", "/products/"+p.ID(), "", tok); rec.Code != http.StatusNotFound {
				t.Errorf("token %q GET by id (%s): want 404, got %d", tok, s, rec.Code)
			}
			if rec := do(t, h, "GET", "/products/slug/"+p.Slug(), "", tok); rec.Code != http.StatusNotFound {
				t.Errorf("token %q GET by slug (%s): want 404, got %d", tok, s, rec.Code)
			}
		}
		pub := by[domain.ProductStatusPublished]
		if rec := do(t, h, "GET", "/products/"+pub.ID(), "", tok); rec.Code != http.StatusOK {
			t.Errorf("token %q published by id: want 200, got %d", tok, rec.Code)
		}
		if rec := do(t, h, "GET", "/products/slug/"+pub.Slug(), "", tok); rec.Code != http.StatusOK {
			t.Errorf("token %q published by slug: want 200, got %d", tok, rec.Code)
		}
	}
}

func TestVisitorByIDsDropsUnpublished(t *testing.T) {
	repo, by := fixture(t)
	h := newRouter(repo)
	body := `{"ids":["` + by[domain.ProductStatusDraft].ID() + `","` + by[domain.ProductStatusProposed].ID() + `","` +
		by[domain.ProductStatusArchived].ID() + `","` + by[domain.ProductStatusPublished].ID() + `"]}`

	rec := do(t, h, "POST", "/products/by-ids", body, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("by-ids: got %d", rec.Code)
	}
	out := rec.Body.String()
	for _, s := range unpublished {
		if strings.Contains(out, by[s].Slug()) {
			t.Errorf("visitor by-ids leaked %s product", s)
		}
	}
	if !strings.Contains(out, by[domain.ProductStatusPublished].Slug()) {
		t.Error("visitor by-ids must still return the published product")
	}

	rec = do(t, h, "POST", "/products/by-ids", body, "staff")
	for _, s := range unpublished {
		if !strings.Contains(rec.Body.String(), by[s].Slug()) {
			t.Errorf("staff by-ids must see %s product", s)
		}
	}
}

func TestVisitorListAndCountPinnedToPublished(t *testing.T) {
	repo, _ := fixture(t)
	h := newRouter(repo)
	for _, tok := range []string{"", "garbage", "no-perm"} {
		for _, path := range []string{
			"/products?status=draft&include_deleted=true",
			"/products/count?status=proposed&include_deleted=true",
			"/products",
		} {
			do(t, h, "GET", path, "", tok)
			f := repo.lastFilter
			if f.Status == nil || *f.Status != domain.ProductStatusPublished || f.IncludeDeleted {
				t.Errorf("token %q %s: filter must be pinned to published/non-deleted, got %+v", tok, path, f)
			}
		}
	}
}

func TestStaffAndAdminKeepFullControl(t *testing.T) {
	repo, by := fixture(t)
	h := newRouter(repo)
	for _, tok := range []string{"staff", "admin", "super"} {
		do(t, h, "GET", "/products?status=draft&include_deleted=true", "", tok)
		f := repo.lastFilter
		if f.Status == nil || *f.Status != domain.ProductStatusDraft || !f.IncludeDeleted {
			t.Errorf("token %q: filter must be honoured, got %+v", tok, f)
		}
		do(t, h, "GET", "/products", "", tok)
		if repo.lastFilter.Status != nil {
			t.Errorf("token %q: no status filter expected by default, got %v", tok, *repo.lastFilter.Status)
		}
		for _, s := range unpublished {
			if rec := do(t, h, "GET", "/products/"+by[s].ID(), "", tok); rec.Code != http.StatusOK {
				t.Errorf("token %q by id (%s): want 200, got %d", tok, s, rec.Code)
			}
			if rec := do(t, h, "GET", "/products/slug/"+by[s].Slug(), "", tok); rec.Code != http.StatusOK {
				t.Errorf("token %q by slug (%s): want 200, got %d", tok, s, rec.Code)
			}
		}
	}
}
