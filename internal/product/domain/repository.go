package domain

import (
	"context"
	"time"
)

// ProductListResult is a pure repository-result shape (not a persistent
// entity), same spirit as ServiceWithRelations.
type ProductListResult struct {
	Products   []*ProductWithRelations
	TotalCount int
	Facets     ProductFacets
}

// ProductRepository — GetByID/GetBySlug/GetByIDs return *ProductWithRelations
// (not the bare *Product the original task sketch showed) so the HTTP
// response can carry nested category/brand objects without a second round
// trip; Create/Update return a plain *Product, exactly the same split
// service already uses (ServiceWithRelations for reads, *Service for
// writes) — see internal/service/domain/repository.go for the precedent
// this follows.
type ProductRepository interface {
	GetAll(ctx context.Context, filter ProductFilter) (*ProductListResult, error)
	Count(ctx context.Context, filter ProductFilter) (int, error)
	// PriceRange is GetAll's Price facet exposed standalone, for callers
	// (content variable resolution) that only need the min/max under a
	// filter, not a full product listing.
	PriceRange(ctx context.Context, filter ProductFilter) (PriceFacet, error)
	// BrandCount is the number of DISTINCT brands with at least one
	// product matching filter — a dedicated COUNT(DISTINCT brand_id),
	// cheaper than computing the full brand facet (names/logos/per-brand
	// counts) when a caller only needs how many brands, not which ones.
	BrandCount(ctx context.Context, filter ProductFilter) (int, error)
	GetByID(ctx context.Context, id string) (*ProductWithRelations, error)
	GetBySlug(ctx context.Context, slug string) (*ProductWithRelations, error)
	GetByIDs(ctx context.Context, ids []string) ([]*ProductWithRelations, error)
	// options/variants: on Update nil = leave the variant tree untouched, a
	// non-nil pointer replaces it wholesale; on Create they're the initial
	// tree.
	// attributeValues follows the same nil-vs-non-nil convention as options/
	// variants on Update: nil leaves existing product_attribute_values
	// untouched, a non-nil pointer replaces the whole set. Unlike options/
	// variants, attribute values are only ever fetched on single-product
	// reads (GetByID/GetBySlug) — see attachAttributeValuesToProducts's doc
	// comment — never on GetAll/GetByIDs, since specs aren't needed for list/
	// card rendering.
	Create(ctx context.Context, product *Product, options []ProductOptionInput, variants []ProductVariantInput, attributeValues []ProductAttributeValueInput) (*Product, error)
	Update(ctx context.Context, product *Product, options *[]ProductOptionInput, variants *[]ProductVariantInput, attributeValues *[]ProductAttributeValueInput) (*Product, error)
	// SaveStatus writes only status and rejection_reason (approve, submit,
	// archive, unarchive). Update never touches them, so a PUT that read the
	// product earlier cannot drag its status back (#99).
	SaveStatus(ctx context.Context, product *Product) (*Product, error)
	SoftDelete(ctx context.Context, id string) error
	Restore(ctx context.Context, id string) error
	// RecordRejection saves product's new status/rejection_reason (after
	// Product.Reject) and appends rejection to its history in one
	// transaction, so a rejection is never applied without its history row.
	RecordRejection(ctx context.Context, product *Product, rejection Rejection) (*Product, error)
	// ListRejections returns a product's rejection history, newest first.
	ListRejections(ctx context.Context, productID string) ([]Rejection, error)

	// Revisions (#95) — see Revision.
	// GetOpenRevision returns the product's pending or rejected revision,
	// nil when there is none.
	GetOpenRevision(ctx context.Context, productID string) (*Revision, error)
	// SaveOpenRevision creates the product's open revision, or overwrites
	// the existing one (payload, author, time) and makes it pending again.
	SaveOpenRevision(ctx context.Context, revision *Revision) (*Revision, error)
	// DeleteOpenRevision marks the open revision discarded (kept for the
	// history it may be linked to); false if there was none.
	DeleteOpenRevision(ctx context.Context, productID string) (bool, error)
	// ApplyRevision writes product exactly like Update and marks the
	// revision applied, in one transaction. It fails with a conflict when
	// the revision is no longer pending at version, or the product row no
	// longer has productUpdatedAt (someone changed it since it was read).
	ApplyRevision(ctx context.Context, product *Product, options *[]ProductOptionInput, variants *[]ProductVariantInput, attributeValues *[]ProductAttributeValueInput, revisionID string, version int, productUpdatedAt time.Time, decidedBy *string) (*Product, error)
	// RejectRevision marks the revision rejected and appends rejection to
	// the history, in one transaction; conflict when it is no longer
	// pending at version. The product itself is not touched.
	RejectRevision(ctx context.Context, revisionID string, version int, rejection Rejection) error
	// PendingRevisionProductIDs reports which of ids have a pending revision.
	PendingRevisionProductIDs(ctx context.Context, ids []string) (map[string]bool, error)
}

// CatalogPageRepository manages the single product_catalog_page row —
// deliberately no Create/Delete/List, the row already exists (seeded by
// migration) and is never removed.
type CatalogPageRepository interface {
	Get(ctx context.Context) (*CatalogPage, error)
	Update(ctx context.Context, input UpdateCatalogPageInput) (*CatalogPage, error)
}

// ProductLineRepository is intentionally a separate interface (not folded
// into ProductRepository) even though it lives in the same Go package/table
// migration — it's a simple independent CRUD lookup, same shape as
// brand/category's own repositories, not something Product's read/write
// paths depend on beyond a plain ID reference.
type ProductLineRepository interface {
	List(ctx context.Context, brandID *string, includeDeleted bool) ([]*ProductLine, error)
	GetByID(ctx context.Context, id string) (*ProductLine, error)
	Create(ctx context.Context, line *ProductLine) (*ProductLine, error)
	Update(ctx context.Context, line *ProductLine) (*ProductLine, error)
	SoftDelete(ctx context.Context, id string) error
	Restore(ctx context.Context, id string) error
}
