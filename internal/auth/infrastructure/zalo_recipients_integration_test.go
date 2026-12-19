//go:build integration

package infrastructure

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/u-huey/elc-go/internal/auth/domain"
)

// zaloPool refuses to run unless the database is named *_test AND ZALO_TEST_DESTRUCTIVE=1 is
// set: these tests delete users, so a restored copy of production that happens to end in _test
// must not be enough.
func zaloPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	if os.Getenv("ZALO_TEST_DESTRUCTIVE") != "1" {
		t.Skip("set ZALO_TEST_DESTRUCTIVE=1 (and use a throwaway *_test database): this test deletes users")
	}
	pool, err := pgxpool.New(context.Background(), os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var name string
	if err := pool.QueryRow(context.Background(), `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(name, "_test") {
		t.Skipf("database %q is not a *_test database; create one and run migration 000009 there", name)
	}
	return pool
}

func countRows(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestZaloDeletingTheUserDeletesTheLinkAndItsCodes(t *testing.T) {
	pool := zaloPool(t)
	ctx := context.Background()
	uid := mustSeedUserID(ctx, t, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO zalo_recipients (user_id, chat_id, display_name) VALUES ($1, 'zz-chat-1', 'An')`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO zalo_link_codes (code_hash, user_id, expires_at) VALUES ('zz-hash-1', $1, now() + interval '10 minutes')`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, uid); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM zalo_recipients WHERE user_id = $1`, uid); n != 0 {
		t.Errorf("%d link rows survived the user", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM zalo_link_codes WHERE user_id = $1`, uid); n != 0 {
		t.Errorf("%d code rows survived the user", n)
	}
}

func TestZaloAChatIDCannotBelongToTwoUsers(t *testing.T) {
	pool := zaloPool(t)
	ctx := context.Background()
	a, b := mustSeedUserID(ctx, t, pool), mustSeedUserID(ctx, t, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO zalo_recipients (user_id, chat_id) VALUES ($1, 'zz-chat-2')`, a); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO zalo_recipients (user_id, chat_id) VALUES ($1, 'zz-chat-2')`, b); err == nil {
		t.Error("the same chat_id was linked to two users")
	}
}

// The down migration must run, and must leave no table behind. It runs in a transaction that is
// rolled back, so the other tests keep their tables.
func TestZaloDownMigrationRuns(t *testing.T) {
	pool := zaloPool(t)
	ctx := context.Background()
	down, err := os.ReadFile("../migrations/000009_zalo_recipients.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, string(down)); err != nil {
		t.Fatalf("down failed: %v", err)
	}
	var left int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_name IN ('zalo_recipients', 'zalo_link_codes')`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("%d zalo tables left after down", left)
	}
}

func TestZaloRepositoryLinkRules(t *testing.T) {
	pool := zaloPool(t)
	ctx := context.Background()
	repo := NewPostgresZaloLinkRepository(pool)
	now := time.Now()
	a, b := mustSeedUserID(ctx, t, pool), mustSeedUserID(ctx, t, pool)
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM zalo_recipients WHERE chat_id LIKE 'zz-%'`) })

	// a good code links, and the second delivery of the same message is "already", not a second link
	if err := repo.ReplaceCode(ctx, a, "zz-h-a1", now.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	res, err := repo.Link(ctx, "zz-h-a1", "zz-chat-a", "An", now)
	if err != nil || res.Outcome != domain.ZaloLinkedNow || res.AccountName == "" {
		t.Fatalf("first link: %+v, %v", res, err)
	}
	if res, _ = repo.Link(ctx, "zz-h-a1", "zz-chat-a", "An", now); res.Outcome != domain.ZaloAlreadyLinked {
		t.Errorf("second delivery: %+v", res)
	}
	// someone else sending a used code gets nothing
	if res, _ = repo.Link(ctx, "zz-h-a1", "zz-chat-other", "X", now); res.Outcome != domain.ZaloNoMatch {
		t.Errorf("used code from another chat: %+v", res)
	}
	linked, name, err := repo.GetLink(ctx, a)
	if err != nil || !linked || name != "An" {
		t.Errorf("GetLink: %v %q %v", linked, name, err)
	}

	// an expired code links nothing
	if err := repo.ReplaceCode(ctx, b, "zz-h-b1", now.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if res, _ = repo.Link(ctx, "zz-h-b1", "zz-chat-b", "Bình", now); res.Outcome != domain.ZaloNoMatch {
		t.Errorf("expired: %+v", res)
	}
	// a chat that belongs to a, with a good code of b: refused, and a keeps it
	if err := repo.ReplaceCode(ctx, b, "zz-h-b2", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if res, _ = repo.Link(ctx, "zz-h-b2", "zz-chat-a", "Bình", now); res.Outcome != domain.ZaloChatTaken {
		t.Errorf("taken chat: %+v", res)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM zalo_recipients WHERE user_id = $1 AND chat_id = 'zz-chat-a'`, a); n != 1 {
		t.Error("a lost its chat")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM zalo_link_codes WHERE code_hash = 'zz-h-b2' AND used_at IS NOT NULL`); n != 0 {
		t.Error("a refused code was spent")
	}
	// a new code replaces the old ones
	if err := repo.ReplaceCode(ctx, b, "zz-h-b3", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM zalo_link_codes WHERE user_id = $1`, b); n != 1 {
		t.Errorf("%d codes for b, want 1", n)
	}
	// cancelling a code drops only the waiting code (#82): a keeps its link, b loses its code
	if err := repo.CancelCode(ctx, a); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM zalo_recipients WHERE user_id = $1`, a); n != 1 {
		t.Errorf("a has %d links after CancelCode, want 1", n)
	}
	if err := repo.CancelCode(ctx, b); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM zalo_link_codes WHERE user_id = $1`, b); n != 0 {
		t.Errorf("b still has %d codes after CancelCode", n)
	}
	// unlink removes the link and the waiting code
	if err := repo.Unlink(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := repo.Unlink(ctx, b); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, pool, `SELECT (SELECT count(*) FROM zalo_recipients WHERE user_id IN ($1,$2)) + (SELECT count(*) FROM zalo_link_codes WHERE user_id IN ($1,$2))`, a, b); n != 0 {
		t.Errorf("%d rows left after unlink", n)
	}
}

// Two chats sending the same code at the same moment: the row lock lets exactly one win.
func TestZaloTwoChatsSendingTheSameCodeLinkOnce(t *testing.T) {
	pool := zaloPool(t)
	ctx := context.Background()
	repo := NewPostgresZaloLinkRepository(pool)
	uid := mustSeedUserID(ctx, t, pool)
	if err := repo.ReplaceCode(ctx, uid, "zz-h-race", time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	const n = 8
	results := make(chan domain.ZaloLinkResult, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		go func() {
			<-start
			res, err := repo.Link(ctx, "zz-h-race", fmt.Sprintf("zz-race-chat-%d", i), "x", time.Now())
			if err != nil {
				t.Error(err)
			}
			results <- res
		}()
	}
	close(start)
	won := 0
	for i := 0; i < n; i++ {
		if (<-results).Outcome == domain.ZaloLinkedNow {
			won++
		}
	}
	if won != 1 {
		t.Errorf("%d chats linked with one code, want exactly 1", won)
	}
	if c := countRows(t, pool, `SELECT count(*) FROM zalo_recipients WHERE user_id = $1`, uid); c != 1 {
		t.Errorf("%d recipient rows, want 1", c)
	}
}

func TestZaloMovingToAnotherChatReportsTheOldOne(t *testing.T) {
	pool := zaloPool(t)
	ctx := context.Background()
	repo := NewPostgresZaloLinkRepository(pool)
	uid := mustSeedUserID(ctx, t, pool)
	now := time.Now()
	for i, chat := range []string{"zz-old-chat", "zz-new-chat"} {
		h := fmt.Sprintf("zz-h-move-%d", i)
		if err := repo.ReplaceCode(ctx, uid, h, now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		res, err := repo.Link(ctx, h, chat, "x", now)
		if err != nil || res.Outcome != domain.ZaloLinkedNow {
			t.Fatalf("%s: %+v, %v", chat, res, err)
		}
		if want := map[int]string{0: "", 1: "zz-old-chat"}[i]; res.ReplacedChatID != want {
			t.Errorf("%s: replaced %q, want %q", chat, res.ReplacedChatID, want)
		}
	}
}

func seedLinkedUser(t *testing.T, pool *pgxpool.Pool, role, status, chat string) string {
	t.Helper()
	ctx := context.Background()
	uid := mustSeedUserID(ctx, t, pool)
	if _, err := pool.Exec(ctx, `UPDATE users SET role = $2::auth_role, status = $3::auth_user_status WHERE id = $1`, uid, role, status); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO zalo_recipients (user_id, chat_id) VALUES ($1, $2)`, uid, chat); err != nil {
		t.Fatal(err)
	}
	return uid
}

func recipientsOf(t *testing.T, pool *pgxpool.Pool) map[string]bool {
	t.Helper()
	ids, err := NewPostgresZaloLinkRepository(pool).ZaloRecipients(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, id := range ids {
		got[id] = true
	}
	return got
}

func TestZaloRecipientsAreActiveAdminsAndSuperAdminsOnly(t *testing.T) {
	pool := zaloPool(t)
	seedLinkedUser(t, pool, "admin", "active", "zz-r-admin")
	seedLinkedUser(t, pool, "super_admin", "active", "zz-r-super")
	seedLinkedUser(t, pool, "user", "active", "zz-r-user")
	seedLinkedUser(t, pool, "member", "active", "zz-r-member")
	seedLinkedUser(t, pool, "admin", "disabled", "zz-r-disabled")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM zalo_recipients WHERE chat_id LIKE 'zz-r-%'`)
	})

	got := recipientsOf(t, pool)
	for _, want := range []string{"zz-r-admin", "zz-r-super"} {
		if !got[want] {
			t.Errorf("%s should receive alerts", want)
		}
	}
	for _, not := range []string{"zz-r-user", "zz-r-member", "zz-r-disabled"} {
		if got[not] {
			t.Errorf("%s should not receive alerts", not)
		}
	}
}

func TestZaloLeadRecipientsAreActiveStaff(t *testing.T) {
	pool := zaloPool(t)
	ctx := context.Background()
	seedLinkedUser(t, pool, "admin", "active", "zz-r-admin")
	seedLinkedUser(t, pool, "super_admin", "active", "zz-r-super")
	user := seedLinkedUser(t, pool, "user", "active", "zz-r-user")
	seedLinkedUser(t, pool, "member", "active", "zz-r-member")
	seedLinkedUser(t, pool, "user", "disabled", "zz-r-disabled")
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM zalo_recipients WHERE chat_id LIKE 'zz-r-%'`) })
	leads := func() map[string]bool {
		t.Helper()
		ids, err := NewPostgresZaloLinkRepository(pool).ZaloLeadRecipients(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, id := range ids {
			got[id] = true
		}
		return got
	}

	got := leads()
	for _, want := range []string{"zz-r-admin", "zz-r-super", "zz-r-user"} {
		if !got[want] {
			t.Errorf("%s should receive lead notices", want)
		}
	}
	for _, not := range []string{"zz-r-member", "zz-r-disabled"} {
		if got[not] {
			t.Errorf("%s should not receive lead notices", not)
		}
	}
	staff, err := NewPostgresZaloLinkRepository(pool).LeadStaff(ctx)
	if err != nil {
		t.Fatal(err)
	}
	admins := map[string]bool{}
	for _, s := range staff {
		if s.ChatID == "zz-r-member" || s.ChatID == "zz-r-disabled" {
			t.Errorf("%s is not lead staff", s.ChatID)
		}
		admins[s.ChatID] = s.Admin
	}
	if !admins["zz-r-admin"] || !admins["zz-r-super"] || admins["zz-r-user"] {
		t.Errorf("admin flag wrong: %v", admins)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET status = 'disabled' WHERE id = $1`, user); err != nil {
		t.Fatal(err)
	}
	if leads()["zz-r-user"] {
		t.Error("a disabled user still receives lead notices")
	}
}

func TestZaloDemotedOrDisabledAdminStopsReceivingAtTheNextSend(t *testing.T) {
	pool := zaloPool(t)
	ctx := context.Background()
	demoted := seedLinkedUser(t, pool, "admin", "active", "zz-r-demoted")
	disabled := seedLinkedUser(t, pool, "admin", "active", "zz-r-off")
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM zalo_recipients WHERE chat_id LIKE 'zz-r-%'`) })
	if got := recipientsOf(t, pool); !got["zz-r-demoted"] || !got["zz-r-off"] {
		t.Fatalf("both should receive first: %v", got)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET role = 'user' WHERE id = $1`, demoted); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET status = 'disabled' WHERE id = $1`, disabled); err != nil {
		t.Fatal(err)
	}
	if got := recipientsOf(t, pool); got["zz-r-demoted"] || got["zz-r-off"] {
		t.Errorf("a demoted or disabled admin still receives: %v", got)
	}
}

// An account disabled or moved to member after asking for a code must not be told "registered".
func TestZaloLinkRefusesAnAccountThatIsNotActiveStaff(t *testing.T) {
	pool := zaloPool(t)
	ctx := context.Background()
	repo := NewPostgresZaloLinkRepository(pool)
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM zalo_recipients WHERE chat_id LIKE 'zz-e-%'`) })
	cases := []struct{ name, role, status string }{{"disabled", "admin", "disabled"}, {"member", "member", "active"}}
	for _, c := range cases {
		uid := mustSeedUserID(ctx, t, pool)
		if _, err := pool.Exec(ctx, `UPDATE users SET role = $2::auth_role, status = $3::auth_user_status WHERE id = $1`, uid, c.role, c.status); err != nil {
			t.Fatal(err)
		}
		hash, chat := "zz-e-h-"+c.name, "zz-e-chat-"+c.name
		if err := repo.ReplaceCode(ctx, uid, hash, time.Now().Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		res, err := repo.Link(ctx, hash, chat, "x", time.Now())
		if err != nil || res.Outcome != domain.ZaloNoMatch {
			t.Errorf("%s: %+v, %v, want no match", c.name, res, err)
		}
		if n := countRows(t, pool, `SELECT count(*) FROM zalo_recipients WHERE user_id = $1`, uid); n != 0 {
			t.Errorf("%s: linked anyway", c.name)
		}
		if n := countRows(t, pool, `SELECT count(*) FROM zalo_link_codes WHERE code_hash = $1 AND used_at IS NOT NULL`, hash); n != 0 {
			t.Errorf("%s: the code was spent", c.name)
		}
	}
}

func TestZaloAUserCanLinkWithACode(t *testing.T) {
	pool := zaloPool(t)
	ctx := context.Background()
	repo := NewPostgresZaloLinkRepository(pool)
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM zalo_recipients WHERE chat_id = 'zz-u-chat'`) })
	uid := mustSeedUserID(ctx, t, pool)
	if _, err := pool.Exec(ctx, `UPDATE users SET role = 'user', status = 'active' WHERE id = $1`, uid); err != nil {
		t.Fatal(err)
	}
	if err := repo.ReplaceCode(ctx, uid, "zz-u-hash", time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	res, err := repo.Link(ctx, "zz-u-hash", "zz-u-chat", "x", time.Now())
	if err != nil || res.Outcome != domain.ZaloLinkedNow {
		t.Fatalf("%+v, %v, want linked", res, err)
	}
}

// #124: the alert mailboxes are the active admin/super_admin accounts, lowercased; user, member
// and disabled accounts are left out.
func TestAlertEmailsAreActiveAdminsOnly(t *testing.T) {
	ctx := context.Background()
	// Not zaloPool: this test only inserts and deletes its own rows (tagged zz-alert-...).
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo := NewPostgresZaloLinkRepository(pool)
	tag := fmt.Sprintf("%d", time.Now().UnixNano())
	seed := func(role, status string) string {
		email := fmt.Sprintf("ZZ-Alert-%s-%s-%s@Example.invalid", role, status, tag)
		if _, err := pool.Exec(ctx,
			`INSERT INTO users (username, email, password_hash, role, status) VALUES ($1, $2, 'h', $3::auth_role, $4::auth_user_status)`,
			"zz_alert_"+role+"_"+status+"_"+tag, email, role, status); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM users WHERE email = $1`, email) })
		return strings.ToLower(email)
	}
	admin, super := seed("admin", "active"), seed("super_admin", "active")
	user, member, off := seed("user", "active"), seed("member", "active"), seed("admin", "disabled")

	got, err := repo.AlertEmails(ctx)
	if err != nil {
		t.Fatal(err)
	}
	in := func(e string) bool { return slices.Contains(got, e) }
	if !in(admin) || !in(super) {
		t.Errorf("active admin and super_admin must be mailed, got %v", got)
	}
	if in(user) || in(member) || in(off) {
		t.Errorf("user, member and disabled accounts must not be mailed, got %v", got)
	}
}

func TestZaloIdentityGivesTheMailboxAndTheLinkedChat(t *testing.T) {
	pool := zaloPool(t)
	ctx := context.Background()
	repo := NewPostgresZaloLinkRepository(pool)
	uid := mustSeedUserID(ctx, t, pool)
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, uid) })

	email, chat, err := repo.Identity(ctx, uid)
	if err != nil || email == "" || chat != "" {
		t.Fatalf("unlinked: email=%q chat=%q err=%v", email, chat, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO zalo_recipients (user_id, chat_id, display_name) VALUES ($1, 'zz-chat-id-1', 'An')`, uid); err != nil {
		t.Fatal(err)
	}
	if _, chat, err = repo.Identity(ctx, uid); err != nil || chat != "zz-chat-id-1" {
		t.Fatalf("linked: chat=%q err=%v", chat, err)
	}
}
