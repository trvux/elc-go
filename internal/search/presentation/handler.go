package presentation

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/u-huey/elc-go/internal/platform/apperr"
	"github.com/u-huey/elc-go/internal/platform/httpserver"
	"github.com/u-huey/elc-go/internal/platform/ratelimit"
	"github.com/u-huey/elc-go/internal/search/application"
)

// The header box searches as you type, so the limit is generous.
const (
	rateLimit  = 60
	rateWindow = time.Minute
)

type Handler struct {
	svc     *application.Service
	limiter *ratelimit.Limiter
}

func NewHandler(svc *application.Service) *Handler {
	return &Handler{svc: svc, limiter: ratelimit.New(rateLimit, rateWindow)}
}

// RegisterRoutes mounts the public header search. No login: it only ever
// returns published content.
func RegisterRoutes(r chi.Router, h *Handler) {
	r.Get("/search", h.Search)
}

func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	if !h.limiter.Allow(httpserver.ClientIP(r)) {
		httpserver.WriteError(w, apperr.NewTooManyRequestsError("please try again later"))
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, h.svc.Search(r.Context(), r.URL.Query().Get("q")))
}
