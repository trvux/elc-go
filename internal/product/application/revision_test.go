package application

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/u-huey/elc-go/internal/platform/apperr"
	"github.com/u-huey/elc-go/internal/product/domain"
)

// testDecode stands in for the HTTP layer's payload decoder: payloads in
// these tests only carry a name.
func testDecode(id string, payload json.RawMessage) (domain.UpdateProductInput, error) {
	var body struct {
		Name *string `json:"name"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return domain.UpdateProductInput{}, err
	}
	return domain.UpdateProductInput{ID: id, Name: body.Name}, nil
}

func nameEdit(id, name string) (domain.UpdateProductInput, json.RawMessage) {
	payload, _ := json.Marshal(map[string]string{"name": name})
	return domain.UpdateProductInput{ID: id, Name: &name}, payload
}

var (
	staff  = Editor{UserID: "u-staff", CanPublish: false}
	staff2 = Editor{UserID: "u-staff-2", CanPublish: false}
	admin  = Editor{UserID: "u-admin", CanPublish: true}
)

// liveProduct creates a product and walks it to the given public status.
func liveProduct(t *testing.T, repo *fakeProductRepository, status domain.ProductStatus) *domain.Product {
	t.Helper()
	ctx := context.Background()
	p, err := CreateProduct(ctx, repo, newFakeAttributeDefinitionRepository(), baseCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = SubmitProductForReview(ctx, repo, p.ID())
	if _, err := ApproveProduct(ctx, repo, p.ID()); err != nil {
		t.Fatal(err)
	}
	if status == domain.ProductStatusArchived {
		if _, err := ArchiveProduct(ctx, repo, p.ID()); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func currentName(t *testing.T, repo *fakeProductRepository, id string) string {
	t.Helper()
	p, _ := repo.GetByID(context.Background(), id)
	return p.Name()
}

func TestEditProduct_StaffOnPublicProductWaitsForReview(t *testing.T) {
	for _, status := range []domain.ProductStatus{domain.ProductStatusPublished, domain.ProductStatusArchived} {
		ctx := context.Background()
		repo := newFakeProductRepository()
		p := liveProduct(t, repo, status)
		oldName := p.Name()

		input, payload := nameEdit(p.ID(), "Tên mới")
		saved, rev, err := EditProduct(ctx, repo, newFakeAttributeDefinitionRepository(), input, payload, staff)
		if err != nil {
			t.Fatalf("%s: edit: %v", status, err)
		}
		if saved != nil || rev == nil {
			t.Fatalf("%s: want a revision and no direct save, got product=%v rev=%v", status, saved, rev)
		}
		if rev.Status != domain.RevisionPending || rev.CreatedBy == nil || *rev.CreatedBy != "u-staff" {
			t.Errorf("%s: unexpected revision %+v", status, rev)
		}
		if got := currentName(t, repo, p.ID()); got != oldName {
			t.Errorf("%s: live product changed to %q before approval", status, got)
		}
	}
}

func TestEditProduct_DirectSaves(t *testing.T) {
	ctx := context.Background()

	// Publisher on a published product: goes live at once, no revision.
	repo := newFakeProductRepository()
	p := liveProduct(t, repo, domain.ProductStatusPublished)
	input, payload := nameEdit(p.ID(), "Admin sửa")
	saved, rev, err := EditProduct(ctx, repo, newFakeAttributeDefinitionRepository(), input, payload, admin)
	if err != nil || rev != nil || saved == nil || saved.Name() != "Admin sửa" {
		t.Fatalf("admin edit: saved=%v rev=%v err=%v", saved, rev, err)
	}

	// Staff on a draft: not public yet, saves directly.
	draft, _ := CreateProduct(ctx, repo, newFakeAttributeDefinitionRepository(), baseCreateInput())
	input, payload = nameEdit(draft.ID(), "Nháp sửa")
	saved, rev, err = EditProduct(ctx, repo, newFakeAttributeDefinitionRepository(), input, payload, staff)
	if err != nil || rev != nil || saved == nil || saved.Name() != "Nháp sửa" {
		t.Fatalf("staff draft edit: saved=%v rev=%v err=%v", saved, rev, err)
	}
}

func TestEditProduct_InvalidEditStoresNothing(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProductRepository()
	p := liveProduct(t, repo, domain.ProductStatusPublished)

	input, payload := nameEdit(p.ID(), "")
	if _, _, err := EditProduct(ctx, repo, newFakeAttributeDefinitionRepository(), input, payload, staff); err == nil {
		t.Fatal("empty name must fail validation")
	}
	if rev, _ := repo.GetOpenRevision(ctx, p.ID()); rev != nil {
		t.Errorf("invalid edit must not be stored, got %+v", rev)
	}
}

func TestEditProduct_SecondEditOverwritesOpenRevision(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProductRepository()
	p := liveProduct(t, repo, domain.ProductStatusPublished)

	in1, pl1 := nameEdit(p.ID(), "Bản 1")
	_, first, _ := EditProduct(ctx, repo, newFakeAttributeDefinitionRepository(), in1, pl1, staff)
	in2, pl2 := nameEdit(p.ID(), "Bản 2")
	_, second, err := EditProduct(ctx, repo, newFakeAttributeDefinitionRepository(), in2, pl2, staff2)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID {
		t.Errorf("want the open revision overwritten (same id), got %s then %s", first.ID, second.ID)
	}
	open, _ := GetOpenRevision(ctx, repo, p.ID())
	if string(open.Payload) != string(pl2) || *open.CreatedBy != "u-staff-2" {
		t.Errorf("want latest payload by latest editor, got %s by %v", open.Payload, *open.CreatedBy)
	}
}

func TestApproveRevision_ReplacesLiveProduct(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProductRepository()
	attrs := newFakeAttributeDefinitionRepository()
	p := liveProduct(t, repo, domain.ProductStatusPublished)
	input, payload := nameEdit(p.ID(), "Tên đã duyệt")
	_, _, _ = EditProduct(ctx, repo, attrs, input, payload, staff)

	got, err := ApproveRevision(ctx, repo, attrs, p.ID(), openID(repo, p.ID()), openVersion(repo, p.ID()), "u-admin", testDecode)
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if got.Name() != "Tên đã duyệt" || got.Status() != domain.ProductStatusPublished {
		t.Errorf("want edited name, still published; got %q %s", got.Name(), got.Status())
	}
	if open, _ := repo.GetOpenRevision(ctx, p.ID()); open != nil {
		t.Errorf("applied revision must not stay open: %+v", open)
	}
	if _, err := GetOpenRevision(ctx, repo, p.ID()); err == nil {
		t.Error("want not found after apply")
	}
}

func TestApproveRevision_InvalidAtApproveKeepsPending(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProductRepository()
	attrs := newFakeAttributeDefinitionRepository()
	p := liveProduct(t, repo, domain.ProductStatusPublished)
	input, payload := nameEdit(p.ID(), "Hợp lệ lúc lưu")
	_, _, _ = EditProduct(ctx, repo, attrs, input, payload, staff)

	// Simulate rules changing between save and approve.
	broken := func(id string, _ json.RawMessage) (domain.UpdateProductInput, error) {
		empty := ""
		return domain.UpdateProductInput{ID: id, Name: &empty}, nil
	}
	if _, err := ApproveRevision(ctx, repo, attrs, p.ID(), openID(repo, p.ID()), openVersion(repo, p.ID()), "u-admin", broken); err == nil {
		t.Fatal("want validation error at approve")
	}
	open, _ := repo.GetOpenRevision(ctx, p.ID())
	if open == nil || open.Status != domain.RevisionPending {
		t.Errorf("revision must stay pending, got %+v", open)
	}
	if currentName(t, repo, p.ID()) == "" {
		t.Error("live product must be untouched")
	}
}

func TestRejectRevision_KeepsLiveAndRecordsHistory(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProductRepository()
	attrs := newFakeAttributeDefinitionRepository()
	p := liveProduct(t, repo, domain.ProductStatusPublished)
	oldName := p.Name()
	input, payload := nameEdit(p.ID(), "Bị trả về")
	_, rev, _ := EditProduct(ctx, repo, attrs, input, payload, staff)

	if _, err := RejectRevision(ctx, repo, p.ID(), openID(repo, p.ID()), openVersion(repo, p.ID()), "sai thông số", "u-admin"); err != nil {
		t.Fatalf("reject: %v", err)
	}
	if currentName(t, repo, p.ID()) != oldName {
		t.Error("live product must keep the old version")
	}
	open, _ := GetOpenRevision(ctx, repo, p.ID())
	if open == nil || open.Status != domain.RevisionRejected {
		t.Fatalf("rejected revision goes back to the employee, got %+v", open)
	}
	hist, _ := ListProductRejections(ctx, repo, p.ID())
	if len(hist) != 1 || hist[0].RevisionID == nil || *hist[0].RevisionID != rev.ID || hist[0].Reason != "sai thông số" {
		t.Fatalf("want one history row for the revision, got %+v", hist)
	}

	// Rejected revisions cannot be approved until edited again.
	if _, err := ApproveRevision(ctx, repo, attrs, p.ID(), openID(repo, p.ID()), openVersion(repo, p.ID()), "u-admin", testDecode); err == nil {
		t.Error("approving a rejected revision must fail")
	}
	in2, pl2 := nameEdit(p.ID(), "Sửa lại")
	_, again, _ := EditProduct(ctx, repo, attrs, in2, pl2, staff)
	if again.Status != domain.RevisionPending {
		t.Errorf("editing a rejected revision makes it pending, got %s", again.Status)
	}
}

func TestRevisionNotFoundCases(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProductRepository()
	attrs := newFakeAttributeDefinitionRepository()
	p := liveProduct(t, repo, domain.ProductStatusPublished)

	if _, err := GetOpenRevision(ctx, repo, p.ID()); !isNotFound(err) {
		t.Errorf("get: want not found, got %v", err)
	}
	if err := DiscardRevision(ctx, repo, p.ID()); !isNotFound(err) {
		t.Errorf("discard: want not found, got %v", err)
	}
	if _, err := ApproveRevision(ctx, repo, attrs, p.ID(), openID(repo, p.ID()), openVersion(repo, p.ID()), "u-admin", testDecode); !isNotFound(err) {
		t.Errorf("approve: want not found, got %v", err)
	}
	if _, err := RejectRevision(ctx, repo, p.ID(), "rev-gone", 1, "x", "u-admin"); !isNotFound(err) {
		t.Errorf("reject: want not found, got %v", err)
	}
	if _, err := GetOpenRevision(ctx, repo, "missing"); !isNotFound(err) {
		t.Errorf("unknown product: want not found, got %v", err)
	}
}

func TestDiscardRevision(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProductRepository()
	p := liveProduct(t, repo, domain.ProductStatusPublished)
	input, payload := nameEdit(p.ID(), "Huỷ")
	_, _, _ = EditProduct(ctx, repo, newFakeAttributeDefinitionRepository(), input, payload, staff)

	if err := DiscardRevision(ctx, repo, p.ID()); err != nil {
		t.Fatal(err)
	}
	if open, _ := repo.GetOpenRevision(ctx, p.ID()); open != nil {
		t.Errorf("want no open revision after discard, got %+v", open)
	}
}

func isNotFound(err error) bool {
	ae, ok := err.(*apperr.AppError)
	return ok && ae.Code == "NOT_FOUND"
}

// openVersion is the version an admin's screen would have shown.
func openVersion(repo *fakeProductRepository, id string) int {
	rev, _ := repo.GetOpenRevision(context.Background(), id)
	if rev == nil {
		return 1
	}
	return rev.Version
}

// TestDecideRevision_StaleVersionConflicts: the employee re-edits after the
// admin opened the revision; approving or rejecting the version the admin saw
// must fail rather than act on an edit they never reviewed.
func TestDecideRevision_StaleVersionConflicts(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProductRepository()
	attrs := newFakeAttributeDefinitionRepository()
	p := liveProduct(t, repo, domain.ProductStatusPublished)
	oldName := p.Name()

	in1, pl1 := nameEdit(p.ID(), "Bản admin đã xem")
	_, seen, _ := EditProduct(ctx, repo, attrs, in1, pl1, staff)
	in2, pl2 := nameEdit(p.ID(), "Bản sửa sau")
	_, later, _ := EditProduct(ctx, repo, attrs, in2, pl2, staff)
	if later.Version != seen.Version+1 {
		t.Fatalf("overwrite must bump version: %d then %d", seen.Version, later.Version)
	}

	if _, err := ApproveRevision(ctx, repo, attrs, p.ID(), seen.ID, seen.Version, "u-admin", testDecode); !isConflict(err) {
		t.Errorf("approve stale version: want conflict, got %v", err)
	}
	if _, err := RejectRevision(ctx, repo, p.ID(), seen.ID, seen.Version, "lý do", "u-admin"); !isConflict(err) {
		t.Errorf("reject stale version: want conflict, got %v", err)
	}
	if currentName(t, repo, p.ID()) != oldName {
		t.Error("live product must be untouched")
	}
	if _, err := ApproveRevision(ctx, repo, attrs, p.ID(), later.ID, later.Version, "u-admin", testDecode); err != nil {
		t.Errorf("approve current version: %v", err)
	}
}

func isConflict(err error) bool {
	ae, ok := err.(*apperr.AppError)
	return ok && ae.Code == "CONFLICT"
}

func openID(repo *fakeProductRepository, id string) string {
	rev, _ := repo.GetOpenRevision(context.Background(), id)
	if rev == nil {
		return "rev-gone"
	}
	return rev.ID
}

// TestDecideRevision_ReplacedRevisionConflicts: a discarded revision's
// successor starts at version 1 again, so the version alone would let a stale
// screen decide an edit nobody has seen.
func TestDecideRevision_ReplacedRevisionConflicts(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProductRepository()
	attrs := newFakeAttributeDefinitionRepository()
	p := liveProduct(t, repo, domain.ProductStatusPublished)
	oldName := p.Name()

	in1, pl1 := nameEdit(p.ID(), "Bản admin đã xem")
	_, seen, _ := EditProduct(ctx, repo, attrs, in1, pl1, staff)
	if _, err := repo.DeleteOpenRevision(ctx, p.ID()); err != nil {
		t.Fatal(err)
	}
	in2, pl2 := nameEdit(p.ID(), "Bản chưa ai xem")
	_, next, _ := EditProduct(ctx, repo, attrs, in2, pl2, staff)
	if next.ID == seen.ID || next.Version != seen.Version {
		t.Fatalf("precondition: new id, same version; got %s v%d then %s v%d", seen.ID, seen.Version, next.ID, next.Version)
	}

	if _, err := ApproveRevision(ctx, repo, attrs, p.ID(), seen.ID, seen.Version, "u-admin", testDecode); !isConflict(err) {
		t.Errorf("approve replaced revision: want conflict, got %v", err)
	}
	if _, err := RejectRevision(ctx, repo, p.ID(), seen.ID, seen.Version, "lý do", "u-admin"); !isConflict(err) {
		t.Errorf("reject replaced revision: want conflict, got %v", err)
	}
	if currentName(t, repo, p.ID()) != oldName {
		t.Error("live product must be untouched")
	}
}
