package application

import (
	"context"
	"fmt"
	"time"

	attributedomain "github.com/u-huey/elc-go/internal/attribute/domain"
	"github.com/u-huey/elc-go/internal/product/domain"
)

// fakeAttributeDefinitionRepository is a minimal stand-in for
// validateAttributeValues's dependency — these product tests don't exercise
// any category-scoped attribute rules, so GetApplicableForCategory always
// returns none (no required attributes, nothing to violate). Every other
// method is unused by these tests and just satisfies the interface.
type fakeAttributeDefinitionRepository struct{}

func newFakeAttributeDefinitionRepository() *fakeAttributeDefinitionRepository {
	return &fakeAttributeDefinitionRepository{}
}

func (r *fakeAttributeDefinitionRepository) GetAll(ctx context.Context, filter attributedomain.AttributeDefinitionFilter) ([]*attributedomain.AttributeDefinitionWithCategories, error) {
	return nil, nil
}
func (r *fakeAttributeDefinitionRepository) GetByID(ctx context.Context, id string) (*attributedomain.AttributeDefinitionWithCategories, error) {
	return nil, nil
}
func (r *fakeAttributeDefinitionRepository) GetByIDs(ctx context.Context, ids []string) ([]*attributedomain.AttributeDefinition, error) {
	return nil, nil
}
func (r *fakeAttributeDefinitionRepository) Create(ctx context.Context, definition *attributedomain.AttributeDefinition) (*attributedomain.AttributeDefinition, error) {
	return definition, nil
}
func (r *fakeAttributeDefinitionRepository) Update(ctx context.Context, definition *attributedomain.AttributeDefinition) (*attributedomain.AttributeDefinition, error) {
	return definition, nil
}
func (r *fakeAttributeDefinitionRepository) SoftDelete(ctx context.Context, id string) error {
	return nil
}
func (r *fakeAttributeDefinitionRepository) Restore(ctx context.Context, id string) error {
	return nil
}
func (r *fakeAttributeDefinitionRepository) AttachCategories(ctx context.Context, definitionID string, categoryIDs []string) error {
	return nil
}
func (r *fakeAttributeDefinitionRepository) DetachCategory(ctx context.Context, definitionID, categoryID string) error {
	return nil
}
func (r *fakeAttributeDefinitionRepository) GetApplicableForCategory(ctx context.Context, categoryID string) ([]*attributedomain.AttributeDefinition, error) {
	return nil, nil
}

type fakeProductRepository struct {
	items      map[string]*domain.Product
	rejections []domain.Rejection
	revisions  []*domain.Revision
}

func newFakeProductRepository() *fakeProductRepository {
	return &fakeProductRepository{items: map[string]*domain.Product{}}
}

func toWithRelations(p *domain.Product) *domain.ProductWithRelations {
	return &domain.ProductWithRelations{Product: p}
}

func (r *fakeProductRepository) GetAll(ctx context.Context, filter domain.ProductFilter) (*domain.ProductListResult, error) {
	result := make([]*domain.ProductWithRelations, 0, len(r.items))
	for _, p := range r.items {
		if !filter.IncludeDeleted && p.IsDeleted() {
			continue
		}
		if filter.CategoryID != nil && p.CategoryID() != *filter.CategoryID {
			continue
		}
		if filter.BrandID != nil && p.BrandID() != *filter.BrandID {
			continue
		}
		if filter.IsFeatured != nil && p.IsFeatured() != *filter.IsFeatured {
			continue
		}
		if filter.Status != nil && p.Status() != *filter.Status {
			continue
		}
		result = append(result, toWithRelations(p))
	}
	return &domain.ProductListResult{Products: result, TotalCount: len(result)}, nil
}

func (r *fakeProductRepository) Count(ctx context.Context, filter domain.ProductFilter) (int, error) {
	res, err := r.GetAll(ctx, filter)
	if err != nil {
		return 0, err
	}
	return res.TotalCount, nil
}

func (r *fakeProductRepository) PriceRange(ctx context.Context, filter domain.ProductFilter) (domain.PriceFacet, error) {
	return domain.PriceFacet{}, nil
}

func (r *fakeProductRepository) BrandCount(ctx context.Context, filter domain.ProductFilter) (int, error) {
	return 0, nil
}

func (r *fakeProductRepository) GetByID(ctx context.Context, id string) (*domain.ProductWithRelations, error) {
	p, ok := r.items[id]
	if !ok || p.IsDeleted() {
		return nil, nil
	}
	// A copy, like a fresh database read: validating an edit that is then
	// stored as a revision must not leak into the stored product.
	c := *p
	return toWithRelations(&c), nil
}

func (r *fakeProductRepository) GetBySlug(ctx context.Context, slug string) (*domain.ProductWithRelations, error) {
	for _, p := range r.items {
		if p.Slug() == slug && !p.IsDeleted() {
			return toWithRelations(p), nil
		}
	}
	return nil, nil
}

func (r *fakeProductRepository) GetByIDs(ctx context.Context, ids []string) ([]*domain.ProductWithRelations, error) {
	result := make([]*domain.ProductWithRelations, 0, len(ids))
	for _, id := range ids {
		if p, ok := r.items[id]; ok && !p.IsDeleted() {
			result = append(result, toWithRelations(p))
		}
	}
	return result, nil
}

func (r *fakeProductRepository) Create(ctx context.Context, product *domain.Product, options []domain.ProductOptionInput, variants []domain.ProductVariantInput, attributeValues []domain.ProductAttributeValueInput) (*domain.Product, error) {
	id := fmt.Sprintf("id-%d", len(r.items)+1)
	now := time.Now()
	created := domain.RehydrateProduct(
		id, product.CategoryID(), product.BrandID(), product.Name(), product.NameAlign(), product.Slug(),
		product.Description(),
		product.Images(),
		product.IsFeatured(), product.Status(), product.RejectionReason(), product.OrderIndex(),
		product.MetaTitle(), product.MetaDescription(),
		product.ProductLineID(), product.Highlights(),
		nil, nil, nil, nil, nil, "",
		now, now, nil,
	)
	r.items[id] = created
	return created, nil
}

func (r *fakeProductRepository) Update(ctx context.Context, product *domain.Product, options *[]domain.ProductOptionInput, variants *[]domain.ProductVariantInput, attributeValues *[]domain.ProductAttributeValueInput) (*domain.Product, error) {
	r.items[product.ID()] = product
	return product, nil
}

func (r *fakeProductRepository) SaveStatus(ctx context.Context, product *domain.Product) (*domain.Product, error) {
	r.items[product.ID()] = product
	return product, nil
}

func (r *fakeProductRepository) SoftDelete(ctx context.Context, id string) error {
	p, ok := r.items[id]
	if !ok {
		return nil
	}
	p.MarkDeleted(time.Now())
	return nil
}

func (r *fakeProductRepository) Restore(ctx context.Context, id string) error {
	p, ok := r.items[id]
	if !ok {
		return nil
	}
	p.Restore()
	return nil
}

func (r *fakeProductRepository) RecordRejection(ctx context.Context, product *domain.Product, rejection domain.Rejection) (*domain.Product, error) {
	r.items[product.ID()] = product
	rejection.ID = fmt.Sprintf("rej-%d", len(r.rejections)+1)
	r.rejections = append(r.rejections, rejection)
	return product, nil
}

func (r *fakeProductRepository) ListRejections(ctx context.Context, productID string) ([]domain.Rejection, error) {
	var out []domain.Rejection
	for i := len(r.rejections) - 1; i >= 0; i-- {
		if r.rejections[i].ProductID == productID {
			out = append(out, r.rejections[i])
		}
	}
	return out, nil
}

func (r *fakeProductRepository) GetOpenRevision(ctx context.Context, productID string) (*domain.Revision, error) {
	for _, rev := range r.revisions {
		if rev.ProductID == productID && rev.Status.IsOpen() {
			c := *rev
			return &c, nil
		}
	}
	return nil, nil
}

func (r *fakeProductRepository) SaveOpenRevision(ctx context.Context, revision *domain.Revision) (*domain.Revision, error) {
	for _, rev := range r.revisions {
		if rev.ProductID == revision.ProductID && rev.Status.IsOpen() {
			rev.Payload, rev.CreatedBy, rev.CreatedAt = revision.Payload, revision.CreatedBy, revision.CreatedAt
			rev.Status, rev.DecidedBy, rev.DecidedAt = domain.RevisionPending, nil, nil
			rev.Version++
			c := *rev
			return &c, nil
		}
	}
	c := *revision
	c.ID = fmt.Sprintf("rev-%d", len(r.revisions)+1)
	r.revisions = append(r.revisions, &c)
	out := c
	return &out, nil
}

func (r *fakeProductRepository) DeleteOpenRevision(ctx context.Context, productID string) (bool, error) {
	for _, rev := range r.revisions {
		if rev.ProductID == productID && rev.Status.IsOpen() {
			rev.Status = domain.RevisionDiscarded
			return true, nil
		}
	}
	return false, nil
}

func (r *fakeProductRepository) ApplyRevision(ctx context.Context, product *domain.Product, options *[]domain.ProductOptionInput, variants *[]domain.ProductVariantInput, attributeValues *[]domain.ProductAttributeValueInput, revisionID string, version int, productUpdatedAt time.Time, decidedBy *string) (*domain.Product, error) {
	for _, rev := range r.revisions {
		if rev.ID == revisionID {
			now := time.Now()
			rev.Status, rev.DecidedBy, rev.DecidedAt = domain.RevisionApplied, decidedBy, &now
		}
	}
	r.items[product.ID()] = product
	return product, nil
}

func (r *fakeProductRepository) RejectRevision(ctx context.Context, revisionID string, version int, rejection domain.Rejection) error {
	for _, rev := range r.revisions {
		if rev.ID == revisionID {
			rev.Status, rev.DecidedBy, rev.DecidedAt = domain.RevisionRejected, rejection.RejectedBy, &rejection.RejectedAt
		}
	}
	rejection.ID = fmt.Sprintf("rej-%d", len(r.rejections)+1)
	r.rejections = append(r.rejections, rejection)
	return nil
}

func (r *fakeProductRepository) PendingRevisionProductIDs(ctx context.Context, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, rev := range r.revisions {
		if rev.Status == domain.RevisionPending {
			out[rev.ProductID] = true
		}
	}
	return out, nil
}
