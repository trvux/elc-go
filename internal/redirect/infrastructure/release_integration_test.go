//go:build integration

package infrastructure

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/u-huey/elc-go/internal/redirect/application"
	"github.com/u-huey/elc-go/internal/redirect/domain"
)

// Routing 1.7 (elc-temp#70): hand edits go to a draft, a publish is a version,
// a version can be restored, slug-change redirects stay immediate.
// These tests commit and empty the shared draft: *_test database only, and one
// package at a time (go test -p 1), since presentation tests use the same draft.

const r17 = "/zz-r17"

func releasePool(t *testing.T) (*pgxpool.Pool, *PostgresRepository, string) {
	t.Helper()
	pool := routingPool(t)
	var name string
	if err := pool.QueryRow(context.Background(), `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(name, "_test") {
		t.Skipf("database %q is not a *_test database", name)
	}
	var actor string
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO users (email, password_hash, name) VALUES ('zz-r17@example.test', 'x', 'Người Thử')
		 ON CONFLICT (email) DO UPDATE SET name = EXCLUDED.name RETURNING id::text`).Scan(&actor); err != nil {
		t.Fatal(err)
	}
	clean := func() {
		exec(t, pool, `DELETE FROM redirect_drafts`)
		exec(t, pool, `DELETE FROM redirects WHERE from_path LIKE $1`, r17+"%")
		exec(t, pool, `DELETE FROM urls WHERE path LIKE $1`, r17+"%")
		exec(t, pool, `DELETE FROM redirect_history WHERE from_path LIKE $1`, r17+"%")
		exec(t, pool, `DELETE FROM redirect_versions v WHERE NOT EXISTS (SELECT 1 FROM redirect_history h WHERE h.version_id = v.id)`)
	}
	clean()
	t.Cleanup(clean)
	return pool, NewPostgresRepository(pool), actor
}

func urlState(t *testing.T, pool *pgxpool.Pool, path string) string {
	t.Helper()
	var s string
	err := pool.QueryRow(context.Background(),
		`SELECT COALESCE((SELECT status || ' ' || COALESCE(target, '') FROM urls WHERE path = $1), 'none')`, path).Scan(&s)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func countOf(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func draftCreate(t *testing.T, repo *PostgresRepository, actor, from, to string) {
	t.Helper()
	if _, err := application.DraftCreate(context.Background(), repo, actor,
		domain.CreateRedirectInput{FromPath: from, ToPath: to}); err != nil {
		t.Fatalf("draft %s -> %s: %v", from, to, err)
	}
}

func publish(t *testing.T, repo *PostgresRepository, actor string) *domain.Release {
	t.Helper()
	rel, err := application.PublishDraft(context.Background(), repo, actor, "", true)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	return rel
}

// AC1: a hand edit goes to the draft, preview changes nothing, publish makes it live.
func TestHandEditIsDraftUntilPublished(t *testing.T) {
	pool, repo, actor := releasePool(t)
	ctx := context.Background()
	a, b := r17+"/a", r17+"/b"
	versionsBefore := countOf(t, pool, `SELECT COALESCE(max(id), 0) FROM redirect_versions`)

	draftCreate(t, repo, actor, a, b)
	if got := urlState(t, pool, a); got != "none" {
		t.Fatalf("draft changed urls: %s", got)
	}

	preview, err := application.PublishDraft(ctx, repo, actor, "", false)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if len(preview.Changes) != 1 || preview.Changes[0].FromPath != a || preview.Changes[0].Before != nil ||
		preview.Changes[0].After == nil || preview.Changes[0].After.ToPath != b {
		t.Fatalf("preview changes = %+v", preview.Changes)
	}
	if got := urlState(t, pool, a); got != "none" {
		t.Fatalf("preview changed urls: %s", got)
	}
	if n := countOf(t, pool, `SELECT count(*) FROM redirect_drafts`); n != 1 {
		t.Fatalf("preview dropped the draft: %d rows", n)
	}
	if n := countOf(t, pool, `SELECT COALESCE(max(id), 0) FROM redirect_versions`); n != versionsBefore {
		t.Fatalf("preview left a version: %d, had %d", n, versionsBefore)
	}

	rel := publish(t, repo, actor)
	if got := urlState(t, pool, a); got != "redirect "+b {
		t.Fatalf("after publish urls = %s", got)
	}
	if n := countOf(t, pool, `SELECT count(*) FROM redirect_drafts`); n != 0 {
		t.Fatalf("publish kept %d draft rows", n)
	}
	if rel.Version == nil || rel.Version.PublishedBy != actor || rel.Version.ID != int64(versionsBefore+1) {
		t.Fatalf("version = %+v, want number %d by %s", rel.Version, versionsBefore+1, actor)
	}
}

// AC4: history says who changed what and when, with the person's name.
func TestHistoryNamesWhoChangedWhat(t *testing.T) {
	_, repo, actor := releasePool(t)
	a := r17 + "/who"
	draftCreate(t, repo, actor, a, "/")
	rel := publish(t, repo, actor)

	hist, err := application.History(context.Background(), repo, domain.HistoryFilter{FromPath: a})
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 1 {
		t.Fatalf("history = %+v", hist)
	}
	h := hist[0]
	if h.Actor != actor || h.ActorName != "Người Thử" || h.VersionID == nil || *h.VersionID != rel.Version.ID ||
		h.Before != nil || h.After == nil || h.After.ToPath != "/" || h.ChangedAt.IsZero() {
		t.Fatalf("history row = %+v", h)
	}
}

// A publish is all or nothing: two drafts that loop together publish nothing.
func TestPublishIsAllOrNothing(t *testing.T) {
	pool, repo, actor := releasePool(t)
	a, b := r17+"/loop-a", r17+"/loop-b"
	draftCreate(t, repo, actor, a, b)
	draftCreate(t, repo, actor, b, a)

	if _, err := application.PublishDraft(context.Background(), repo, actor, "", true); err == nil {
		t.Fatal("publish of a loop succeeded")
	}
	if n := countOf(t, pool, `SELECT count(*) FROM redirects WHERE from_path LIKE $1`, r17+"%"); n != 0 {
		t.Fatalf("failed publish left %d redirects", n)
	}
	if n := countOf(t, pool, `SELECT count(*) FROM redirect_drafts`); n != 2 {
		t.Fatalf("failed publish lost the draft: %d rows", n)
	}
}

// Edits and deletes of a published redirect are drafts too.
func TestUpdateAndDeleteAreDrafts(t *testing.T) {
	pool, repo, actor := releasePool(t)
	ctx := context.Background()
	a := r17 + "/edit"
	draftCreate(t, repo, actor, a, "/")
	publish(t, repo, actor)
	r, err := repo.GetByFrom(ctx, a)
	if err != nil || r == nil {
		t.Fatalf("published row: %v %v", r, err)
	}

	to := r17 + "/elsewhere"
	if _, err := application.DraftUpdate(ctx, repo, actor, domain.UpdateRedirectInput{ID: r.ID(), ToPath: &to}); err != nil {
		t.Fatal(err)
	}
	if got := urlState(t, pool, a); got != "redirect /" {
		t.Fatalf("update draft changed urls: %s", got)
	}
	publish(t, repo, actor)
	if got := urlState(t, pool, a); got != "redirect "+to {
		t.Fatalf("after update publish urls = %s", got)
	}

	if _, err := application.DraftDelete(ctx, repo, actor, r.ID()); err != nil {
		t.Fatal(err)
	}
	if got := urlState(t, pool, a); got != "redirect "+to {
		t.Fatalf("delete draft changed urls: %s", got)
	}
	publish(t, repo, actor)
	if got := urlState(t, pool, a); strings.HasPrefix(got, "redirect") {
		t.Fatalf("after delete publish urls = %s", got)
	}
}

// AC2: restoring version N puts back what later versions changed by hand,
// through the draft, and leaves alone redirects nobody edited since.
func TestRestorePreviousVersion(t *testing.T) {
	pool, repo, actor := releasePool(t)
	ctx := context.Background()
	a, b, c, e, auto := r17+"/a", r17+"/b", r17+"/c", r17+"/e", r17+"/auto"

	draftCreate(t, repo, actor, a, b)
	v1 := publish(t, repo, actor).Version.ID

	edit := c
	r, _ := repo.GetByFrom(ctx, a)
	if _, err := application.DraftUpdate(ctx, repo, actor, domain.UpdateRedirectInput{ID: r.ID(), ToPath: &edit}); err != nil {
		t.Fatal(err)
	}
	draftCreate(t, repo, actor, e, b)
	publish(t, repo, actor)
	// written outside any version (a slug change or SQL by hand): not ours to undo
	exec(t, pool, `INSERT INTO redirects (from_path, to_path, source) VALUES ($1, '/', 'auto')`, auto)

	plan, err := application.RestoreVersion(ctx, repo, actor, v1)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Drafts) != 2 {
		t.Fatalf("restore drafts = %+v", plan.Drafts)
	}
	if got := urlState(t, pool, a); got != "redirect "+c {
		t.Fatalf("restore went live before publish: %s", got)
	}

	rel := publish(t, repo, actor)
	if got := urlState(t, pool, a); got != "redirect "+b {
		t.Fatalf("a after restore = %s", got)
	}
	if got := urlState(t, pool, e); strings.HasPrefix(got, "redirect") {
		t.Fatalf("e (made after v1) after restore = %s", got)
	}
	if got := urlState(t, pool, auto); got != "redirect /" {
		t.Fatalf("auto redirect touched by restore: %s", got)
	}
	if rel.Version.RestoredFrom == nil || *rel.Version.RestoredFrom != v1 {
		t.Fatalf("restored version = %+v, want restored_from %d", rel.Version, v1)
	}
}

// Restoring over an unpublished draft would mix two intentions: refused.
func TestRestoreRefusesWithPendingDraft(t *testing.T) {
	_, repo, actor := releasePool(t)
	draftCreate(t, repo, actor, r17+"/x", "/")
	v := publish(t, repo, actor).Version.ID
	draftCreate(t, repo, actor, r17+"/y", "/")
	if _, err := application.RestoreVersion(context.Background(), repo, actor, v); err == nil {
		t.Fatal("restore over a pending draft succeeded")
	}
}

// AC3: a slug change redirects at once and is in the history as automatic.
// renameSlug renames a row of a temp content table that carries the real
// slug-change trigger, as an admin saving a new slug would.
func renameSlug(t *testing.T, pool *pgxpool.Pool, from, to string) {
	t.Helper()
	ctx := context.Background()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	for _, q := range []string{
		`CREATE TEMP TABLE zz_r17_slugs (id int PRIMARY KEY, slug text, deleted_at timestamptz)`,
		`CREATE TRIGGER trg_slug_redirect AFTER UPDATE OF slug ON zz_r17_slugs
			FOR EACH ROW WHEN (OLD.slug IS DISTINCT FROM NEW.slug) EXECUTE FUNCTION elc_record_slug_redirect('` + r17 + `/')`,
		`INSERT INTO zz_r17_slugs VALUES (1, '` + from + `', NULL)`,
		`UPDATE zz_r17_slugs SET slug = '` + to + `' WHERE id = 1`,
		`DROP TABLE zz_r17_slugs`,
	} {
		if _, err := conn.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
}

// AC3: a slug change redirects at once and is in the history as automatic.
func TestSlugChangeRedirectIsImmediate(t *testing.T) {
	pool, repo, _ := releasePool(t)
	ctx := context.Background()
	renameSlug(t, pool, "old", "new")

	if got := urlState(t, pool, r17+"/old"); got != "redirect "+r17+"/new" {
		t.Fatalf("slug change not immediate: %s", got)
	}
	hist, err := application.History(ctx, repo, domain.HistoryFilter{FromPath: r17 + "/old"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 1 || hist[0].Actor != domain.ActorSlugChange || hist[0].VersionID != nil {
		t.Fatalf("slug change history = %+v", hist)
	}
}

// A restore never removes or rewrites a redirect a slug change made after the
// version: the old URL would 404 or lose its new address. It is left as it is, with a warning.
func TestRestoreLeavesSlugRedirectAlone(t *testing.T) {
	pool, repo, actor := releasePool(t)
	ctx := context.Background()
	draftCreate(t, repo, actor, r17+"/x", "/")
	v1 := publish(t, repo, actor).Version.ID

	renameSlug(t, pool, "old", "new")
	r, _ := repo.GetByFrom(ctx, r17+"/old")
	note := "sửa tay sau đổi slug"
	if _, err := application.DraftUpdate(ctx, repo, actor, domain.UpdateRedirectInput{ID: r.ID(), Note: &note}); err != nil {
		t.Fatal(err)
	}
	publish(t, repo, actor)

	plan, err := application.RestoreVersion(ctx, repo, actor, v1)
	if err == nil {
		for _, d := range plan.Drafts {
			if d.FromPath == r17+"/old" {
				t.Fatalf("restore drafted %+v over a slug redirect", d)
			}
		}
		if len(plan.Warnings) == 0 {
			t.Fatal("no warning for the slug redirect left alone")
		}
	}
	if got := urlState(t, pool, r17+"/old"); got != "redirect "+r17+"/new" {
		t.Fatalf("slug redirect after restore = %s", got)
	}
}

// A draft written while a publish runs is kept for the next publish, not dropped with the published ones.
func TestDraftWrittenDuringPublishIsKept(t *testing.T) {
	pool, repo, actor := releasePool(t)
	ctx := context.Background()
	draftCreate(t, repo, actor, r17+"/first", "/")

	done := make(chan error, 1)
	_, err := repo.InRelease(ctx, actor, "", true, func(tx domain.ReleaseRepository, v *domain.Version) error {
		go func() {
			_, err := application.DraftCreate(ctx, repo, actor, domain.CreateRedirectInput{FromPath: r17 + "/late", ToPath: "/"})
			done <- err
		}()
		time.Sleep(300 * time.Millisecond)
		return tx.DiscardDrafts(ctx, "")
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n := countOf(t, pool, `SELECT count(*) FROM redirect_drafts WHERE from_path = $1`, r17+"/late"); n != 1 {
		t.Fatal("the draft written during the publish was lost")
	}
}

// The response carries the time the draft was saved.
func TestDraftHasItsTime(t *testing.T) {
	_, repo, actor := releasePool(t)
	d, err := application.DraftCreate(context.Background(), repo, actor, domain.CreateRedirectInput{FromPath: r17 + "/t", ToPath: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if d.DraftedAt.IsZero() {
		t.Fatal("drafted_at is zero")
	}
}

// A slug change waits for a running publish, so a version's history boundary
// holds everything committed before it and nothing after.
func TestSlugChangeWaitsForPublish(t *testing.T) {
	pool, repo, actor := releasePool(t)
	ctx := context.Background()
	draftCreate(t, repo, actor, r17+"/during", "/")

	renamed := make(chan struct{})
	_, err := repo.InRelease(ctx, actor, "", true, func(tx domain.ReleaseRepository, v *domain.Version) error {
		go func() { renameSlug(t, pool, "w-old", "w-new"); close(renamed) }()
		select {
		case <-renamed:
			t.Error("slug change ran during the publish")
		case <-time.After(300 * time.Millisecond):
		}
		return tx.DiscardDrafts(ctx, "")
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-renamed:
	case <-time.After(2 * time.Second):
		t.Fatal("slug change still blocked after the publish")
	}
}
