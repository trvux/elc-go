package application

import (
	"context"

	attributedomain "github.com/u-huey/elc-go/internal/attribute/domain"
	"github.com/u-huey/elc-go/internal/platform/apperr"
	"github.com/u-huey/elc-go/internal/platform/seo"
	"github.com/u-huey/elc-go/internal/product/domain"
)

func UpdateProduct(ctx context.Context, repo domain.ProductRepository, attributeRepo attributedomain.AttributeDefinitionRepository, input domain.UpdateProductInput) (*domain.Product, error) {
	existing, err := repo.GetByID(ctx, input.ID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, apperr.NewNotFoundError("product")
	}
	u, err := prepareUpdate(ctx, attributeRepo, existing, input)
	if err != nil {
		return nil, err
	}
	return repo.Update(ctx, u.product, u.options, u.variants, u.attributeValues)
}

// preparedUpdate is an edit applied to an in-memory product and fully
// validated, not yet written — so the same checks serve a direct save, a
// revision waiting for review (#95), and applying that revision later.
type preparedUpdate struct {
	product         *domain.Product
	options         *[]domain.ProductOptionInput
	variants        *[]domain.ProductVariantInput
	attributeValues *[]domain.ProductAttributeValueInput
}

// prepareUpdate mutates existing.Product; callers that must not change the
// live product only persist the result through a revision.
func prepareUpdate(ctx context.Context, attributeRepo attributedomain.AttributeDefinitionRepository, existing *domain.ProductWithRelations, input domain.UpdateProductInput) (*preparedUpdate, error) {
	product := existing.Product

	if input.CategoryID != nil {
		if err := product.UpdateCategoryID(*input.CategoryID); err != nil {
			return nil, err
		}
	}
	if input.BrandID != nil {
		if err := product.UpdateBrandID(*input.BrandID); err != nil {
			return nil, err
		}
	}
	if input.Name != nil {
		if err := product.UpdateName(*input.Name); err != nil {
			return nil, err
		}
	}
	if input.NameAlign != nil {
		if err := product.UpdateNameAlign(*input.NameAlign); err != nil {
			return nil, err
		}
	}
	if input.Slug != nil {
		if err := product.UpdateSlug(*input.Slug); err != nil {
			return nil, err
		}
	}
	if input.Description != nil {
		product.UpdateDescription(input.Description)
	}

	if input.Images != nil {
		product.UpdateImages(input.Images)
	}

	if input.IsFeatured != nil {
		product.SetFeatured(*input.IsFeatured)
	}
	if input.OrderIndex != nil {
		product.Reorder(*input.OrderIndex)
	}
	if input.MetaTitle != nil && !seo.Unchanged(product.MetaTitle(), input.MetaTitle) {
		if err := product.UpdateMetaTitle(input.MetaTitle); err != nil {
			return nil, err
		}
	}
	if input.MetaDescription != nil && !seo.Unchanged(product.MetaDescription(), input.MetaDescription) {
		if err := product.UpdateMetaDescription(input.MetaDescription); err != nil {
			return nil, err
		}
	}
	if input.ProductLineID != nil {
		product.UpdateProductLineID(input.ProductLineID)
	}
	if input.Highlights != nil {
		product.UpdateHighlights(input.Highlights)
	}

	var variants *[]domain.ProductVariantInput
	if input.Variants != nil {
		resolved, err := resolveDefaultVariant(*input.Variants)
		if err != nil {
			return nil, err
		}
		if err := validateVariantPrices(resolved); err != nil {
			return nil, err
		}
		variants = &resolved
	}

	// Re-validate against the effective attribute set even when this
	// request doesn't resend AttributeValues (nil = "leave untouched") —
	// the category may have changed, or its required-attribute rules may
	// have changed since this product was last saved.
	effectiveAttributeValues := input.AttributeValues
	if effectiveAttributeValues == nil {
		converted := attributeValueRefsToInputs(existing.AttributeValues)
		effectiveAttributeValues = &converted
	}
	if err := validateAttributeValues(ctx, attributeRepo, product.CategoryID(), *effectiveAttributeValues); err != nil {
		return nil, err
	}

	return &preparedUpdate{product: product, options: input.Options, variants: variants, attributeValues: input.AttributeValues}, nil
}
