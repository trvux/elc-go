//go:build integration

package infrastructure

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/u-huey/elc-go/internal/redirect/domain"
)

// The English aliases AI agents probe. live.py used to add them to nginx; now they are rows.
var agentAliases = []struct{ from, to string }{
	{"/about", "/gioi-thieu-ve-dien-may-elc"},
	{"/contact", "/thong-tin"},
	{"/privacy", "/chinh-sach-thu-thap-va-xu-ly-du-lieu-ca-nhan"},
}

// aliasPool refuses to run unless the database is named *_test AND ALIAS_TEST_DESTRUCTIVE=1 is set:
// these tests delete and rename pages, so a restored copy of production that happens to end in
// _test must not be enough.
func aliasPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	if os.Getenv("ALIAS_TEST_DESTRUCTIVE") != "1" {
		t.Skip("set ALIAS_TEST_DESTRUCTIVE=1 (and use a throwaway *_test database): this test deletes and renames pages")
	}
	pool := routingPool(t)
	var name string
	if err := pool.QueryRow(context.Background(), `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(name, "_test") {
		t.Skipf("database %q is not a *_test database; create one and run the migrations there", name)
	}
	return pool
}

func TestAgentAliasesAreRedirectRowsAndLedgerRows(t *testing.T) {
	pool := aliasPool(t)
	ctx := context.Background()
	rows, err := NewPostgresRepository(pool).RoutingRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range agentAliases {
		var to string
		var active bool
		if err := pool.QueryRow(ctx, `SELECT to_path, is_active FROM redirects WHERE from_path = $1`, a.from).Scan(&to, &active); err != nil {
			t.Fatalf("%s is not in redirects: %v", a.from, err)
		}
		if to != a.to || !active {
			t.Errorf("%s: redirects says %q active=%v, want %q active", a.from, to, active, a.to)
		}
		var status, target string
		if err := pool.QueryRow(ctx, `SELECT status, COALESCE(target, '') FROM urls WHERE path = $1`, a.from).Scan(&status, &target); err != nil {
			t.Fatalf("%s is not in urls: %v", a.from, err)
		}
		if status != "redirect" || target != a.to {
			t.Errorf("%s: urls says %s -> %q, want redirect -> %q", a.from, status, target, a.to)
		}
		// This is what the web app gets from the stream, so it is what the router will answer.
		if want := (domain.RouteRow{Path: a.from, Status: domain.StatusRedirect, Target: a.to}); !slices.Contains(rows, want) {
			t.Errorf("%v is missing from the routing rows", want)
		}
	}
}

// Renaming the page an alias points at must move the alias, as it moves every other redirect.
func TestAgentAliasesFollowTheTargetsSlug(t *testing.T) {
	pool := aliasPool(t)
	ctx := context.Background()
	const oldSlug, newSlug = "gioi-thieu-ve-dien-may-elc", "gioi-thieu-moi-zz"
	t.Cleanup(func() {
		exec(t, pool, `DELETE FROM pages WHERE slug IN ($1, $2)`, oldSlug, newSlug)
		exec(t, pool, `DELETE FROM redirects WHERE from_path = '/'||$1 AND source = 'auto'`, oldSlug)
		exec(t, pool, `UPDATE redirects SET to_path = '/'||$1 WHERE from_path = '/about'`, oldSlug)
		exec(t, pool, `DELETE FROM urls WHERE path IN ('/'||$1, '/'||$2)`, oldSlug, newSlug)
		exec(t, pool, `SELECT elc_url_refresh('/about')`)
	})
	exec(t, pool, `INSERT INTO pages (title, slug, is_published) VALUES ('Giới thiệu', $1, true)`, oldSlug)
	exec(t, pool, `UPDATE pages SET slug = $2 WHERE slug = $1`, oldSlug, newSlug)

	var to, target string
	if err := pool.QueryRow(ctx, `SELECT to_path FROM redirects WHERE from_path = '/about'`).Scan(&to); err != nil {
		t.Fatal(err)
	}
	if to != "/"+newSlug {
		t.Errorf("/about still points at %q after the page was renamed, want %q", to, "/"+newSlug)
	}
	if err := pool.QueryRow(ctx, `SELECT COALESCE(target, '') FROM urls WHERE path = '/about'`).Scan(&target); err != nil {
		t.Fatal(err)
	}
	if target != "/"+newSlug {
		t.Errorf("the ledger says /about -> %q, want %q", target, "/"+newSlug)
	}
}

// runMigration runs one of the migration files against the test database, as migrate would.
func runMigration(t *testing.T, pool *pgxpool.Pool, name string) {
	t.Helper()
	sql, err := os.ReadFile(filepath.Join("..", "migrations", name))
	if err != nil {
		t.Fatal(err)
	}
	exec(t, pool, string(sql))
}

func countRows(t *testing.T, pool *pgxpool.Pool, table, column string) int {
	t.Helper()
	var n int
	err := pool.QueryRow(context.Background(), `SELECT count(*) FROM `+table+` WHERE `+column+` IN ('/about', '/contact', '/privacy')`).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// A published page with the alias's own path is never hidden by the alias, as live.py did.
func TestAgentAliasesMigrationLeavesAPublishedPageAlone(t *testing.T) {
	pool := aliasPool(t)
	t.Cleanup(func() {
		exec(t, pool, `DELETE FROM pages WHERE slug = 'about'`)
		exec(t, pool, `DELETE FROM urls WHERE path = '/about'`)
		runMigration(t, pool, "000007_agent_aliases.up.sql")
	})
	runMigration(t, pool, "000007_agent_aliases.down.sql")
	exec(t, pool, `INSERT INTO pages (title, slug, is_published) VALUES ('About us', 'about', true)`)
	runMigration(t, pool, "000007_agent_aliases.up.sql")

	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM redirects WHERE from_path = '/about'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("the alias hides a published page at /about")
	}
	if got := countRows(t, pool, "redirects", "from_path"); got != 2 {
		t.Errorf("%d alias rows, want the other two", got)
	}
}

func TestAgentAliasesMigrationRunsTwiceAndRollsBackClean(t *testing.T) {
	pool := aliasPool(t)
	t.Cleanup(func() { runMigration(t, pool, "000007_agent_aliases.up.sql") })

	runMigration(t, pool, "000007_agent_aliases.up.sql") // a second run changes nothing
	if got := countRows(t, pool, "redirects", "from_path"); got != 3 {
		t.Fatalf("%d alias rows after running twice, want 3", got)
	}
	runMigration(t, pool, "000007_agent_aliases.down.sql")
	if got := countRows(t, pool, "redirects", "from_path"); got != 0 {
		t.Errorf("%d alias rows left in redirects after the rollback", got)
	}
	if got := countRows(t, pool, "urls", "path"); got != 0 {
		t.Errorf("%d ledger rows left behind after the rollback (they would answer 410)", got)
	}
}
