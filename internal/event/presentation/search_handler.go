package presentation

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	authdomain "github.com/u-huey/elc-go/internal/auth/domain"
	"github.com/u-huey/elc-go/internal/event/domain"
	"github.com/u-huey/elc-go/internal/platform/httpserver"
)

const (
	searchTermDays  = 90
	searchTermLimit = 200
)

// RegisterSearchTermRoutes mounts the staff report of what shoppers searched
// for, gated like /admin/urls.
func RegisterSearchTermRoutes(r chi.Router, h *EventHandler, verifier httpserver.TokenVerifier) {
	r.Route("/admin/search-terms", func(r chi.Router) {
		r.Use(httpserver.RequireAuth(verifier))
		r.Use(httpserver.RequirePermission(authdomain.CanWriteContent))
		r.Get("/", h.SearchTerms)
	})
}

type searchTermResponse struct {
	Term        string    `json:"term"`
	PagePath    string    `json:"page_path"`
	Searches    int       `json:"searches"`
	ZeroResults int       `json:"zero_results"`
	LastResults int       `json:"last_results"`
	LastAt      time.Time `json:"last_at"`
}

// SearchTerms covers the last 90 days; ?zero=true keeps terms that found nothing.
func (h *EventHandler) SearchTerms(w http.ResponseWriter, r *http.Request) {
	terms, err := h.repo.SearchTerms(r.Context(), domain.SearchTermFilter{
		Since:    time.Now().AddDate(0, 0, -searchTermDays),
		ZeroOnly: r.URL.Query().Get("zero") == "true",
		Limit:    searchTermLimit,
	})
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	items := make([]searchTermResponse, len(terms))
	for i, t := range terms {
		items[i] = searchTermResponse(t)
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}
