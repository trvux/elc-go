package application

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/u-huey/elc-go/internal/platform/apperr"
	"github.com/u-huey/elc-go/internal/redirect/domain"
)

type fakeURLRepository struct {
	filter      domain.URLFilter
	path, note  string
	decideCalls int
}

func (r *fakeURLRepository) ListURLs(_ context.Context, f domain.URLFilter) (*domain.URLPage, error) {
	r.filter = f
	return &domain.URLPage{}, nil
}

func (r *fakeURLRepository) Decide(_ context.Context, path string, _ domain.Decision, note string) (*domain.URL, error) {
	r.path, r.note = path, note
	r.decideCalls++
	return &domain.URL{Path: path}, nil
}

func TestListURLs_Paging(t *testing.T) {
	repo := &fakeURLRepository{}
	for page, offset := range map[int]int{0: 0, 1: 0, 3: 2 * DefaultPageSize} {
		if _, err := ListURLs(context.Background(), repo, "", "", false, page); err != nil {
			t.Fatal(err)
		}
		if repo.filter.Limit != DefaultPageSize || repo.filter.Offset != offset {
			t.Errorf("page %d: limit=%d offset=%d", page, repo.filter.Limit, repo.filter.Offset)
		}
	}
}

func TestListURLs_RejectsUnknownStatus(t *testing.T) {
	if _, err := ListURLs(context.Background(), &fakeURLRepository{}, "bogus", "", false, 1); err == nil {
		t.Error("expected a validation error")
	}
}

// The ledger stores paths verbatim, so trimming or normalizing one could hit another row.
func TestDecideURL_KeepsPathVerbatimAndTrimsNote(t *testing.T) {
	for _, path := range []string{"/a ", "/t/", "//lead", "/q?x", "/p%41", "/sp ace"} {
		repo := &fakeURLRepository{}
		if _, err := DecideURL(context.Background(), repo, path, domain.DecisionGone, "  x  "); err != nil {
			t.Errorf("%q: %v", path, err)
		}
		if repo.path != path || repo.note != "x" {
			t.Errorf("%q: got path=%q note=%q", path, repo.path, repo.note)
		}
	}
}

func TestURLs_RejectUnstorableText(t *testing.T) {
	ctx := context.Background()
	for _, bad := range []string{"/a\x00", "/a\xff"} {
		repo := &fakeURLRepository{}
		_, errSearch := ListURLs(ctx, repo, "", bad, false, 1)
		_, errPath := DecideURL(ctx, repo, bad, domain.DecisionGone, "")
		_, errNote := DecideURL(ctx, repo, "/a", domain.DecisionGone, bad)
		for _, err := range []error{errSearch, errPath, errNote} {
			var appErr *apperr.AppError
			if !errors.As(err, &appErr) {
				t.Errorf("%q: want a validation error, got %v", bad, err)
			}
		}
		if repo.decideCalls != 0 {
			t.Errorf("%q: reached the repository", bad)
		}
	}
}

func TestListURLs_HugePageDoesNotOverflow(t *testing.T) {
	repo := &fakeURLRepository{}
	if _, err := ListURLs(context.Background(), repo, "", "", false, math.MaxInt); err != nil {
		t.Fatal(err)
	}
	if repo.filter.Offset <= 0 {
		t.Errorf("offset=%d", repo.filter.Offset)
	}
}

func TestDecideURL_RejectsBadInput(t *testing.T) {
	repo := &fakeURLRepository{}
	_, errPath := DecideURL(context.Background(), repo, "no-slash", domain.DecisionGone, "")
	_, errDecision := DecideURL(context.Background(), repo, "/a", "delete", "")
	if errPath == nil || errDecision == nil || repo.decideCalls != 0 {
		t.Errorf("path=%v decision=%v calls=%d", errPath, errDecision, repo.decideCalls)
	}
}
