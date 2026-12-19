package presentation

import (
	"github.com/go-chi/chi/v5"

	authdomain "github.com/u-huey/elc-go/internal/auth/domain"
	"github.com/u-huey/elc-go/internal/platform/httpserver"
)

func RegisterRoutes(r chi.Router, h *ProductHandler, verifier httpserver.TokenVerifier) {
	r.Route("/products", func(r chi.Router) {
		// Public reads, but what they return depends on who asks: visitors see
		// published products only, staff (content:write) see every status.
		r.Group(func(r chi.Router) {
			r.Use(httpserver.OptionalAuth(verifier))
			r.Get("/", h.List)
			r.Get("/count", h.Count)
			// POST but read-only (batch fetch by a body-carried ID list) — the
			// public site uses this too, so it stays open.
			r.Post("/by-ids", h.GetByIDsBatch)
			r.Get("/slug/{slug}", h.GetBySlug)
			r.Get("/{id}", h.GetByID)
		})

		r.Group(func(r chi.Router) {
			r.Use(httpserver.RequireAuth(verifier))
			r.Use(httpserver.RequirePermission(authdomain.CanWriteContent))
			r.Post("/", h.Create)
			r.Put("/{id}", h.Update)
			r.Post("/{id}/restore", h.Restore)
			r.Post("/{id}/submit", h.SubmitForReview)
			r.Get("/{id}/rejections", h.Rejections)
			r.Get("/{id}/revision", h.GetRevision)
			r.Delete("/{id}/revision", h.DiscardRevision)
		})

		r.Group(func(r chi.Router) {
			r.Use(httpserver.RequireAuth(verifier))
			r.Use(httpserver.RequirePermission(authdomain.CanPublishContent))
			r.Post("/{id}/approve", h.Approve)
			r.Post("/{id}/reject", h.Reject)
			r.Post("/{id}/archive", h.Archive)
			r.Post("/{id}/unarchive", h.Unarchive)
			r.Post("/{id}/revision/approve", h.ApproveRevision)
			r.Post("/{id}/revision/reject", h.RejectRevision)
		})

		r.Group(func(r chi.Router) {
			r.Use(httpserver.RequireAuth(verifier))
			r.Use(httpserver.RequirePermission(authdomain.CanDeleteContent))
			r.Delete("/{id}", h.Delete)
		})
	})
}
