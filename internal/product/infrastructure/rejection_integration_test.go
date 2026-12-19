//go:build integration

package infrastructure

import (
	"context"
	"os"
	"testing"

	"github.com/u-huey/elc-go/internal/platform/db"
	"github.com/u-huey/elc-go/internal/product/domain"
)

// Run explicitly with: go test -tags=integration ./internal/product/infrastructure/...
// Rejects a proposed product twice and checks the history (#96); runs inside
// a product it restores afterwards.
func TestPostgresProductRepository_RejectionHistory(t *testing.T) {
	ctx := context.Background()
	pool, err := db.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatalf("failed to connect: %v", err)
	}
	defer pool.Close()

	var id, status string
	var reason *string
	if err := pool.QueryRow(ctx, "SELECT id, status, rejection_reason FROM products WHERE deleted_at IS NULL LIMIT 1").Scan(&id, &status, &reason); err != nil {
		t.Skipf("no product row to test against: %v", err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, "DELETE FROM product_rejections WHERE product_id = $1 AND reason LIKE 'it-96 %'", id)
		_, _ = pool.Exec(ctx, "UPDATE products SET status = $1, rejection_reason = $2 WHERE id = $3", status, reason, id)
	}()

	repo := NewPostgresProductRepository(pool)
	admin := "00000000-0000-0000-0000-000000000096"
	for _, why := range []string{"it-96 một", "it-96 hai"} {
		if _, err := pool.Exec(ctx, "UPDATE products SET status = 'proposed' WHERE id = $1", id); err != nil {
			t.Fatal(err)
		}
		got, err := repo.GetByID(ctx, id)
		if err != nil || got == nil {
			t.Fatalf("GetByID: %v", err)
		}
		if err := got.Product.Reject(why); err != nil {
			t.Fatal(err)
		}
		saved, err := repo.RecordRejection(ctx, got.Product, domain.NewRejection(id, nil, why, &admin))
		if err != nil {
			t.Fatalf("RecordRejection: %v", err)
		}
		if saved.Status() != domain.ProductStatusDraft || saved.RejectionReason() == nil || *saved.RejectionReason() != why {
			t.Errorf("product not rejected: %s %v", saved.Status(), saved.RejectionReason())
		}
	}

	rows, err := repo.ListRejections(ctx, id)
	if err != nil {
		t.Fatalf("ListRejections: %v", err)
	}
	var mine []domain.Rejection
	for _, r := range rows {
		if len(r.Reason) > 5 && r.Reason[:5] == "it-96" {
			mine = append(mine, r)
		}
	}
	if len(mine) != 2 || mine[0].Reason != "it-96 hai" || mine[1].Reason != "it-96 một" {
		t.Fatalf("want 2 rows newest first, got %+v", mine)
	}
	if mine[0].ID == "" || mine[0].RejectedBy == nil || *mine[0].RejectedBy != admin || mine[0].RevisionID != nil {
		t.Errorf("unexpected row: %+v", mine[0])
	}
}
