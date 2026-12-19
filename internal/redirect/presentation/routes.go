package presentation

import (
	"github.com/go-chi/chi/v5"

	authdomain "github.com/u-huey/elc-go/internal/auth/domain"
	"github.com/u-huey/elc-go/internal/platform/httpserver"
)

// RegisterRoutes mounts the redirect admin API. Hand edits go to a draft that takes
// effect when published (routing 1.7, elc-temp#70); the URL ledger and the Next
// router then apply it. Gated like the other staff-only content routes (CanWriteContent/CanDeleteContent).
func RegisterRoutes(r chi.Router, h *Handler, verifier httpserver.TokenVerifier) {
	r.Route("/admin/redirects", func(r chi.Router) {
		r.Use(httpserver.RequireAuth(verifier))

		r.Group(func(r chi.Router) {
			r.Use(httpserver.RequirePermission(authdomain.CanWriteContent))
			r.Get("/", h.List)
			r.Post("/", h.Create)
			r.Put("/{id}", h.Update)

			r.Get("/draft", h.ListDraft)
			r.Delete("/draft", h.DiscardDraft)
			r.Post("/draft/preview", h.Preview)
			r.Get("/versions", h.ListVersions)
			r.Get("/versions/{n}", h.GetVersion)
			r.Get("/history", h.History)
		})

		r.Group(func(r chi.Router) {
			r.Use(httpserver.RequirePermission(authdomain.CanDeleteContent))
			r.Delete("/{id}", h.Delete)
			// a publish or a restore can delete redirects, like DELETE /{id}
			r.Post("/draft/publish", h.Publish)
			r.Post("/versions/{n}/restore", h.Restore)
		})
	})
}
