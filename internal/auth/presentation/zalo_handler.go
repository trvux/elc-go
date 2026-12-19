package presentation

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/u-huey/elc-go/internal/auth/application"
	"github.com/u-huey/elc-go/internal/auth/domain"
	"github.com/u-huey/elc-go/internal/platform/apperr"
	"github.com/u-huey/elc-go/internal/platform/httpserver"
	"github.com/u-huey/elc-go/internal/platform/ratelimit"
)

// ZaloLinks is what the handler needs from application.ZaloLinkService.
type ZaloLinks interface {
	NewCode(ctx context.Context, userID string) (string, time.Time, error)
	Poll(ctx context.Context, userID string) (bool, error)
	Status(ctx context.Context, userID string) (bool, string, error)
	CancelCode(ctx context.Context, userID string) error
	Unlink(ctx context.Context, userID string) error
}

// checkTimeout is above what Poll allows itself (application.ZaloPollBudget for the wait, then the
// messages read and the database), so it only ends a call that Poll's own limits did not. The
// server has no WriteTimeout. The Next action that calls this waits longer still.
const checkTimeout = application.ZaloPollBudget + 12*time.Second

var botUsernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._]{0,63}$`)

// ZaloHandler serves a staff member's own Zalo link. The user is always the one in the token: no
// route names another user, so nobody can create, check or remove someone else's link.
type ZaloHandler struct {
	svc          ZaloLinks // nil when ZALO_BOT_TOKEN is not set
	botURL       string
	checkTimeout time.Duration
	codeLimiter  *ratelimit.Limiter
	checkLimiter *ratelimit.Limiter
}

// NewZaloHandler builds the handler. svc is nil when Zalo is not configured: every route then
// answers 503. botUsername (ZALO_BOT_USERNAME) may be empty; then no link to the bot is offered.
func NewZaloHandler(svc ZaloLinks, botUsername string) *ZaloHandler {
	h := &ZaloHandler{
		svc:          svc,
		checkTimeout: checkTimeout,
		// A new code makes the old one useless and each costs a row. A check is one long wait on
		// Zalo (about 25 s), and the page starts the next as soon as one ends: one code's ten
		// minutes need about 25 checks, so 60 leaves room for a second code and a few errors.
		codeLimiter:  ratelimit.New(5, 10*time.Minute),
		checkLimiter: ratelimit.New(60, 10*time.Minute),
	}
	if botUsernamePattern.MatchString(strings.TrimSpace(botUsername)) {
		h.botURL = "https://zalo.me/" + strings.TrimSpace(botUsername)
	}
	return h
}

// RegisterZaloRoutes mounts the admin routes. Who may use them is domain.CanReceiveLeadNotices:
// whoever may link is sent at least the new-lead messages.
func RegisterZaloRoutes(r chi.Router, h *ZaloHandler, verifier httpserver.TokenVerifier) {
	r.Route("/admin/zalo", func(r chi.Router) {
		r.Use(noStore) // first, so refusals are not cached either
		r.Use(httpserver.RequireAuth(verifier))
		r.Use(httpserver.RequirePermission(domain.CanReceiveLeadNotices))
		r.Use(h.requireConfigured)
		r.Post("/link", h.CreateCode)
		r.Delete("/link", h.CancelCode)
		r.Post("/link/check", h.Check)
		r.Get("/me", h.Me)
		r.Delete("/me", h.Unlink)
	})
}

// noStore keeps codes and names out of any cache, on every route of the group.
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (h *ZaloHandler) requireConfigured(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.svc == nil {
			httpserver.WriteError(w, &apperr.AppError{Code: "ZALO_NOT_CONFIGURED", Message: "chưa cấu hình Zalo", Status: http.StatusServiceUnavailable})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *ZaloHandler) CreateCode(w http.ResponseWriter, r *http.Request) {
	uid, _ := httpserver.UserIDFromContext(r.Context())
	if !h.codeLimiter.Allow(uid) {
		httpserver.WriteError(w, apperr.NewTooManyRequestsError("tạo mã quá nhiều lần, thử lại sau ít phút"))
		return
	}
	code, expires, err := h.svc.NewCode(r.Context(), uid)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, zaloLinkResponse{Code: code, ExpiresAt: expires.UTC().Format(time.RFC3339), BotURL: h.botURL})
}

// Check waits once for messages to the bot (one long-poll) and says whether this admin is linked now.
func (h *ZaloHandler) Check(w http.ResponseWriter, r *http.Request) {
	uid, _ := httpserver.UserIDFromContext(r.Context())
	if !h.checkLimiter.Allow(uid) {
		httpserver.WriteError(w, apperr.NewTooManyRequestsError("kiểm tra quá nhiều lần, thử lại sau ít phút"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.checkTimeout)
	defer cancel()
	linked, err := h.svc.Poll(ctx, uid)
	if err != nil {
		if errors.Is(err, context.Canceled) && r.Context().Err() != nil {
			return // the admin closed the page: nobody is waiting for an answer, and it is no fault
		}
		if ctx.Err() != nil && errors.Is(err, context.DeadlineExceeded) {
			// This handler's own limit ran out; Poll's limits should have ended it sooner.
			httpserver.WriteError(w, &apperr.AppError{Code: "ZALO_TIMEOUT", Message: "kiểm tra mất quá lâu, thử lại sau", Status: http.StatusGatewayTimeout, Err: err})
			return
		}
		httpserver.WriteError(w, zaloFailure(err))
		return
	}
	resp := zaloMeResponse{Linked: linked}
	if linked {
		if _, name, err := h.svc.Status(r.Context(), uid); err == nil {
			resp.DisplayName = name
		}
	}
	httpserver.WriteJSON(w, http.StatusOK, resp)
}

func (h *ZaloHandler) Me(w http.ResponseWriter, r *http.Request) {
	uid, _ := httpserver.UserIDFromContext(r.Context())
	linked, name, err := h.svc.Status(r.Context(), uid)
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, zaloMeResponse{Linked: linked, DisplayName: name})
}

// CancelCode drops only the caller's waiting code, so a stale Cancel button cannot remove a real
// link (#82). Removing the link is Unlink's job.
func (h *ZaloHandler) CancelCode(w http.ResponseWriter, r *http.Request) {
	uid, _ := httpserver.UserIDFromContext(r.Context())
	if err := h.svc.CancelCode(r.Context(), uid); err != nil {
		httpserver.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *ZaloHandler) Unlink(w http.ResponseWriter, r *http.Request) {
	uid, _ := httpserver.UserIDFromContext(r.Context())
	if err := h.svc.Unlink(r.Context(), uid); err != nil {
		httpserver.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// zaloFailure turns what Poll returned into something the admin can act on. Only a Zalo failure
// shows its text (it never holds the token); anything else stays an ordinary 500.
func zaloFailure(err error) error {
	var zerr *domain.ZaloAPIError
	switch {
	case errors.Is(err, domain.ErrZaloTimeout):
		return &apperr.AppError{Code: "ZALO_TIMEOUT", Message: "Zalo trả lời quá chậm, thử lại sau", Status: http.StatusGatewayTimeout, Err: err}
	case errors.As(err, &zerr):
		return &apperr.AppError{Code: "ZALO_ERROR", Message: zerr.Error(), Status: http.StatusBadGateway, Err: err}
	default:
		return err
	}
}

type zaloLinkResponse struct {
	Code      string `json:"code"`
	ExpiresAt string `json:"expires_at"`
	BotURL    string `json:"bot_url,omitempty"`
}

type zaloMeResponse struct {
	Linked      bool   `json:"linked"`
	DisplayName string `json:"display_name,omitempty"`
}
