package application

import (
	"context"
	"encoding/json"
	"strings"

	attributedomain "github.com/u-huey/elc-go/internal/attribute/domain"
	"github.com/u-huey/elc-go/internal/platform/apperr"
	"github.com/u-huey/elc-go/internal/product/domain"
)

// Editor is who is saving an edit: their user ID (empty = unknown) and
// whether their role has content:publish.
type Editor struct {
	UserID     string
	CanPublish bool
}

// PayloadDecoder turns a stored revision payload (the PUT body as sent) back
// into an update input. It lives in the HTTP layer, which owns that shape.
type PayloadDecoder func(productID string, payload json.RawMessage) (domain.UpdateProductInput, error)

// EditProduct is PUT /products/{id} (#95). Someone without content:publish
// editing a product customers can reach (see domain.NeedsReview) gets a
// revision waiting for review and the live product is left as it was;
// everyone else saves directly, exactly like UpdateProduct. Either way the
// edit is fully validated first, so a stored revision was valid when saved.
// Exactly one of the returned product and revision is non-nil.
func EditProduct(ctx context.Context, repo domain.ProductRepository, attributeRepo attributedomain.AttributeDefinitionRepository, input domain.UpdateProductInput, payload json.RawMessage, editor Editor) (*domain.Product, *domain.Revision, error) {
	existing, err := repo.GetByID(ctx, input.ID)
	if err != nil {
		return nil, nil, err
	}
	if existing == nil {
		return nil, nil, apperr.NewNotFoundError("product")
	}
	if !domain.NeedsReview(existing.Status(), editor.CanPublish) {
		u, err := prepareUpdate(ctx, attributeRepo, existing, input)
		if err != nil {
			return nil, nil, err
		}
		p, err := repo.Update(ctx, u.product, u.options, u.variants, u.attributeValues)
		return p, nil, err
	}

	// Validate only, on a copy: the live product must stay exactly as read
	// even if the repository hands out shared instances.
	scratch := *existing
	productCopy := *existing.Product
	scratch.Product = &productCopy
	if _, err := prepareUpdate(ctx, attributeRepo, &scratch, input); err != nil {
		return nil, nil, err
	}
	rev, err := repo.SaveOpenRevision(ctx, domain.NewRevision(input.ID, payload, optionalID(editor.UserID)))
	return nil, rev, err
}

// GetOpenRevision returns the product's pending or rejected revision; not
// found when the product or the revision does not exist.
func GetOpenRevision(ctx context.Context, repo domain.ProductRepository, productID string) (*domain.Revision, error) {
	existing, err := repo.GetByID(ctx, productID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, apperr.NewNotFoundError("product")
	}
	rev, err := repo.GetOpenRevision(ctx, productID)
	if err != nil {
		return nil, err
	}
	if rev == nil {
		return nil, apperr.NewNotFoundError("revision")
	}
	return rev, nil
}

// DiscardRevision drops the product's open revision (the employee gives up
// the edit); the live product is untouched.
func DiscardRevision(ctx context.Context, repo domain.ProductRepository, productID string) error {
	if _, err := GetOpenRevision(ctx, repo, productID); err != nil {
		return err
	}
	if _, err := repo.DeleteOpenRevision(ctx, productID); err != nil {
		return err
	}
	return nil
}

// ApproveRevision replays the pending revision through the normal update
// path, re-validated against today's rules (categories or attributes may
// have changed since it was saved), and marks it applied in the same
// transaction. On a validation error nothing is written and the revision
// stays pending. Callers must gate this behind content:publish.
func ApproveRevision(ctx context.Context, repo domain.ProductRepository, attributeRepo attributedomain.AttributeDefinitionRepository, productID, revisionID string, version int, decidedBy string, decode PayloadDecoder) (*domain.Product, error) {
	rev, err := GetOpenRevision(ctx, repo, productID)
	if err != nil {
		return nil, err
	}
	if err := rev.EnsureDecidable(revisionID, version); err != nil {
		return nil, err
	}
	input, err := decode(productID, rev.Payload)
	if err != nil {
		return nil, apperr.NewValidationError("stored revision payload is unreadable", nil)
	}
	input.ID = productID

	existing, err := repo.GetByID(ctx, productID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, apperr.NewNotFoundError("product")
	}
	readAt := existing.UpdatedAt() // before prepareUpdate touches it
	u, err := prepareUpdate(ctx, attributeRepo, existing, input)
	if err != nil {
		return nil, err
	}
	return repo.ApplyRevision(ctx, u.product, u.options, u.variants, u.attributeValues, rev.ID, version, readAt, optionalID(decidedBy))
}

// RejectRevision sends the pending revision back to the employee with a
// reason and records it in the rejection history (#96); the live product
// keeps its current version. Callers must gate this behind content:publish.
func RejectRevision(ctx context.Context, repo domain.ProductRepository, productID, revisionID string, version int, reason, decidedBy string) (domain.Rejection, error) {
	rev, err := GetOpenRevision(ctx, repo, productID)
	if err != nil {
		return domain.Rejection{}, err
	}
	if err := rev.EnsureDecidable(revisionID, version); err != nil {
		return domain.Rejection{}, err
	}
	if strings.TrimSpace(reason) == "" {
		return domain.Rejection{}, apperr.NewValidationError("validation failed", map[string][]string{
			"reason": {"a reason is required to send a revision back"},
		})
	}
	rejection := domain.NewRejection(productID, &rev.ID, reason, optionalID(decidedBy))
	if err := repo.RejectRevision(ctx, rev.ID, version, rejection); err != nil {
		return domain.Rejection{}, err
	}
	return rejection, nil
}

func optionalID(id string) *string {
	if id == "" {
		return nil
	}
	return &id
}
