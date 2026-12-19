//go:build integration

package infrastructure

import (
	"context"
	"slices"
	"testing"

	"github.com/u-huey/elc-go/internal/redirect/domain"
)

// The old URLs Googlebot still asked for while nginx answered 410 (migration 000008).
var legacySEORedirects = []struct{ from, to string }{
	{"/dich-vu/thu-mua-may-lanh-cu-gia-cao", "/dich-vu/thu-cu-doi-moi-cac-dong-may-lanh"},
	{"/san-pham/may-lanh-treo-tuong/lg/may-lanh-lg-inverter-25hp-1-pha-idh24m1", "/san-pham/may-lanh-lg-inverter-25hp-idh24m1"},
	{"/san-pham/may-lanh-treo-tuong/may-lanh-lg-inverter-2hp-1-pha-iec18m2", "/san-pham/may-lanh-lg-inverter-2hp-iec18m2"},
	{"/san-pham/may-lanh-am-tran/daikin", "/san-pham/daikin"},
	{"/hang_sx/daikin", "/san-pham/daikin"},
	{"/cau-lac-bo-bida-hoang-sao-tai-324-tan-ky-tan-quy", "/du-an/lap-dat-he-thong-dieu-hoa-khong-khi-cho-cau-lac-bo-bida-hoang-sao-quan-tan-phu"},
	{"/ve-sinh-may-lanh-chuyen-nghiep-tai-tp-hcm-ve-sinh-may-lanh-gia-tot", "/dich-vu/ve-sinh-bao-tri-cac-dong-may-lanh"},
	{"/chinh-sach-bao-hanh", "/chinh-sach-bao-hanh-san-pham"},
	{"/he-thong-cap-khi-tuoi/may-loc-khong-khi", "/san-pham/cap-khi-tuoi-thu-hoi-nhiet"},
	{"/the-river-thu-thiem-nghiem-thu-hoan-thanh", "/du-an/he-thong-loc-khong-khi-trung-tam-cao-cap-tai-the-river-thu-thiem"},
	{"/trung-tam-cai-nghien-xuan-hop", "/du-an/dien-may-elc-hoan-thanh-he-thong-loc-cap-khi-tuoi-thu-hoi-nhiet-menred-hagisu-cho-trung-tam-cai-nghien-xuan-hop-dong-nai"},
}

const (
	legacyUp   = "000008_legacy_seo_redirects.up.sql"
	legacyDown = "000008_legacy_seo_redirects.down.sql"
)

func legacyCount(t *testing.T, table, column string) int {
	t.Helper()
	paths := make([]string, len(legacySEORedirects))
	for i, r := range legacySEORedirects {
		paths[i] = r.from
	}
	var n int
	pool := aliasPool(t)
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM `+table+` WHERE `+column+` = ANY($1)`, paths).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestLegacySEORedirectsAreRedirectRowsAndLedgerRows(t *testing.T) {
	pool := aliasPool(t)
	ctx := context.Background()
	t.Cleanup(func() { runMigration(t, pool, legacyDown) })
	runMigration(t, pool, legacyUp)
	rows, err := NewPostgresRepository(pool).RoutingRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range legacySEORedirects {
		var to string
		var active bool
		if err := pool.QueryRow(ctx, `SELECT to_path, is_active FROM redirects WHERE from_path = $1`, r.from).Scan(&to, &active); err != nil {
			t.Fatalf("%s is not in redirects: %v", r.from, err)
		}
		if to != r.to || !active {
			t.Errorf("%s: redirects says %q active=%v, want %q active", r.from, to, active, r.to)
		}
		var status, target string
		if err := pool.QueryRow(ctx, `SELECT status, COALESCE(target, '') FROM urls WHERE path = $1`, r.from).Scan(&status, &target); err != nil {
			t.Fatalf("%s is not in urls: %v", r.from, err)
		}
		if status != "redirect" || target != r.to {
			t.Errorf("%s: urls says %s -> %q, want redirect -> %q", r.from, status, target, r.to)
		}
		if want := (domain.RouteRow{Path: r.from, Status: domain.StatusRedirect, Target: r.to}); !slices.Contains(rows, want) {
			t.Errorf("%v is missing from the routing rows", want)
		}
	}
}

// Renaming the page a redirect points at must move the redirect, as it moves every other one.
func TestLegacySEORedirectsFollowTheTargetsSlug(t *testing.T) {
	pool := aliasPool(t)
	ctx := context.Background()
	const oldSlug, newSlug = "chinh-sach-bao-hanh-san-pham", "chinh-sach-bao-hanh-moi-zz"
	t.Cleanup(func() {
		exec(t, pool, `DELETE FROM pages WHERE slug IN ($1, $2)`, oldSlug, newSlug)
		runMigration(t, pool, legacyDown)
		exec(t, pool, `DELETE FROM redirects WHERE from_path IN ('/'||$1, '/'||$2)`, oldSlug, newSlug)
		exec(t, pool, `DELETE FROM urls WHERE path IN ('/'||$1, '/'||$2)`, oldSlug, newSlug)
	})
	runMigration(t, pool, legacyUp)
	exec(t, pool, `INSERT INTO pages (title, slug, is_published) VALUES ('Chính sách bảo hành', $1, true)`, oldSlug)
	exec(t, pool, `UPDATE pages SET slug = $2 WHERE slug = $1`, oldSlug, newSlug)

	var to, target string
	if err := pool.QueryRow(ctx, `SELECT to_path FROM redirects WHERE from_path = '/chinh-sach-bao-hanh'`).Scan(&to); err != nil {
		t.Fatal(err)
	}
	if to != "/"+newSlug {
		t.Errorf("/chinh-sach-bao-hanh points at %q after the page was renamed, want %q", to, "/"+newSlug)
	}
	if err := pool.QueryRow(ctx, `SELECT COALESCE(target, '') FROM urls WHERE path = '/chinh-sach-bao-hanh'`).Scan(&target); err != nil {
		t.Fatal(err)
	}
	if target != "/"+newSlug {
		t.Errorf("the ledger says /chinh-sach-bao-hanh -> %q, want %q", target, "/"+newSlug)
	}
}

// A page with the old path of its own is never hidden by the redirect.
func TestLegacySEORedirectsLeaveAPublishedPageAlone(t *testing.T) {
	pool := aliasPool(t)
	t.Cleanup(func() {
		exec(t, pool, `DELETE FROM pages WHERE slug = 'chinh-sach-bao-hanh'`)
		runMigration(t, pool, legacyDown)
		exec(t, pool, `DELETE FROM urls WHERE path = '/chinh-sach-bao-hanh'`)
		runMigration(t, pool, legacyUp)
		runMigration(t, pool, legacyDown)
	})
	runMigration(t, pool, legacyDown)
	exec(t, pool, `INSERT INTO pages (title, slug, is_published) VALUES ('Chính sách bảo hành', 'chinh-sach-bao-hanh', true)`)
	runMigration(t, pool, legacyUp)

	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM redirects WHERE from_path = '/chinh-sach-bao-hanh'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("the redirect hides a published page")
	}
	if got := legacyCount(t, "redirects", "from_path"); got != len(legacySEORedirects)-1 {
		t.Errorf("%d redirect rows, want the other %d", got, len(legacySEORedirects)-1)
	}
}

func TestLegacySEORedirectsRunTwiceAndRollBackClean(t *testing.T) {
	pool := aliasPool(t)
	t.Cleanup(func() { runMigration(t, pool, legacyDown) })

	runMigration(t, pool, legacyUp)
	runMigration(t, pool, legacyUp) // a second run changes nothing
	if got := legacyCount(t, "redirects", "from_path"); got != len(legacySEORedirects) {
		t.Fatalf("%d redirect rows after running twice, want %d", got, len(legacySEORedirects))
	}
	runMigration(t, pool, legacyDown)
	if got := legacyCount(t, "redirects", "from_path"); got != 0 {
		t.Errorf("%d rows left in redirects after the rollback", got)
	}
	if got := legacyCount(t, "urls", "path"); got != 0 {
		t.Errorf("%d ledger rows left behind after the rollback (they would answer 410)", got)
	}
}

// The rows are written as 'manual' with the migration's note, which is what `down` looks for.
func TestLegacySEORedirectsAreWrittenAsManualWithTheMigrationNote(t *testing.T) {
	pool := aliasPool(t)
	t.Cleanup(func() { runMigration(t, pool, legacyDown) })
	runMigration(t, pool, legacyUp)
	var n int
	err := pool.QueryRow(context.Background(), `SELECT count(*) FROM redirects
		WHERE from_path = ANY($1) AND source = 'manual' AND note = 'legacy-seo-redirect 2026-12-07 (nguon: Googlebot 410)'`,
		legacyPaths()).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(legacySEORedirects) {
		t.Errorf("%d rows have source manual and the migration's note, want %d", n, len(legacySEORedirects))
	}
}

// A redirect an admin re-created by hand (another note) is not deleted by the rollback.
func TestLegacySEORedirectsRollbackKeepsAnAdminsRedirect(t *testing.T) {
	pool := aliasPool(t)
	ctx := context.Background()
	const from = "/hang_sx/daikin"
	t.Cleanup(func() {
		exec(t, pool, `DELETE FROM redirects WHERE from_path = $1`, from)
		exec(t, pool, `SELECT elc_url_refresh($1)`, from)
		runMigration(t, pool, legacyDown)
		exec(t, pool, `DELETE FROM urls WHERE path = $1`, from)
	})
	runMigration(t, pool, legacyUp)
	exec(t, pool, `UPDATE redirects SET note = 'admin tự sửa' WHERE from_path = $1`, from)
	runMigration(t, pool, legacyDown)

	var to string
	if err := pool.QueryRow(ctx, `SELECT to_path FROM redirects WHERE from_path = $1`, from).Scan(&to); err != nil {
		t.Fatalf("the rollback deleted the admin's redirect: %v", err)
	}
	if got := legacyCount(t, "redirects", "from_path"); got != 1 {
		t.Errorf("%d rows left after the rollback, want only the admin's", got)
	}
}

func legacyPaths() []string {
	paths := make([]string, len(legacySEORedirects))
	for i, r := range legacySEORedirects {
		paths[i] = r.from
	}
	return paths
}
