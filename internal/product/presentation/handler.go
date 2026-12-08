package presentation

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	attributedomain "github.com/trvux/elc-go/internal/attribute/domain"
	authdomain "github.com/trvux/elc-go/internal/auth/domain"
	"github.com/trvux/elc-go/internal/platform/apperr"
	"github.com/trvux/elc-go/internal/platform/httpserver"
	"github.com/trvux/elc-go/internal/product/application"
	"github.com/trvux/elc-go/internal/product/domain"
)

type ProductHandler struct {
	repo          domain.ProductRepository
	attributeRepo attributedomain.AttributeDefinitionRepository
}

func NewProductHandler(repo domain.ProductRepository, attributeRepo attributedomain.AttributeDefinitionRepository) *ProductHandler {
	return &ProductHandler{
		repo:          repo,
		attributeRepo: attributeRepo,
	}
}

func parseProductFilter(r *http.Request) (domain.ProductFilter, error) {
	q := r.URL.Query()

	filter := domain.ProductFilter{
		IncludeDeleted: q.Get("include_deleted") == "true",
	}

	if v := q.Get("category_id"); v != "" {
		filter.CategoryID = &v
	}
	if v := q.Get("category_ids"); v != "" {
		filter.CategoryIDs = splitNonEmpty(v)
	}
	if v := q.Get("brand_id"); v != "" {
		filter.BrandID = &v
	}
	if v := q.Get("brand_ids"); v != "" {
		filter.BrandIDs = splitNonEmpty(v)
	}
	if v := q.Get("product_line_id"); v != "" {
		filter.ProductLineID = &v
	}

	if v := q.Get("is_featured"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return filter, err
		}
		filter.IsFeatured = &b
	}
	if v := q.Get("status"); v != "" {
		status := domain.ProductStatus(v)
		if !status.IsValid() {
			return filter, apperr.NewValidationError("validation failed", map[string][]string{
				"status": {"invalid status value"},
			})
		}
		filter.Status = &status
	}

	limit, offset, err := httpserver.ParsePagination(r)
	if err != nil {
		return filter, err
	}
	filter.Limit = limit
	filter.Offset = offset

	filter.Search = strings.TrimSpace(q.Get("search"))

	if v := q.Get("min_price"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return filter, err
		}
		filter.MinPrice = &n
	}
	if v := q.Get("max_price"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return filter, err
		}
		filter.MaxPrice = &n
	}

	if v := q.Get("sort_by"); v != "" {
		switch v {
		case domain.SortByPriceAsc, domain.SortByPriceDesc, domain.SortByNewest:
			filter.SortBy = v
		default:
			return filter, apperr.NewValidationError("validation failed", map[string][]string{
				"sort_by": {"invalid sort_by value"},
			})
		}
	}

	// attr_<code>=val1,val2 (discrete facets) / attr_<code>_min /
	// attr_<code>_max (number-range facets) — same comma-joined convention
	// as brand_ids/category_ids above.
	for key, values := range q {
		if len(values) == 0 {
			continue
		}
		code, hasPrefix := strings.CutPrefix(key, "attr_")
		if !hasPrefix || code == "" {
			continue
		}
		switch {
		case strings.HasSuffix(code, "_min"):
			n, err := strconv.ParseFloat(values[0], 64)
			if err != nil {
				return filter, err
			}
			c := strings.TrimSuffix(code, "_min")
			if filter.AttributeRanges == nil {
				filter.AttributeRanges = map[string][2]*float64{}
			}
			bounds := filter.AttributeRanges[c]
			bounds[0] = &n
			filter.AttributeRanges[c] = bounds
		case strings.HasSuffix(code, "_max"):
			n, err := strconv.ParseFloat(values[0], 64)
			if err != nil {
				return filter, err
			}
			c := strings.TrimSuffix(code, "_max")
			if filter.AttributeRanges == nil {
				filter.AttributeRanges = map[string][2]*float64{}
			}
			bounds := filter.AttributeRanges[c]
			bounds[1] = &n
			filter.AttributeRanges[c] = bounds
		default:
			for _, v := range splitNonEmpty(values[0]) {
				filter.AttributeTokens = append(filter.AttributeTokens, code+":"+v)
			}
		}
	}

	return filter, nil
}

// isStaff reports whether the request carries a valid token whose role may
// write content (see httpserver.OptionalAuth on the read routes). Everyone
// else is a visitor.
func isStaff(r *http.Request) bool {
	role, _ := httpserver.RoleFromContext(r.Context())
	return authdomain.CanWriteContent(role)
}

// publicFilter pins a visitor's query to published, non-deleted rows no matter
// what the query string asked for. Because list, count, facets, total and
// search all read the same filter, pinning it here covers all of them.
func publicFilter(filter domain.ProductFilter) domain.ProductFilter {
	published := domain.ProductStatusPublished
	filter.Status = &published
	filter.IncludeDeleted = false
	return filter
}

// visibleTo hides a product from visitors unless it is published: they get
// "not found", never "forbidden", so the product's existence is not revealed.
func visibleTo(r *http.Request, p *domain.ProductWithRelations) bool {
	return p != nil && (isStaff(r) || p.Status() == domain.ProductStatusPublished)
}

func splitNonEmpty(s string) []string {
	parts := strings.Split(s, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			result = append(result, p)
		}
	}
	return result
}

func (h *ProductHandler) List(w http.ResponseWriter, r *http.Request) {
	filter, err := parseProductFilter(r)
	if err != nil {
		httpserver.WriteError(w, apperr.NewValidationError("invalid query params", nil))
		return
	}

	if !isStaff(r) {
		filter = publicFilter(filter)
	}

	result, err := application.ListProducts(r.Context(), h.repo, filter)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}

	httpserver.WriteJSON(w, http.StatusOK, toProductListResponse(result))
}

func (h *ProductHandler) Count(w http.ResponseWriter, r *http.Request) {
	filter, err := parseProductFilter(r)
	if err != nil {
		httpserver.WriteError(w, apperr.NewValidationError("invalid query params", nil))
		return
	}

	if !isStaff(r) {
		filter = publicFilter(filter)
	}

	count, err := application.CountProducts(r.Context(), h.repo, filter)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}

	httpserver.WriteJSON(w, http.StatusOK, map[string]int{"count": count})
}

func (h *ProductHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	p, err := application.GetProductByID(r.Context(), h.repo, id)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	if !visibleTo(r, p) {
		httpserver.WriteError(w, apperr.NewNotFoundError("product"))
		return
	}

	httpserver.WriteJSON(w, http.StatusOK, toProductResponse(p))
}

func (h *ProductHandler) GetBySlug(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")

	p, err := application.GetProductBySlug(r.Context(), h.repo, slug)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	if !visibleTo(r, p) {
		httpserver.WriteError(w, apperr.NewNotFoundError("product"))
		return
	}

	httpserver.WriteJSON(w, http.StatusOK, toProductResponse(p))
}

func (h *ProductHandler) GetByIDsBatch(w http.ResponseWriter, r *http.Request) {
	var req byIDsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpserver.WriteError(w, apperr.NewValidationError("invalid JSON body", nil))
		return
	}

	products, err := application.GetProductsByIDs(r.Context(), h.repo, req.IDs)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}

	if !isStaff(r) {
		visible := products[:0:0]
		for _, p := range products {
			if visibleTo(r, p) {
				visible = append(visible, p)
			}
		}
		products = visible
	}

	httpserver.WriteJSON(w, http.StatusOK, toProductResponseList(products))
}

func (h *ProductHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req createProductRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpserver.WriteError(w, apperr.NewValidationError("invalid JSON body", nil))
		return
	}

	input := domain.CreateProductInput{
		CategoryID: req.CategoryID, BrandID: req.BrandID,
		Name: req.Name, NameAlign: req.NameAlign, Slug: req.Slug,
		Description: req.Description,
		Images:      toImageAssetDomainList(req.Images),
		IsFeatured:  req.IsFeatured, OrderIndex: req.OrderIndex,
		MetaTitle: req.MetaTitle, MetaDescription: req.MetaDescription,
		ProductLineID:   req.ProductLineID,
		Highlights:      req.Highlights,
		Options:         toProductOptionInputList(req.Options),
		Variants:        toProductVariantInputList(req.Variants),
		AttributeValues: toAttributeValueInputList(req.AttributeValues),
	}

	p, err := application.CreateProduct(r.Context(), h.repo, h.attributeRepo, input)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}

	httpserver.WriteJSON(w, http.StatusCreated, toPlainProductResponse(p))
}

func (h *ProductHandler) Update(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	var req updateProductRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpserver.WriteError(w, apperr.NewValidationError("invalid JSON body", nil))
		return
	}

	input := domain.UpdateProductInput{
		ID:         id,
		CategoryID: req.CategoryID, BrandID: req.BrandID,
		Name: req.Name, NameAlign: req.NameAlign, Slug: req.Slug,
		Description: req.Description,
		Images:      toImageAssetDomainList(req.Images),
		IsFeatured:  req.IsFeatured, OrderIndex: req.OrderIndex,
		MetaTitle: req.MetaTitle, MetaDescription: req.MetaDescription,
		ProductLineID:   req.ProductLineID,
		Highlights:      req.Highlights,
		Options:         toProductOptionInputListPtr(req.Options),
		Variants:        toProductVariantInputListPtr(req.Variants),
		AttributeValues: toAttributeValueInputListPtr(req.AttributeValues),
	}

	p, err := application.UpdateProduct(r.Context(), h.repo, h.attributeRepo, input)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}

	httpserver.WriteJSON(w, http.StatusOK, toPlainProductResponse(p))
}

// rejectProductRequest carries the owner/admin's feedback when sending a
// proposed product back to draft — see domain.Product.Reject.
type rejectProductRequest struct {
	Reason string `json:"reason"`
}

func (h *ProductHandler) SubmitForReview(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	p, err := application.SubmitProductForReview(r.Context(), h.repo, id)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}

	httpserver.WriteJSON(w, http.StatusOK, toPlainProductResponse(p))
}

func (h *ProductHandler) Approve(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	p, err := application.ApproveProduct(r.Context(), h.repo, id)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}

	httpserver.WriteJSON(w, http.StatusOK, toPlainProductResponse(p))
}

func (h *ProductHandler) Reject(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	var req rejectProductRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpserver.WriteError(w, apperr.NewValidationError("invalid JSON body", nil))
		return
	}

	userID, _ := httpserver.UserIDFromContext(r.Context())
	p, err := application.RejectProduct(r.Context(), h.repo, id, req.Reason, userID)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}

	httpserver.WriteJSON(w, http.StatusOK, toPlainProductResponse(p))
}

func (h *ProductHandler) Archive(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	p, err := application.ArchiveProduct(r.Context(), h.repo, id)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}

	httpserver.WriteJSON(w, http.StatusOK, toPlainProductResponse(p))
}

func (h *ProductHandler) Unarchive(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	p, err := application.UnarchiveProduct(r.Context(), h.repo, id)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}

	httpserver.WriteJSON(w, http.StatusOK, toPlainProductResponse(p))
}

func (h *ProductHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	if err := application.DeleteProduct(r.Context(), h.repo, id); err != nil {
		httpserver.WriteError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *ProductHandler) Restore(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	if err := application.RestoreProduct(r.Context(), h.repo, id); err != nil {
		httpserver.WriteError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// Rejections lists a product's rejection history, newest first (#96).
func (h *ProductHandler) Rejections(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	rows, err := application.ListProductRejections(r.Context(), h.repo, id)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}

	out := make([]rejectionResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, toRejectionResponse(row))
	}
	httpserver.WriteJSON(w, http.StatusOK, out)
}
