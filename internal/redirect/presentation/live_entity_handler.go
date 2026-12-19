package presentation

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/u-huey/elc-go/internal/platform/apperr"
	"github.com/u-huey/elc-go/internal/platform/httpserver"
	"github.com/u-huey/elc-go/internal/redirect/domain"
)

type LiveEntityHandler struct {
	repo domain.LiveEntityRepository
}

func NewLiveEntityHandler(repo domain.LiveEntityRepository) *LiveEntityHandler {
	return &LiveEntityHandler{repo: repo}
}

// RegisterLiveEntityRoutes mounts the lookup the web app's product and project pages use to
// learn the type and ID behind a path. Public and read-only, like the page it backs.
func RegisterLiveEntityRoutes(r chi.Router, h *LiveEntityHandler) {
	r.Get("/urls/resolve", h.Resolve)
}

type liveEntityResponse struct {
	EntityType string `json:"entity_type"`
	EntityID   string `json:"entity_id"`
}

func (h *LiveEntityHandler) Resolve(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		httpserver.WriteError(w, apperr.NewNotFoundError("url"))
		return
	}
	e, err := h.repo.LiveEntity(r.Context(), path)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	if e == nil {
		httpserver.WriteError(w, apperr.NewNotFoundError("url"))
		return
	}
	kind, ok := domain.LiveEntityKind(e.Table)
	if !ok {
		httpserver.WriteError(w, apperr.NewNotFoundError("url"))
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, liveEntityResponse{EntityType: kind, EntityID: e.ID})
}
