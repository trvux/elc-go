package presentation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"github.com/u-huey/elc-go/internal/auth/application"
	"github.com/u-huey/elc-go/internal/auth/domain"
	"github.com/u-huey/elc-go/internal/platform/httpserver"
)

// tokens: the bearer string is the role, the user id is "u-<role>".
type fakeVerifier struct{}

func (fakeVerifier) Verify(tok string) (httpserver.Claims, error) {
	if tok == "" || tok == "bad" {
		return httpserver.Claims{}, errors.New("bad token")
	}
	return httpserver.Claims{UserID: "u-" + tok, Role: tok}, nil
}

type fakeLinks struct {
	mu        sync.Mutex
	calls     []string // "method:user"
	pollErr   error
	pollWait  bool // block until the context ends
	linked    bool
	name      string
	codeErr   error
	unlinkErr error
}

func (f *fakeLinks) rec(s string) { f.mu.Lock(); f.calls = append(f.calls, s); f.mu.Unlock() }
func (f *fakeLinks) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeLinks) NewCode(_ context.Context, uid string) (string, time.Time, error) {
	f.rec("NewCode:" + uid)
	return "ELC-7K3MQ9XA", time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC), f.codeErr
}
func (f *fakeLinks) Poll(ctx context.Context, uid string) (bool, error) {
	f.rec("Poll:" + uid)
	if f.pollWait {
		<-ctx.Done()
		return false, ctx.Err()
	}
	return f.linked, f.pollErr
}
func (f *fakeLinks) Status(_ context.Context, uid string) (bool, string, error) {
	f.rec("Status:" + uid)
	return f.linked, f.name, nil
}
func (f *fakeLinks) CancelCode(_ context.Context, uid string) error {
	f.rec("CancelCode:" + uid)
	return f.unlinkErr
}
func (f *fakeLinks) Unlink(_ context.Context, uid string) error {
	f.rec("Unlink:" + uid)
	return f.unlinkErr
}

func newRouter(h *ZaloHandler) http.Handler {
	r := chi.NewRouter()
	RegisterZaloRoutes(r, h, fakeVerifier{})
	return r
}

func do(t *testing.T, h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("body %q is not JSON: %v", rec.Body.String(), err)
	}
	return m
}

var allRoutes = [][2]string{
	{"POST", "/admin/zalo/link"}, {"POST", "/admin/zalo/link/check"}, {"GET", "/admin/zalo/me"}, {"DELETE", "/admin/zalo/me"}, {"DELETE", "/admin/zalo/link"},
}

func TestAMemberCannotCreateACodeOrTouchAnyZaloRoute(t *testing.T) {
	f := &fakeLinks{}
	h := newRouter(NewZaloHandler(f, "elcbot"))
	for _, rt := range allRoutes {
		if rec := do(t, h, rt[0], rt[1], "member", ""); rec.Code != http.StatusForbidden {
			t.Errorf("member %s %s: %d, want 403", rt[0], rt[1], rec.Code)
		}
	}
	for _, rt := range allRoutes {
		if rec := do(t, h, rt[0], rt[1], "", ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("anonymous %s %s: %d, want 401", rt[0], rt[1], rec.Code)
		}
	}
	if len(f.got()) != 0 {
		t.Errorf("the service was called: %v", f.got())
	}
}

func TestStaffCreateACodeForThemselvesOnly(t *testing.T) {
	for _, role := range []string{"user", "admin", "super_admin"} {
		f := &fakeLinks{}
		rec := do(t, newRouter(NewZaloHandler(f, "elcbot")), "POST", "/admin/zalo/link", role, `{"user_id":"someone-else"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", role, rec.Code, rec.Body)
		}
		m := decode(t, rec)
		if m["code"] != "ELC-7K3MQ9XA" || m["expires_at"] != "2026-12-07T10:00:00Z" || m["bot_url"] != "https://zalo.me/elcbot" {
			t.Errorf("%s: body %v", role, m)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("a code must not be cached: %q", rec.Header().Get("Cache-Control"))
		}
		if got := f.got(); len(got) != 1 || got[0] != "NewCode:u-"+role {
			t.Errorf("%s: calls %v, want only its own id from the token", role, got)
		}
	}
}

func TestNoBotUsernameMeansNoBotLink(t *testing.T) {
	for _, name := range []string{"", "bad name/../x"} {
		m := decode(t, do(t, newRouter(NewZaloHandler(&fakeLinks{}, name)), "POST", "/admin/zalo/link", "admin", ""))
		if _, has := m["bot_url"]; has {
			t.Errorf("username %q gave a link: %v", name, m["bot_url"])
		}
	}
}

func TestAnAdminCannotUnlinkAnotherAdmin(t *testing.T) {
	f := &fakeLinks{}
	h := newRouter(NewZaloHandler(f, ""))
	// the only DELETE takes the id from the token: ids in the query or body change nothing
	if rec := do(t, h, "DELETE", "/admin/zalo/me?id=u-victim&user_id=u-victim", "admin", `{"id":"u-victim","user_id":"u-victim"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("got %d", rec.Code)
	}
	if got := f.got(); len(got) != 1 || got[0] != "Unlink:u-admin" {
		t.Fatalf("calls %v, want only Unlink:u-admin", got)
	}
	// and there is no route that names another user
	for _, p := range []string{"/admin/zalo/u-victim", "/admin/zalo/me/u-victim", "/admin/zalo/u-victim/link"} {
		if rec := do(t, h, "DELETE", p, "admin", ""); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("DELETE %s: %d, want 404/405", p, rec.Code)
		}
	}
	if n := len(f.got()); n != 1 {
		t.Errorf("%d calls after probing other paths", n)
	}
}

// #82: the Cancel button must only drop the waiting code, never the real link.
func TestCancelCodeOnlyAsksToDropTheWaitingCodeOfTheCaller(t *testing.T) {
	f := &fakeLinks{}
	h := newRouter(NewZaloHandler(f, ""))
	if rec := do(t, h, "DELETE", "/admin/zalo/link?id=u-victim", "admin", `{"user_id":"u-victim"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("got %d", rec.Code)
	}
	if got := f.got(); len(got) != 1 || got[0] != "CancelCode:u-admin" {
		t.Fatalf("calls %v, want only CancelCode:u-admin (never Unlink)", got)
	}
}

func TestMeSaysWhetherTheZaloIsLinkedAndTheName(t *testing.T) {
	f := &fakeLinks{linked: true, name: "An"}
	m := decode(t, do(t, newRouter(NewZaloHandler(f, "")), "GET", "/admin/zalo/me", "admin", ""))
	if m["linked"] != true || m["display_name"] != "An" {
		t.Errorf("got %v", m)
	}
	f = &fakeLinks{}
	m = decode(t, do(t, newRouter(NewZaloHandler(f, "")), "GET", "/admin/zalo/me", "admin", ""))
	if m["linked"] != false {
		t.Errorf("got %v", m)
	}
}

func TestCheckReportsLinkedWithTheName(t *testing.T) {
	f := &fakeLinks{linked: true, name: "An"}
	rec := do(t, newRouter(NewZaloHandler(f, "")), "POST", "/admin/zalo/link/check", "admin", "")
	m := decode(t, rec)
	if rec.Code != 200 || m["linked"] != true || m["display_name"] != "An" {
		t.Errorf("got %d %v", rec.Code, m)
	}
	if got := f.got(); got[0] != "Poll:u-admin" {
		t.Errorf("calls %v", got)
	}
}

func TestCheckWhenZaloIsOutOfQuotaAnswers502WithAClearMessage(t *testing.T) {
	f := &fakeLinks{pollErr: &domain.ZaloAPIError{Err: errors.New("zalo: hết hạn mức tin hằng tháng của bot (429, quota exceeded)")}}
	rec := do(t, newRouter(NewZaloHandler(f, "")), "POST", "/admin/zalo/link/check", "admin", "")
	m := decode(t, rec)
	if rec.Code != http.StatusBadGateway || m["code"] != "ZALO_ERROR" || !strings.Contains(fmt.Sprint(m["message"]), "hạn mức") {
		t.Errorf("got %d %v", rec.Code, m)
	}
}

func TestCheckDatabaseErrorIsAnOrdinary500WithoutDetail(t *testing.T) {
	f := &fakeLinks{pollErr: errors.New("pgx: password authentication failed for user elc")}
	rec := do(t, newRouter(NewZaloHandler(f, "")), "POST", "/admin/zalo/link/check", "admin", "")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "pgx") {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
}

func TestCheckThatTakesTooLongAnswers504InsteadOfHanging(t *testing.T) {
	f := &fakeLinks{pollWait: true}
	h := NewZaloHandler(f, "")
	h.checkTimeout = 50 * time.Millisecond
	start := time.Now()
	rec := do(t, newRouter(h), "POST", "/admin/zalo/link/check", "admin", "")
	if rec.Code != http.StatusGatewayTimeout || time.Since(start) > 2*time.Second {
		t.Errorf("got %d after %v", rec.Code, time.Since(start))
	}
}

func TestCreatingCodesAndCheckingAreRateLimitedPerUser(t *testing.T) {
	h := newRouter(NewZaloHandler(&fakeLinks{}, ""))
	codes := map[int]int{}
	for i := 0; i < 8; i++ {
		codes[do(t, h, "POST", "/admin/zalo/link", "admin", "").Code]++
	}
	if codes[200] != 5 || codes[429] != 3 {
		t.Errorf("codes: %v, want 5 ok then 429", codes)
	}
	if rec := do(t, h, "POST", "/admin/zalo/link", "super_admin", ""); rec.Code != 200 {
		t.Errorf("another user shares the limit: %d", rec.Code)
	}
	checks := map[int]int{}
	for i := 0; i < 70; i++ {
		checks[do(t, h, "POST", "/admin/zalo/link/check", "admin", "").Code]++
	}
	if checks[200] != 60 || checks[429] != 10 {
		t.Errorf("checks: %v, want 60 ok then 429", checks)
	}
}

// The page keeps one check open while the admin sends the code; the handler must not cut a
// whole long-poll short and call it a timeout.
func TestTheCheckOutlastsAWholeLongPoll(t *testing.T) {
	if checkTimeout < application.ZaloPollBudget+10*time.Second {
		t.Errorf("checkTimeout %v, want well above the Poll budget %v", checkTimeout, application.ZaloPollBudget)
	}
}

func TestWithoutAZaloTokenEveryRouteAnswers503AndNothingRuns(t *testing.T) {
	h := newRouter(NewZaloHandler(nil, "elcbot"))
	for _, rt := range allRoutes {
		rec := do(t, h, rt[0], rt[1], "admin", "")
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "chưa cấu hình Zalo") {
			t.Errorf("%s %s: %d %s", rt[0], rt[1], rec.Code, rec.Body)
		}
	}
	// the role check still comes first
	if rec := do(t, h, "GET", "/admin/zalo/me", "member", ""); rec.Code != http.StatusForbidden {
		t.Errorf("member without config: %d, want 403", rec.Code)
	}
}

// The real service with a Zalo that never answers: the admin gets 504, not an empty 200.
type hangingBot struct{}

func (hangingBot) GetUpdates(ctx context.Context, _ int) ([]domain.ZaloUpdate, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (hangingBot) SendMessage(context.Context, string, string) error { return nil }

type noLinkRepo struct{ domain.ZaloLinkRepository }

func (noLinkRepo) GetLink(context.Context, string) (bool, string, error) { return false, "", nil }

func TestCheckWithTheRealServiceAndAHangingZaloAnswers504(t *testing.T) {
	svc := application.NewZaloLinkService(hangingBot{}, noLinkRepo{}, zap.NewNop()).WithBudget(50 * time.Millisecond)
	start := time.Now()
	rec := do(t, newRouter(NewZaloHandler(svc, "")), "POST", "/admin/zalo/link/check", "admin", "")
	m := decode(t, rec)
	if rec.Code != http.StatusGatewayTimeout || m["code"] != "ZALO_TIMEOUT" || time.Since(start) > 2*time.Second {
		t.Fatalf("got %d %v after %v", rec.Code, m, time.Since(start))
	}
}

func TestEveryAnswerIsNotCachedBecauseTheyCarryCodesAndNames(t *testing.T) {
	h := newRouter(NewZaloHandler(&fakeLinks{linked: true, name: "An"}, ""))
	for _, rt := range allRoutes {
		if rec := do(t, h, rt[0], rt[1], "admin", ""); rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s: Cache-Control %q", rt[0], rt[1], rec.Header().Get("Cache-Control"))
		}
	}
}

func TestACallerWhoGaveUpIsNotAnError(t *testing.T) {
	f := &fakeLinks{pollWait: true}
	h := newRouter(NewZaloHandler(f, ""))
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("POST", "/admin/zalo/link/check", nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer admin")
	rec := httptest.NewRecorder()
	go func() { time.Sleep(30 * time.Millisecond); cancel() }()
	h.ServeHTTP(rec, req)
	if rec.Code >= 500 {
		t.Errorf("a client that left got %d", rec.Code)
	}
}

func TestBotUsernameIsTrimmedAndDotsAloneAreNotNames(t *testing.T) {
	if got := NewZaloHandler(&fakeLinks{}, "  elcbot \n").botURL; got != "https://zalo.me/elcbot" {
		t.Errorf("got %q", got)
	}
	for _, bad := range []string{".", "..", ".x", "a/b"} {
		if got := NewZaloHandler(&fakeLinks{}, bad).botURL; got != "" {
			t.Errorf("%q gave %q", bad, got)
		}
	}
}

// A slow database is not Zalo's fault and must not be reported as such.
func TestASlowDatabaseIsAnOrdinary500NotAZaloTimeout(t *testing.T) {
	f := &fakeLinks{pollErr: fmt.Errorf("zalo link repository: %w", context.DeadlineExceeded)}
	rec := do(t, newRouter(NewZaloHandler(f, "")), "POST", "/admin/zalo/link/check", "admin", "")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "Zalo") {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
}

func TestRefusalsAreNotCachedEither(t *testing.T) {
	h := newRouter(NewZaloHandler(nil, ""))
	for _, tc := range []struct {
		tok  string
		want int
	}{{"", 401}, {"member", 403}, {"admin", 503}} {
		rec := do(t, h, "GET", "/admin/zalo/me", tc.tok, "")
		if rec.Code != tc.want || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("token %q: %d, Cache-Control %q", tc.tok, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
}

// The check must hold a whole long-poll: what the service gets is far past the old 30 s, and
// what the bot gets (a 24 s wait) fits inside it.
type deadlineLinks struct {
	fakeLinks
	left time.Duration
}

func (d *deadlineLinks) Poll(ctx context.Context, _ string) (bool, error) {
	dl, _ := ctx.Deadline()
	d.left = time.Until(dl)
	return false, nil
}

func TestCheckGivesPollMoreThanTheOldThirtySeconds(t *testing.T) {
	d := &deadlineLinks{}
	do(t, newRouter(NewZaloHandler(d, "")), "POST", "/admin/zalo/link/check", "admin", "")
	if d.left < 35*time.Second {
		t.Errorf("Poll got %v, want well over a 24 s wait plus the work after it", d.left)
	}
}

type waitBot struct{ wait, left time.Duration }

func (b *waitBot) GetUpdates(ctx context.Context, sec int) ([]domain.ZaloUpdate, error) {
	dl, _ := ctx.Deadline()
	b.wait, b.left = time.Duration(sec)*time.Second, time.Until(dl)
	return nil, domain.ErrZaloNoUpdates
}
func (*waitBot) SendMessage(context.Context, string, string) error { return nil }

func TestARealCheckAsksZaloForALongWaitThatFitsItsDeadline(t *testing.T) {
	b := &waitBot{}
	svc := application.NewZaloLinkService(b, noLinkRepo{}, zap.NewNop())
	rec := do(t, newRouter(NewZaloHandler(svc, "")), "POST", "/admin/zalo/link/check", "admin", "")
	if rec.Code != 200 || b.wait < 20*time.Second || b.wait >= b.left {
		t.Errorf("code %d, bot asked to wait %v with %v left", rec.Code, b.wait, b.left)
	}
}
