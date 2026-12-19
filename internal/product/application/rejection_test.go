package application

import (
	"context"
	"testing"

	"github.com/u-huey/elc-go/internal/platform/apperr"
)

// TestRejectProduct_RecordsHistory: every rejection appends one history row
// (who, reason), and approving later keeps the rows (#96).
func TestRejectProduct_RecordsHistory(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProductRepository()
	created, _ := CreateProduct(ctx, repo, newFakeAttributeDefinitionRepository(), baseCreateInput())

	_, _ = SubmitProductForReview(ctx, repo, created.ID())
	if _, err := RejectProduct(ctx, repo, created.ID(), "thiếu ảnh", "u-admin"); err != nil {
		t.Fatalf("reject 1: %v", err)
	}
	_, _ = SubmitProductForReview(ctx, repo, created.ID())
	if _, err := RejectProduct(ctx, repo, created.ID(), "sai giá", "u-admin"); err != nil {
		t.Fatalf("reject 2: %v", err)
	}
	_, _ = SubmitProductForReview(ctx, repo, created.ID())
	if _, err := ApproveProduct(ctx, repo, created.ID()); err != nil {
		t.Fatalf("approve: %v", err)
	}

	rows, err := ListProductRejections(ctx, repo, created.ID())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("want 2 history rows after approve, got %d", len(rows))
	}
	if rows[0].Reason != "sai giá" || rows[1].Reason != "thiếu ảnh" {
		t.Errorf("want newest first, got %q then %q", rows[0].Reason, rows[1].Reason)
	}
	if rows[0].RejectedBy == nil || *rows[0].RejectedBy != "u-admin" {
		t.Errorf("want rejected_by u-admin, got %v", rows[0].RejectedBy)
	}
	if rows[0].RevisionID != nil {
		t.Error("rejecting a proposed product is not a revision rejection")
	}
}

func TestRejectProduct_InvalidTransitionRecordsNothing(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProductRepository()
	created, _ := CreateProduct(ctx, repo, newFakeAttributeDefinitionRepository(), baseCreateInput())

	if _, err := RejectProduct(ctx, repo, created.ID(), "x", "u-admin"); err == nil {
		t.Fatal("rejecting a draft must fail")
	}
	rows, _ := ListProductRejections(ctx, repo, created.ID())
	if len(rows) != 0 {
		t.Errorf("failed reject must not write history, got %d rows", len(rows))
	}
}

func TestListProductRejections_NotFound(t *testing.T) {
	_, err := ListProductRejections(context.Background(), newFakeProductRepository(), "missing")
	if ae, ok := err.(*apperr.AppError); !ok || ae.Code != "NOT_FOUND" {
		t.Errorf("want NOT_FOUND, got %T %v", err, err)
	}
}
