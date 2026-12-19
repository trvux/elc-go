package application

import (
	"context"

	"github.com/u-huey/elc-go/internal/product/domain"
)

// DeleteProduct soft-deletes only — the path in `urls` is released by the
// content trigger, no Go code needed (routing 1.9 removed slug_registry).
func DeleteProduct(ctx context.Context, repo domain.ProductRepository, id string) error {
	return repo.SoftDelete(ctx, id)
}
