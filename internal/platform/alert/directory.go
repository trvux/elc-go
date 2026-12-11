package alert

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/trvux/elc-go/internal/platform/httpserver"
	"github.com/trvux/elc-go/internal/platform/zalobot"
)

// Why somebody is on a channel's list. env: written in the server's .env (ADMIN_EMAILS,
// ALERT_ZALO_CHAT_IDS). account: an admin/super_admin account in the database (email). linked: an
// admin who linked their own Zalo.
const (
	ReasonEnv     = "env"
	ReasonAccount = "account"
	ReasonLinked  = "linked"
)

// Entry is one person a channel tells. A Zalo chat id is never shown whole.
type Entry struct {
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
	Reason string `json:"reason"`
}

// ChannelView is one channel. Configured is false when the server cannot send on it at all (no
// SMTP, no Zalo token); a configured channel with no Recipients is the dangerous case: nobody is told.
type ChannelView struct {
	Configured bool    `json:"configured"`
	Recipients []Entry `json:"recipients"`
}

// View is who is told about an incident right now, and why.
type View struct {
	Email ChannelView `json:"email"`
	Zalo  ChannelView `json:"zalo"`
}

// Directory answers "who gets an alert?" from the same lists the channels send to (Config), so
// the answer cannot drift from what is really sent.
type Directory struct {
	cfg      Config
	mailerOn bool
	names    func(ctx context.Context) (map[string]string, error) // chat id -> the linked account's name
}

// NewDirectory describes the channels Build makes from cfg. mailerOn is whether SMTP is set up;
// names gives the display name of each linked chat (nil is fine).
func NewDirectory(cfg Config, mailerOn bool, names func(ctx context.Context) (map[string]string, error)) *Directory {
	return &Directory{cfg: cfg, mailerOn: mailerOn, names: names}
}

const directoryTimeout = 5 * time.Second

// Describe reads the lists now. A list that cannot be read is an error, not a shorter answer: a
// half list would look like the truth.
func (d *Directory) Describe(ctx context.Context) (View, error) {
	ctx, cancel := context.WithTimeout(ctx, directoryTimeout)
	defer cancel()

	v := View{
		Email: ChannelView{Configured: d.mailerOn && (len(d.cfg.EmailTo) > 0 || d.cfg.EmailLinked != nil), Recipients: []Entry{}},
		Zalo:  ChannelView{Configured: d.cfg.ZaloToken != "", Recipients: []Entry{}},
	}

	if v.Email.Configured {
		seen := map[string]bool{}
		for _, a := range d.cfg.EmailTo {
			if !seen[a] {
				seen[a] = true
				v.Email.Recipients = append(v.Email.Recipients, Entry{Name: a, Reason: ReasonEnv})
			}
		}
		if d.cfg.EmailLinked != nil {
			ids, err := d.cfg.EmailLinked(ctx)
			if err != nil {
				return View{}, err
			}
			for _, a := range ids {
				if !seen[a] {
					seen[a] = true
					v.Email.Recipients = append(v.Email.Recipients, Entry{Name: a, Reason: ReasonAccount})
				}
			}
		}
	}

	if v.Zalo.Configured {
		seen := map[string]bool{}
		for _, id := range d.cfg.ZaloChatIDs {
			if !seen[id] {
				seen[id] = true
				v.Zalo.Recipients = append(v.Zalo.Recipients, Entry{Name: zalobot.Mask(id), Reason: ReasonEnv})
			}
		}
		if d.cfg.ZaloLinked != nil {
			ids, err := d.cfg.ZaloLinked(ctx)
			if err != nil {
				return View{}, err
			}
			var who map[string]string
			if d.names != nil {
				if who, err = d.names(ctx); err != nil {
					return View{}, err
				}
			}
			for _, id := range slices.Clone(ids) {
				if seen[id] {
					continue
				}
				seen[id] = true
				e := Entry{Name: zalobot.Mask(id), Reason: ReasonLinked}
				if n := who[id]; n != "" {
					e.Name, e.Detail = n, zalobot.Mask(id)
				}
				v.Zalo.Recipients = append(v.Zalo.Recipients, e)
			}
		}
	}
	return v, nil
}

// DirectoryHandler serves the read-only "who is told" page.
type DirectoryHandler struct{ d *Directory }

func NewDirectoryHandler(d *Directory) *DirectoryHandler { return &DirectoryHandler{d: d} }

// RegisterDirectoryRoutes mounts GET /admin/alerts/recipients for the roles may accepts
// (domain.CanReceiveAlerts, passed in so this package does not import auth).
func RegisterDirectoryRoutes(r chi.Router, h *DirectoryHandler, verifier httpserver.TokenVerifier, may func(role string) bool) {
	r.Route("/admin/alerts", func(r chi.Router) {
		r.Use(noStore)
		r.Use(httpserver.RequireAuth(verifier))
		r.Use(httpserver.RequirePermission(may))
		r.Get("/recipients", h.Get)
	})
}

func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (h *DirectoryHandler) Get(w http.ResponseWriter, r *http.Request) {
	v, err := h.d.Describe(r.Context())
	if err != nil {
		httpserver.WriteError(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, v)
}
