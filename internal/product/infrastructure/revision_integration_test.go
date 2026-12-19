//go:build integration

package infrastructure

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/u-huey/elc-go/internal/platform/db"
	"github.com/u-huey/elc-go/internal/product/domain"
)

// Run explicitly with: go test -tags=integration ./internal/product/infrastructure/...
// Walks one revision through overwrite, reject, re-edit, apply and discard
// (#95) on a real product, restoring its name afterwards.
func TestPostgresProductRepository_Revisions(t *testing.T) {
	ctx := context.Background()
	pool, err := db.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatalf("failed to connect: %v", err)
	}
	defer pool.Close()

	var id, name string
	if err := pool.QueryRow(ctx, "SELECT id, name FROM products WHERE deleted_at IS NULL AND status = 'published' LIMIT 1").Scan(&id, &name); err != nil {
		t.Skipf("no published product to test against: %v", err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, "DELETE FROM product_rejections WHERE product_id = $1 AND reason LIKE 'it-95%'", id)
		_, _ = pool.Exec(ctx, "DELETE FROM product_revisions WHERE product_id = $1 AND created_by = '00000000-0000-0000-0000-000000000095'", id)
		_, _ = pool.Exec(ctx, "UPDATE products SET name = $1 WHERE id = $2", name, id)
	}()

	repo := NewPostgresProductRepository(pool)
	staff := "00000000-0000-0000-0000-000000000095"
	payload := func(n string) json.RawMessage { b, _ := json.Marshal(map[string]string{"name": n}); return b }

	first, err := repo.SaveOpenRevision(ctx, domain.NewRevision(id, payload("it-95 a"), &staff))
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	second, err := repo.SaveOpenRevision(ctx, domain.NewRevision(id, payload("it-95 b"), &staff))
	if err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	if second.ID != first.ID || second.Status != domain.RevisionPending || second.Version != first.Version+1 {
		t.Fatalf("want same open revision overwritten, got %s vs %s (%s)", first.ID, second.ID, second.Status)
	}

	rej := domain.NewRejection(id, &second.ID, "it-95 sai", &staff)
	if err := repo.RejectRevision(ctx, second.ID, first.Version, rej); err == nil {
		t.Error("rejecting a stale version must fail")
	}
	if err := repo.RejectRevision(ctx, second.ID, second.Version, rej); err != nil {
		t.Fatalf("reject: %v", err)
	}
	if err := repo.RejectRevision(ctx, second.ID, second.Version, rej); err == nil {
		t.Error("rejecting a non-pending revision must fail")
	}
	open, _ := repo.GetOpenRevision(ctx, id)
	if open == nil || open.Status != domain.RevisionRejected {
		t.Fatalf("want rejected open revision, got %+v", open)
	}
	hist, _ := repo.ListRejections(ctx, id)
	if len(hist) == 0 || hist[0].RevisionID == nil || *hist[0].RevisionID != second.ID {
		t.Fatalf("want history linked to revision, got %+v", hist)
	}

	again, _ := repo.SaveOpenRevision(ctx, domain.NewRevision(id, payload("it-95 c"), &staff))
	if again.ID != second.ID || again.Status != domain.RevisionPending {
		t.Fatalf("re-edit must reopen the same revision as pending, got %+v", again)
	}
	pending, _ := repo.PendingRevisionProductIDs(ctx, []string{id})
	if !pending[id] {
		t.Error("want pending flag")
	}

	live, _ := repo.GetByID(ctx, id)
	if live.Name() != name {
		t.Fatalf("live product changed before apply: %q", live.Name())
	}
	readAt := live.UpdatedAt()
	if err := live.Product.UpdateName("it-95 c"); err != nil {
		t.Fatal(err)
	}
	// Someone edits the product after it was read: apply must refuse.
	if _, err := pool.Exec(ctx, "UPDATE products SET order_index = order_index WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ApplyRevision(ctx, live.Product, nil, nil, nil, again.ID, again.Version, readAt, &staff); err == nil {
		t.Fatal("apply over a concurrent product change must fail")
	}
	if open, _ := repo.GetOpenRevision(ctx, id); open == nil || open.Status != domain.RevisionPending {
		t.Fatalf("failed apply must leave the revision pending, got %+v", open)
	}
	fresh, _ := repo.GetByID(ctx, id)
	readAt = fresh.UpdatedAt()
	applied, err := repo.ApplyRevision(ctx, live.Product, nil, nil, nil, again.ID, again.Version, readAt, &staff)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if applied.Name() != "it-95 c" {
		t.Errorf("want applied name, got %q", applied.Name())
	}
	if open, _ := repo.GetOpenRevision(ctx, id); open != nil {
		t.Errorf("no open revision after apply, got %+v", open)
	}
	if _, err := repo.ApplyRevision(ctx, live.Product, nil, nil, nil, again.ID, again.Version, readAt, &staff); err == nil {
		t.Error("applying twice must fail")
	}

	_, _ = repo.SaveOpenRevision(ctx, domain.NewRevision(id, payload("it-95 d"), &staff))
	if ok, err := repo.DeleteOpenRevision(ctx, id); !ok || err != nil {
		t.Fatalf("discard: %v %v", ok, err)
	}
	if open, _ := repo.GetOpenRevision(ctx, id); open != nil {
		t.Errorf("no open revision after discard, got %+v", open)
	}
}
