package application

import (
	"context"

	"github.com/trvux/elc-go/internal/platform/apperr"
	"github.com/trvux/elc-go/internal/product/domain"
)

// RejectProduct sends a proposed product back to draft with a reason — see
// domain.Product.Reject — and appends one row to its rejection history
// (#96). rejectedBy is the acting admin's user ID; empty means unknown.
// Callers must gate this behind authdomain.CanPublishContent, same as
// ApproveProduct.
func RejectProduct(ctx context.Context, repo domain.ProductRepository, id string, reason string, rejectedBy string) (*domain.Product, error) {
	existing, err := repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, apperr.NewNotFoundError("product")
	}
	product := existing.Product

	if err := product.Reject(reason); err != nil {
		return nil, err
	}

	var by *string
	if rejectedBy != "" {
		by = &rejectedBy
	}
	return repo.RecordRejection(ctx, product, domain.NewRejection(product.ID(), nil, reason, by))
}

// ListProductRejections returns a product's rejection history, newest first.
func ListProductRejections(ctx context.Context, repo domain.ProductRepository, id string) ([]domain.Rejection, error) {
	existing, err := repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, apperr.NewNotFoundError("product")
	}
	return repo.ListRejections(ctx, id)
}
