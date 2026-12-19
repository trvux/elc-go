package presentation

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/u-huey/elc-go/internal/platform/httpserver"
	"github.com/u-huey/elc-go/internal/redirect/application"
	"github.com/u-huey/elc-go/internal/redirect/domain"
)

type SitemapHandler struct {
	repo domain.SitemapRepository
}

func NewSitemapHandler(repo domain.SitemapRepository) *SitemapHandler {
	return &SitemapHandler{repo: repo}
}

// RegisterSitemapRoutes mounts what the web app builds its sitemap and robots tags from.
func RegisterSitemapRoutes(r chi.Router, h *SitemapHandler) {
	r.Get("/sitemap", h.List)
	r.Get("/indexability", h.Indexability)
}

type sitemapEntryResponse struct {
	Path    string     `json:"path"`
	Group   string     `json:"group"`
	LastMod *time.Time `json:"last_mod,omitempty"`
}

func (h *SitemapHandler) List(w http.ResponseWriter, r *http.Request) {
	entries, err := h.repo.SitemapEntries(r.Context())
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	items := make([]sitemapEntryResponse, len(entries))
	for i, e := range entries {
		items[i] = sitemapEntryResponse{Path: e.Path, Group: string(e.Group), LastMod: e.LastMod}
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

type indexabilityResponse struct {
	Index  bool   `json:"index"`
	Reason string `json:"reason,omitempty"`
}

func (h *SitemapHandler) Indexability(w http.ResponseWriter, r *http.Request) {
	reason, err := application.NoindexReason(r.Context(), h.repo, r.URL.Query().Get("path"))
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, indexabilityResponse{Index: reason == "", Reason: string(reason)})
}
