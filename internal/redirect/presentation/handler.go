package presentation

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/u-huey/elc-go/internal/platform/apperr"
	"github.com/u-huey/elc-go/internal/platform/httpserver"
	"github.com/u-huey/elc-go/internal/redirect/application"
	"github.com/u-huey/elc-go/internal/redirect/domain"
)

type Handler struct {
	repo domain.ReleaseRepository
}

func NewHandler(repo domain.ReleaseRepository) *Handler { return &Handler{repo: repo} }

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))

	items, total, err := application.ListRedirects(r.Context(), h.repo, domain.Filter{
		Search: q.Get("q"), Source: domain.Source(q.Get("source")), Limit: limit, Offset: offset,
	})
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	out := make([]redirectResponse, len(items))
	for i, it := range items {
		out[i] = toResponse(it)
	}
	httpserver.WriteJSON(w, http.StatusOK, listResponse{Items: out, Total: total})
}

// Create, Update and Delete write to the draft (routing 1.7): nothing changes for
// visitors until the draft is published.
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	who, ok := actor(w, r)
	if !ok {
		return
	}
	var req createRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpserver.WriteError(w, apperr.NewValidationError("invalid JSON body", nil))
		return
	}
	d, err := application.DraftCreate(r.Context(), h.repo, who, domain.CreateRedirectInput{
		FromPath: req.FromPath, ToPath: req.ToPath, Note: req.Note,
	})
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusAccepted, toDraftResponse(*d))
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	who, ok := actor(w, r)
	if !ok {
		return
	}
	var req updateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpserver.WriteError(w, apperr.NewValidationError("invalid JSON body", nil))
		return
	}
	d, err := application.DraftUpdate(r.Context(), h.repo, who, domain.UpdateRedirectInput{
		ID: chi.URLParam(r, "id"), ToPath: req.ToPath, Note: req.Note, IsActive: req.IsActive,
	})
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusAccepted, toDraftResponse(*d))
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	who, ok := actor(w, r)
	if !ok {
		return
	}
	d, err := application.DraftDelete(r.Context(), h.repo, who, chi.URLParam(r, "id"))
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusAccepted, toDraftResponse(*d))
}
