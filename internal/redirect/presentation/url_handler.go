package presentation

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	authdomain "github.com/u-huey/elc-go/internal/auth/domain"
	"github.com/u-huey/elc-go/internal/platform/apperr"
	"github.com/u-huey/elc-go/internal/platform/httpserver"
	"github.com/u-huey/elc-go/internal/redirect/application"
	"github.com/u-huey/elc-go/internal/redirect/domain"
)

type URLHandler struct {
	repo domain.URLRepository
}

func NewURLHandler(repo domain.URLRepository) *URLHandler { return &URLHandler{repo: repo} }

// RegisterURLRoutes mounts the URL ledger admin API, gated like /admin/redirects.
func RegisterURLRoutes(r chi.Router, h *URLHandler, verifier httpserver.TokenVerifier) {
	r.Route("/admin/urls", func(r chi.Router) {
		r.Use(httpserver.RequireAuth(verifier))
		r.Use(httpserver.RequirePermission(authdomain.CanWriteContent))
		r.Get("/", h.List)
		r.Put("/decision", h.Decide)
	})
}

type urlResponse struct {
	Path        string    `json:"path"`
	Status      string    `json:"status"`
	KeepGone    bool      `json:"keep_gone"`
	Target      string    `json:"target"`
	EntityTable string    `json:"entity_table"`
	Note        string    `json:"note"`
	ChangedAt   time.Time `json:"changed_at"`
	// Only the list fills it.
	NoindexReason string `json:"noindex_reason,omitempty"`
}

type urlListResponse struct {
	Items  []urlResponse            `json:"items"`
	Total  int                      `json:"total"`
	Counts map[domain.URLStatus]int `json:"counts"`
	// Noindex is the number of noindex paths for the same search.
	Noindex int `json:"noindex"`
}

type decisionRequest struct {
	Path     string `json:"path"`
	Decision string `json:"decision"`
	Note     string `json:"note"`
}

func toURLResponse(u *domain.URL) urlResponse {
	return urlResponse{
		Path: u.Path, Status: string(u.Status), KeepGone: u.KeepGone, Target: u.Target,
		EntityTable: u.EntityTable, Note: u.Note, ChangedAt: u.ChangedAt,
		NoindexReason: string(u.NoindexReason),
	}
}

func (h *URLHandler) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	result, err := application.ListURLs(r.Context(), h.repo, q.Get("status"), q.Get("q"), q.Get("noindex") == "true", page)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	out := make([]urlResponse, len(result.Items))
	for i, u := range result.Items {
		out[i] = toURLResponse(u)
	}
	httpserver.WriteJSON(w, http.StatusOK, urlListResponse{Items: out, Total: result.Total, Counts: result.Counts, Noindex: result.Noindex})
}

func (h *URLHandler) Decide(w http.ResponseWriter, r *http.Request) {
	var req decisionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpserver.WriteError(w, apperr.NewValidationError("invalid JSON body", nil))
		return
	}
	updated, err := application.DecideURL(r.Context(), h.repo, req.Path, domain.Decision(req.Decision), req.Note)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, toURLResponse(updated))
}
