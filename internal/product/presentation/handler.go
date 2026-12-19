package presentation

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	attributedomain "github.com/u-huey/elc-go/internal/attribute/domain"
	authdomain "github.com/u-huey/elc-go/internal/auth/domain"
	"github.com/u-huey/elc-go/internal/platform/apperr"
	"github.com/u-huey/elc-go/internal/platform/httpserver"
	"github.com/u-huey/elc-go/internal/product/application"
	"github.com/u-huey/elc-go/internal/product/domain"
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
	// pending_revision=true: only products with an edit waiting for review
	// (#95). Staff only — publicFilter clears it for visitors.
	filter.PendingRevision = q.Get("pending_revision") == "true"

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
	filter.PendingRevision = false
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

	resp := toProductListResponse(result)
	if err := h.withPendingFlags(r, resp.Data); err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, resp)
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

	resp := []productResponse{toProductResponse(p)}
	if err := h.withPendingFlags(r, resp); err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, resp[0])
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

// reviewOptInHeader turns on review for this save. The old admin does not send
// it and has no review screen, so without it PUT behaves as it did before #95.
// Temporary: remove once every admin client has the review screen (elc-temp#171).
const reviewOptInHeader = "X-ELC-Review"

// Update is PUT /products/{id}. With reviewOptInHeader, an employee (no
// content:publish) editing a published or archived product gets 202 with a
// revision waiting for review — the live product is unchanged (#95). Everyone
// else gets 200 and the edit is live at once.
func (h *ProductHandler) Update(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if r.Header.Get(reviewOptInHeader) != "1" {
		h.updateDirect(w, r, id)
		return
	}

	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxUpdateBodyBytes))
	if err != nil {
		httpserver.WriteError(w, apperr.NewValidationError("invalid JSON body", nil))
		return
	}
	payload, err := canonicalUpdatePayload(raw)
	if err != nil {
		httpserver.WriteError(w, apperr.NewValidationError("invalid JSON body", nil))
		return
	}
	input, err := decodeUpdatePayload(id, payload)
	if err != nil {
		httpserver.WriteError(w, apperr.NewValidationError("invalid JSON body", nil))
		return
	}

	userID, _ := httpserver.UserIDFromContext(r.Context())
	role, _ := httpserver.RoleFromContext(r.Context())
	editor := application.Editor{UserID: userID, CanPublish: authdomain.CanPublishContent(role)}

	p, rev, err := application.EditProduct(r.Context(), h.repo, h.attributeRepo, input, payload, editor)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	if rev != nil {
		httpserver.WriteJSON(w, http.StatusAccepted, toRevisionResponse(rev))
		return
	}

	httpserver.WriteJSON(w, http.StatusOK, toPlainProductResponse(p))
}

func (h *ProductHandler) updateDirect(w http.ResponseWriter, r *http.Request, id string) {
	var raw json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		httpserver.WriteError(w, apperr.NewValidationError("invalid JSON body", nil))
		return
	}
	input, err := decodeUpdatePayload(id, raw)
	if err != nil {
		httpserver.WriteError(w, apperr.NewValidationError("invalid JSON body", nil))
		return
	}

	p, err := application.UpdateProduct(r.Context(), h.repo, h.attributeRepo, input)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, toPlainProductResponse(p))
}

// maxUpdateBodyBytes caps a reviewed PUT body — it may be stored whole as a revision.
const maxUpdateBodyBytes = 2 << 20

// updateRequestKeys are updateProductRequest's JSON names, exactly as spelled.
var updateRequestKeys = func() map[string]bool {
	keys := map[string]bool{}
	t := reflect.TypeOf(updateProductRequest{})
	for i := 0; i < t.NumField(); i++ {
		if name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ","); name != "" && name != "-" {
			keys[name] = true
		}
	}
	return keys
}()

// canonicalUpdatePayload keeps only the PUT body's known keys, spelled
// exactly. Go matches JSON keys case-insensitively but jsonb does not, so a
// raw body like {"Slug":"x"} would be applied while an admin UI reading
// payload.slug shows nothing — the revision stored, reviewed and applied must
// be the same bytes. Values are kept as sent, so absent stays "leave as is".
func canonicalUpdatePayload(raw []byte) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, errors.New("body must be a JSON object")
	}
	for k := range fields {
		if !updateRequestKeys[k] {
			delete(fields, k)
		}
	}
	return json.Marshal(fields)
}

// decodeUpdatePayload reads a PUT body — sent now, or stored in a revision
// and replayed on approve — into an update input.
func decodeUpdatePayload(id string, payload json.RawMessage) (domain.UpdateProductInput, error) {
	var req updateProductRequest
	if err := json.Unmarshal(payload, &req); err != nil {
		return domain.UpdateProductInput{}, err
	}
	return domain.UpdateProductInput{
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
	}, nil
}

func (h *ProductHandler) GetRevision(w http.ResponseWriter, r *http.Request) {
	rev, err := application.GetOpenRevision(r.Context(), h.repo, chi.URLParam(r, "id"))
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, toRevisionResponse(rev))
}

func (h *ProductHandler) DiscardRevision(w http.ResponseWriter, r *http.Request) {
	if err := application.DiscardRevision(r.Context(), h.repo, chi.URLParam(r, "id")); err != nil {
		httpserver.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// decideRevisionRequest: revision_id and version are what the admin reviewed
// (from GET /revision); required, so a newer edit is never decided unseen.
type decideRevisionRequest struct {
	RevisionID string `json:"revision_id"`
	Version    int    `json:"version"`
	Reason     string `json:"reason"`
}

func decodeDecideRevision(r *http.Request) (decideRevisionRequest, error) {
	var req decideRevisionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return req, apperr.NewValidationError("invalid JSON body", nil)
	}
	if req.RevisionID == "" {
		return req, apperr.NewValidationError("validation failed", map[string][]string{
			"revision_id": {"the reviewed revision id is required"},
		})
	}
	if req.Version < 1 {
		return req, apperr.NewValidationError("validation failed", map[string][]string{
			"version": {"the reviewed revision version is required"},
		})
	}
	return req, nil
}

func (h *ProductHandler) ApproveRevision(w http.ResponseWriter, r *http.Request) {
	req, err := decodeDecideRevision(r)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	userID, _ := httpserver.UserIDFromContext(r.Context())
	p, err := application.ApproveRevision(r.Context(), h.repo, h.attributeRepo, chi.URLParam(r, "id"), req.RevisionID, req.Version, userID, decodeUpdatePayload)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, toPlainProductResponse(p))
}

func (h *ProductHandler) RejectRevision(w http.ResponseWriter, r *http.Request) {
	req, err := decodeDecideRevision(r)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	userID, _ := httpserver.UserIDFromContext(r.Context())
	rej, err := application.RejectRevision(r.Context(), h.repo, chi.URLParam(r, "id"), req.RevisionID, req.Version, req.Reason, userID)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, toRejectionResponse(rej))
}

// withPendingFlags sets has_pending_revision on staff responses (the admin
// "Chờ duyệt" list); visitors never see the field.
func (h *ProductHandler) withPendingFlags(r *http.Request, out []productResponse) error {
	if !isStaff(r) || len(out) == 0 {
		return nil
	}
	ids := make([]string, len(out))
	for i := range out {
		ids[i] = out[i].ID
	}
	pending, err := h.repo.PendingRevisionProductIDs(r.Context(), ids)
	if err != nil {
		return err
	}
	for i := range out {
		v := pending[out[i].ID]
		out[i].HasPendingRevision = &v
	}
	return nil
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
