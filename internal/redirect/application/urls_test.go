package application

import (
	"context"
	"testing"

	"github.com/trvux/elc-go/internal/redirect/domain"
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
		if _, err := ListURLs(context.Background(), repo, "", "", page); err != nil {
			t.Fatal(err)
		}
		if repo.filter.Limit != DefaultPageSize || repo.filter.Offset != offset {
			t.Errorf("page %d: limit=%d offset=%d", page, repo.filter.Limit, repo.filter.Offset)
		}
	}
}

func TestListURLs_RejectsUnknownStatus(t *testing.T) {
	if _, err := ListURLs(context.Background(), &fakeURLRepository{}, "bogus", "", 1); err == nil {
		t.Error("expected a validation error")
	}
}

func TestDecideURL_NormalizesPathAndNote(t *testing.T) {
	repo := &fakeURLRepository{}
	if _, err := DecideURL(context.Background(), repo, "https://dienmayelc.com.vn/a/", domain.DecisionGone, "  x  "); err != nil {
		t.Fatal(err)
	}
	if repo.path != "/a" || repo.note != "x" {
		t.Errorf("got path=%q note=%q", repo.path, repo.note)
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
