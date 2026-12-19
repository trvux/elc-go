package presentation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	attributedomain "github.com/u-huey/elc-go/internal/attribute/domain"
	"github.com/u-huey/elc-go/internal/product/domain"
)

// noAttrs: no category-scoped attribute rules, so edits always validate.
type noAttrs struct {
	attributedomain.AttributeDefinitionRepository
}

func (noAttrs) GetApplicableForCategory(context.Context, string) ([]*attributedomain.AttributeDefinition, error) {
	return nil, nil
}

// revisionRepo is stubRepo plus writes and an in-memory open revision.
type revisionRepo struct {
	*stubRepo
	updated  int
	open     map[string]*domain.Revision
	rejected []domain.Rejection
}

func newRevisionRepo(base *stubRepo) *revisionRepo {
	return &revisionRepo{stubRepo: base, open: map[string]*domain.Revision{}}
}

func (s *revisionRepo) Update(_ context.Context, p *domain.Product, _ *[]domain.ProductOptionInput, _ *[]domain.ProductVariantInput, _ *[]domain.ProductAttributeValueInput) (*domain.Product, error) {
	s.updated++
	return p, nil
}
func (s *revisionRepo) GetOpenRevision(_ context.Context, id string) (*domain.Revision, error) {
	return s.open[id], nil
}
func (s *revisionRepo) SaveOpenRevision(_ context.Context, r *domain.Revision) (*domain.Revision, error) {
	if cur := s.open[r.ProductID]; cur != nil {
		r.ID, r.Version = cur.ID, cur.Version+1
	} else {
		r.ID, r.Version = "rev-"+r.ProductID, 1
	}
	r.Status = domain.RevisionPending
	s.open[r.ProductID] = r
	return r, nil
}
func (s *revisionRepo) DeleteOpenRevision(_ context.Context, id string) (bool, error) {
	_, ok := s.open[id]
	delete(s.open, id)
	return ok, nil
}
func (s *revisionRepo) ApplyRevision(_ context.Context, p *domain.Product, _ *[]domain.ProductOptionInput, _ *[]domain.ProductVariantInput, _ *[]domain.ProductAttributeValueInput, _ string, _ int, _ time.Time, _ *string) (*domain.Product, error) {
	s.updated++
	delete(s.open, p.ID())
	return p, nil
}
func (s *revisionRepo) RejectRevision(_ context.Context, _ string, _ int, r domain.Rejection) error {
	s.open[r.ProductID].Status = domain.RevisionRejected
	s.rejected = append(s.rejected, r)
	return nil
}
func (s *revisionRepo) PendingRevisionProductIDs(_ context.Context, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, id := range ids {
		if r := s.open[id]; r != nil && r.Status == domain.RevisionPending {
			out[id] = true
		}
	}
	return out, nil
}

func revisionRouter(repo *revisionRepo) http.Handler {
	r := chi.NewRouter()
	RegisterRoutes(r, NewProductHandler(repo, noAttrs{}), fakeVerifier{})
	return r
}

func TestUpdate_ByRoleAndStatus(t *testing.T) {
	base, by := fixture(t)
	repo := newRevisionRepo(base)
	h := revisionRouter(repo)
	pub := by[domain.ProductStatusPublished]
	body := `{"name":"Tên mới"}`

	// Staff on published or archived: 202 + revision, live untouched.
	for _, s := range []domain.ProductStatus{domain.ProductStatusPublished, domain.ProductStatusArchived} {
		rec := putWithReview(t, h, "/products/"+by[s].ID(), body, "staff")
		if rec.Code != http.StatusAccepted {
			t.Fatalf("staff PUT %s: want 202, got %d %s", s, rec.Code, rec.Body.String())
		}
		for _, want := range []string{`"status":"pending"`, `"created_by":"u1"`, `"payload":{"name":"Tên mới"}`} {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("staff PUT %s: body missing %s: %s", s, want, rec.Body.String())
			}
		}
	}
	if repo.updated != 0 || pub.Name() == "Tên mới" {
		t.Fatalf("live product must not change before approval (updates=%d)", repo.updated)
	}

	// Staff on draft, admin and super_admin on published: 200, saved now.
	for _, c := range []struct{ token, id string }{
		{"staff", by[domain.ProductStatusDraft].ID()},
		{"admin", pub.ID()},
		{"super", pub.ID()},
	} {
		if rec := putWithReview(t, h, "/products/"+c.id, body, c.token); rec.Code != http.StatusOK {
			t.Errorf("%s PUT: want 200, got %d %s", c.token, rec.Code, rec.Body.String())
		}
	}
	if repo.updated != 3 {
		t.Errorf("want 3 direct saves, got %d", repo.updated)
	}
}

func TestRevisionEndpoints_Permissions(t *testing.T) {
	base, by := fixture(t)
	repo := newRevisionRepo(base)
	h := revisionRouter(repo)
	id := by[domain.ProductStatusPublished].ID()
	rev := "/products/" + id + "/revision"
	body := func(rest string) string { return `{"revision_id":"rev-` + id + `",` + rest + `}` }

	if rec := do(t, h, "GET", rev, "", "staff"); rec.Code != http.StatusNotFound {
		t.Errorf("no revision yet: want 404, got %d", rec.Code)
	}
	putWithReview(t, h, "/products/"+id, `{"name":"Tên mới"}`, "staff")

	for _, c := range []struct {
		method, path, body, token string
		want                      int
	}{
		{"GET", rev, "", "", http.StatusUnauthorized},
		{"GET", rev, "", "no-perm", http.StatusForbidden},
		{"GET", rev, "", "staff", http.StatusOK},
		{"POST", rev + "/approve", body(`"version":1`), "staff", http.StatusForbidden},
		{"POST", rev + "/reject", body(`"version":1,"reason":"x"`), "staff", http.StatusForbidden},
		{"POST", rev + "/approve", `{}`, "admin", http.StatusBadRequest},
		{"POST", rev + "/approve", `{"version":1}`, "admin", http.StatusBadRequest}, // revision_id required
		{"POST", rev + "/approve", body(`"x":1`), "admin", http.StatusBadRequest},   // version required
		{"POST", rev + "/approve", `{"revision_id":"cu","version":1}`, "admin", http.StatusConflict},
		{"POST", rev + "/reject", body(`"version":1,"reason":"  "`), "admin", http.StatusBadRequest},
		{"POST", rev + "/reject", body(`"version":1,"reason":"sai giá"`), "admin", http.StatusOK},
		{"POST", rev + "/approve", body(`"version":1`), "admin", http.StatusBadRequest}, // rejected: back with staff
	} {
		if rec := do(t, h, c.method, c.path, c.body, c.token); rec.Code != c.want {
			t.Errorf("%s %s as %q: want %d, got %d %s", c.method, c.path, c.token, c.want, rec.Code, rec.Body.String())
		}
	}
	if len(repo.rejected) != 1 || repo.rejected[0].RevisionID == nil || *repo.rejected[0].RejectedBy != "u2" {
		t.Fatalf("want one history row by u2 for the revision, got %+v", repo.rejected)
	}

	// Staff edits again → pending; admin approves → applied, gone.
	putWithReview(t, h, "/products/"+id, `{"name":"Sửa lại"}`, "staff")
	if rec := do(t, h, "POST", rev+"/approve", body(`"version":2`), "admin"); rec.Code != http.StatusOK {
		t.Fatalf("admin approve: want 200, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(t, h, "GET", rev, "", "staff"); rec.Code != http.StatusNotFound {
		t.Errorf("after approve: want 404, got %d", rec.Code)
	}

	// Discard.
	putWithReview(t, h, "/products/"+id, `{"name":"Bỏ"}`, "staff")
	if rec := do(t, h, "DELETE", rev, "", "staff"); rec.Code != http.StatusNoContent {
		t.Errorf("staff discard: want 204, got %d", rec.Code)
	}
	if rec := do(t, h, "DELETE", rev, "", "staff"); rec.Code != http.StatusNotFound {
		t.Errorf("discard twice: want 404, got %d", rec.Code)
	}
}

func TestHasPendingRevisionFlag(t *testing.T) {
	base, by := fixture(t)
	repo := newRevisionRepo(base)
	h := revisionRouter(repo)
	pub := by[domain.ProductStatusPublished]
	repo.open[pub.ID()] = &domain.Revision{ID: "r1", ProductID: pub.ID(), Status: domain.RevisionPending, CreatedAt: time.Now()}

	staffList := do(t, h, "GET", "/products", "", "staff").Body.String()
	var list struct {
		Data []map[string]any `json:"data"`
	}
	_ = json.Unmarshal([]byte(staffList), &list)
	flags := map[string]any{}
	for _, p := range list.Data {
		flags[p["id"].(string)] = p["has_pending_revision"]
	}
	if flags[pub.ID()] != true || flags[by[domain.ProductStatusDraft].ID()] != false {
		t.Errorf("staff list flags wrong: %v", flags)
	}
	if body := do(t, h, "GET", "/products/"+pub.ID(), "", "staff").Body.String(); !strings.Contains(body, `"has_pending_revision":true`) {
		t.Errorf("staff get by id: want flag true: %s", body)
	}
	for _, path := range []string{"/products", "/products/" + pub.ID()} {
		if body := do(t, h, "GET", path, "", "").Body.String(); strings.Contains(body, "has_pending_revision") {
			t.Errorf("visitor %s must not see revision flag", path)
		}
	}
}

// TestUpdate_StoresOnlyCanonicalKeys: what is stored (and shown to the
// admin) is exactly what gets validated and applied — wrong-case or unknown
// keys are dropped, not kept hidden in the payload.
func TestUpdate_StoresOnlyCanonicalKeys(t *testing.T) {
	base, by := fixture(t)
	repo := newRevisionRepo(base)
	h := revisionRouter(repo)
	id := by[domain.ProductStatusPublished].ID()

	rec := putWithReview(t, h, "/products/"+id, `{"Slug":"lén","name":"Tên","extra":1}`, "staff")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("want 202, got %d %s", rec.Code, rec.Body.String())
	}
	if got := string(repo.open[id].Payload); got != `{"name":"Tên"}` {
		t.Errorf("stored payload = %s, want only the canonical name key", got)
	}
}

func putWithReview(t *testing.T, h http.Handler, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("PUT", path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-ELC-Review", "1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestUpdate_WithoutReviewHeaderSavesDirectly: the current admin does not
// send the header and has no review screen, so its saves stay as before.
func TestUpdate_WithoutReviewHeaderSavesDirectly(t *testing.T) {
	base, by := fixture(t)
	repo := newRevisionRepo(base)
	h := revisionRouter(repo)

	for _, s := range []domain.ProductStatus{domain.ProductStatusPublished, domain.ProductStatusArchived} {
		rec := do(t, h, "PUT", "/products/"+by[s].ID(), `{"name":"Tên mới"}`, "staff")
		if rec.Code != http.StatusOK {
			t.Errorf("staff PUT %s: want 200, got %d %s", s, rec.Code, rec.Body.String())
		}
	}
	if repo.updated != 2 || len(repo.open) != 0 {
		t.Errorf("want 2 direct saves and no revision, got updates=%d revisions=%d", repo.updated, len(repo.open))
	}
}
