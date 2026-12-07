package presentation

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/trvux/elc-go/internal/platform/apperr"
	"github.com/trvux/elc-go/internal/platform/httpserver"
	"github.com/trvux/elc-go/internal/redirect/application"
	"github.com/trvux/elc-go/internal/redirect/domain"
)

// Routing 1.7 (elc-temp#70): the draft, its preview and publish, versions, history, restore.

type draftResponse struct {
	FromPath     string    `json:"from_path"`
	Action       string    `json:"action"`
	ToPath       string    `json:"to_path"`
	IsActive     bool      `json:"is_active"`
	Note         string    `json:"note"`
	RestoredFrom *int64    `json:"restored_from"`
	DraftedBy    string    `json:"drafted_by"`
	DraftedAt    time.Time `json:"drafted_at"`
}

func toDraftResponse(d domain.Draft) draftResponse {
	return draftResponse{FromPath: d.FromPath, Action: string(d.Action), ToPath: d.ToPath, IsActive: d.IsActive,
		Note: d.Note, RestoredFrom: d.RestoredFrom, DraftedBy: d.DraftedBy, DraftedAt: d.DraftedAt}
}

type changeResponse struct {
	Seq       int64                 `json:"seq"`
	FromPath  string                `json:"from_path"`
	Before    *domain.RedirectState `json:"before"`
	After     *domain.RedirectState `json:"after"`
	Actor     string                `json:"actor"`
	ActorName string                `json:"actor_name"`
	VersionID *int64                `json:"version_id"`
	ChangedAt time.Time             `json:"changed_at"`
}

func toChanges(cs []domain.Change) []changeResponse {
	out := make([]changeResponse, len(cs))
	for i, c := range cs {
		out[i] = changeResponse{Seq: c.Seq, FromPath: c.FromPath, Before: c.Before, After: c.After, Actor: c.Actor,
			ActorName: c.ActorName, VersionID: c.VersionID, ChangedAt: c.ChangedAt}
	}
	return out
}

type versionResponse struct {
	ID              int64     `json:"id"`
	PublishedBy     string    `json:"published_by"`
	PublishedByName string    `json:"published_by_name"`
	PublishedAt     time.Time `json:"published_at"`
	Note            string    `json:"note"`
	RestoredFrom    *int64    `json:"restored_from"`
	Changes         int       `json:"changes"`
}

func toVersion(v domain.Version) versionResponse {
	return versionResponse{ID: v.ID, PublishedBy: v.PublishedBy, PublishedByName: v.PublishedByName,
		PublishedAt: v.PublishedAt, Note: v.Note, RestoredFrom: v.RestoredFrom, Changes: v.Changes}
}

type releaseResponse struct {
	// Committed false: a preview, nothing was kept; Version is the number it would get.
	Committed bool             `json:"committed"`
	Version   versionResponse  `json:"version"`
	Changes   []changeResponse `json:"changes"`
}

type publishRequest struct {
	Note string `json:"note"`
}

func actor(w http.ResponseWriter, r *http.Request) (string, bool) {
	id, ok := httpserver.UserIDFromContext(r.Context())
	if !ok || id == "" {
		httpserver.WriteError(w, apperr.NewUnauthorizedError("missing user"))
		return "", false
	}
	return id, true
}

func (h *Handler) ListDraft(w http.ResponseWriter, r *http.Request) {
	drafts, err := h.repo.ListDrafts(r.Context())
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	out := make([]draftResponse, len(drafts))
	for i, d := range drafts {
		out[i] = toDraftResponse(d)
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{"items": out})
}

// DiscardDraft drops the draft row for ?path=, or the whole draft without it.
func (h *Handler) DiscardDraft(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path != "" {
		p, err := domain.NormalizePath(path)
		if err != nil {
			httpserver.WriteError(w, err)
			return
		}
		path = p
	}
	if err := h.repo.DiscardDrafts(r.Context(), path); err != nil {
		httpserver.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) Preview(w http.ResponseWriter, r *http.Request) { h.release(w, r, false) }
func (h *Handler) Publish(w http.ResponseWriter, r *http.Request) { h.release(w, r, true) }

func (h *Handler) release(w http.ResponseWriter, r *http.Request, commit bool) {
	who, ok := actor(w, r)
	if !ok {
		return
	}
	var req publishRequest
	// the body is optional: no body means no note
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		httpserver.WriteError(w, apperr.NewValidationError("invalid JSON body", nil))
		return
	}
	rel, err := application.PublishDraft(r.Context(), h.repo, who, req.Note, commit)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, releaseResponse{Committed: rel.Committed, Version: toVersion(*rel.Version), Changes: toChanges(rel.Changes)})
}

func (h *Handler) ListVersions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	items, total, err := application.ListVersions(r.Context(), h.repo, limit, offset)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	out := make([]versionResponse, len(items))
	for i, v := range items {
		out[i] = toVersion(v)
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{"items": out, "total": total})
}

func versionID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "n"), 10, 64)
	if err != nil || id <= 0 {
		httpserver.WriteError(w, apperr.NewNotFoundError("phiên bản"))
		return 0, false
	}
	return id, true
}

// GetVersion returns a version with the changes it made.
func (h *Handler) GetVersion(w http.ResponseWriter, r *http.Request) {
	id, ok := versionID(w, r)
	if !ok {
		return
	}
	v, err := h.repo.GetVersion(r.Context(), id)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	if v == nil {
		httpserver.WriteError(w, apperr.NewNotFoundError("phiên bản"))
		return
	}
	changes, err := application.History(r.Context(), h.repo, domain.HistoryFilter{VersionID: id, Limit: 500})
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, releaseResponse{Committed: true, Version: toVersion(*v), Changes: toChanges(changes)})
}

func (h *Handler) Restore(w http.ResponseWriter, r *http.Request) {
	who, ok := actor(w, r)
	if !ok {
		return
	}
	id, ok := versionID(w, r)
	if !ok {
		return
	}
	plan, err := application.RestoreVersion(r.Context(), h.repo, who, id)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	out := make([]draftResponse, len(plan.Drafts))
	for i, d := range plan.Drafts {
		out[i] = toDraftResponse(d)
	}
	warnings := plan.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{"items": out, "warnings": warnings})
}

func (h *Handler) History(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	changes, err := application.History(r.Context(), h.repo, domain.HistoryFilter{FromPath: q.Get("path"), Limit: limit})
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{"items": toChanges(changes)})
}
