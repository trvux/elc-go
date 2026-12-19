//go:build integration

package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"testing"

	"github.com/u-huey/elc-go/internal/group/domain"
	"github.com/u-huey/elc-go/internal/platform/apperr"
	"github.com/u-huey/elc-go/internal/platform/db"
)

// After routing 1.9 a duplicate group slug is SQLSTATE 23505 on the unique index (not trigger P0001); it must still be a 409.
func TestCreateDuplicateSlugIs409(t *testing.T) {
	ctx := context.Background()
	pool, err := db.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repo := NewPostgresGroupRepository(pool)
	mk := func() *domain.Group {
		g, err := domain.NewGroup("ZZ dup", "zz-dup-slug-114", nil, nil, nil, false, false, 999, json.RawMessage(`{"type":"doc","content":[]}`))
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	first, err := repo.Create(ctx, mk())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, `DELETE FROM group_categories WHERE id = $1`, first.ID())
	_, err = repo.Create(ctx, mk())
	var appErr *apperr.AppError
	if !errors.As(err, &appErr) || appErr.Status != http.StatusConflict {
		t.Fatalf("want 409 conflict, got %v", err)
	}
}
