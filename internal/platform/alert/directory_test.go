package alert

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/u-huey/elc-go/internal/platform/httpserver"
)

func names(m map[string]string) func(context.Context) (map[string]string, error) {
	return func(context.Context) (map[string]string, error) { return m, nil }
}

func TestDirectoryEmailSaysWhereEachAddressComesFrom(t *testing.T) {
	d := NewDirectory(Config{
		EmailTo:     []string{"env@x.vn", "both@x.vn"},
		EmailLinked: FixedRecipients([]string{"both@x.vn", "db@x.vn"}),
	}, true, nil)
	v, err := d.Describe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !v.Email.Configured {
		t.Fatal("email should be configured")
	}
	want := []Entry{{Name: "env@x.vn", Reason: ReasonEnv}, {Name: "both@x.vn", Reason: ReasonEnv}, {Name: "db@x.vn", Reason: ReasonAccount}}
	if !slices.Equal(v.Email.Recipients, want) {
		t.Fatalf("got %+v, want %+v (each once; the .env one wins when both have it)", v.Email.Recipients, want)
	}
}

func TestDirectoryZaloMasksChatIDsAndNamesTheLinkedOnes(t *testing.T) {
	d := NewDirectory(Config{
		ZaloToken:   "SECRET-TOKEN",
		ZaloChatIDs: []string{"envchat1111"},
		ZaloLinked:  FixedRecipients([]string{"envchat1111", "linked-chat-9999"}),
	}, false, names(map[string]string{"linked-chat-9999": "An"}))
	v, err := d.Describe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{
		{Name: "…1111", Reason: ReasonEnv},
		{Name: "An", Detail: "…9999", Reason: ReasonLinked},
	}
	if !slices.Equal(v.Zalo.Recipients, want) {
		t.Fatalf("got %+v, want %+v", v.Zalo.Recipients, want)
	}
	raw, _ := json.Marshal(v)
	for _, leak := range []string{"SECRET-TOKEN", "envchat1111", "linked-chat-9999"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("the answer leaks %q: %s", leak, raw)
		}
	}
}

// "Not set up on the server" and "set up but nobody gets it" are different problems.
func TestDirectoryTellsNotConfiguredFromNobodyListed(t *testing.T) {
	d := NewDirectory(Config{EmailLinked: FixedRecipients(nil)}, true, nil)
	v, err := d.Describe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !v.Email.Configured || len(v.Email.Recipients) != 0 {
		t.Errorf("email: configured=%v n=%d, want configured with nobody", v.Email.Configured, len(v.Email.Recipients))
	}
	if v.Zalo.Configured {
		t.Error("zalo has no token: must say not configured")
	}
	raw, _ := json.Marshal(v)
	if strings.Contains(string(raw), "null") {
		t.Errorf("empty lists must be [] not null: %s", raw)
	}
	nomail, _ := NewDirectory(Config{EmailTo: []string{"a@x.vn"}}, false, nil).Describe(context.Background())
	if nomail.Email.Configured {
		t.Error("no SMTP: email must say not configured")
	}
}

func TestDirectoryReportsAReadFailureInsteadOfAWrongList(t *testing.T) {
	d := NewDirectory(Config{EmailLinked: func(context.Context) ([]string, error) { return nil, errors.New("db down") }}, true, nil)
	if _, err := d.Describe(context.Background()); err == nil {
		t.Fatal("want an error: a half list would look like the truth")
	}
}

type roleVerifier struct{}

func (roleVerifier) Verify(tok string) (httpserver.Claims, error) {
	if tok == "" || tok == "bad" {
		return httpserver.Claims{}, errors.New("bad token")
	}
	return httpserver.Claims{UserID: "u-" + tok, Role: tok}, nil
}

func TestDirectoryRouteIsForAlertRolesOnlyAndNeverCached(t *testing.T) {
	d := NewDirectory(Config{EmailTo: []string{"a@x.vn"}}, true, nil)
	r := chi.NewRouter()
	RegisterDirectoryRoutes(r, NewDirectoryHandler(d), roleVerifier{}, func(role string) bool { return role == "admin" })
	get := func(tok string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/admin/alerts/recipients", nil)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	if rec := get(""); rec.Code != http.StatusUnauthorized {
		t.Errorf("no token: %d", rec.Code)
	}
	if rec := get("member"); rec.Code != http.StatusForbidden {
		t.Errorf("member: %d", rec.Code)
	}
	rec := get("admin")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("admin: %d cache=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	var v View
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || len(v.Email.Recipients) != 1 {
		t.Fatalf("body %s: %v", rec.Body.String(), err)
	}
	if bad := httptest.NewRecorder(); true {
		req := httptest.NewRequest(http.MethodPost, "/admin/alerts/recipients", nil)
		req.Header.Set("Authorization", "Bearer admin")
		r.ServeHTTP(bad, req)
		if bad.Code != http.StatusMethodNotAllowed && bad.Code != http.StatusNotFound {
			t.Errorf("POST: %d, the route is read only", bad.Code)
		}
	}
}

func TestDirectoryMarksTheCallersOwnRowsOnly(t *testing.T) {
	d := NewDirectory(Config{
		EmailTo:     []string{"Me@x.vn"},
		EmailLinked: FixedRecipients([]string{"other@x.vn"}),
		ZaloToken:   "t",
		ZaloLinked:  FixedRecipients([]string{"my-chat-4444", "their-chat-5555"}),
	}, true, names(map[string]string{"my-chat-4444": "Tôi", "their-chat-5555": "Họ"})).
		WithSelf(func(context.Context, string) (Self, error) {
			return Self{Email: "me@x.vn", ChatID: "my-chat-4444"}, nil
		})
	r := chi.NewRouter()
	RegisterDirectoryRoutes(r, NewDirectoryHandler(d), roleVerifier{}, func(string) bool { return true })
	req := httptest.NewRequest(http.MethodGet, "/admin/alerts/recipients", nil)
	req.Header.Set("Authorization", "Bearer x")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	var v View
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if !v.Email.Recipients[0].Me || v.Email.Recipients[1].Me {
		t.Fatalf("email marks wrong: %+v", v.Email.Recipients)
	}
	if !v.Zalo.Recipients[0].Me || v.Zalo.Recipients[1].Me {
		t.Fatalf("zalo marks wrong: %+v", v.Zalo.Recipients)
	}
	if strings.Contains(rec.Body.String(), "my-chat-4444") {
		t.Fatal("chat id leaked")
	}
}
