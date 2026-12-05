package application

import (
	"context"
	"strings"

	"github.com/trvux/elc-go/internal/platform/apperr"
	"github.com/trvux/elc-go/internal/redirect/domain"
)

// ListURLs returns one page (1-based) of the URL ledger.
func ListURLs(ctx context.Context, repo domain.URLRepository, status, search string, page int) (*domain.URLPage, error) {
	s := domain.URLStatus(status)
	if s != "" && !s.IsValid() {
		return nil, apperr.NewValidationError("validation failed", map[string][]string{"status": {"trạng thái không hợp lệ"}})
	}
	page = max(page, 1)
	return repo.ListURLs(ctx, domain.URLFilter{
		Status: s, Search: strings.TrimSpace(search),
		Limit: DefaultPageSize, Offset: (page - 1) * DefaultPageSize,
	})
}

func DecideURL(ctx context.Context, repo domain.URLRepository, path string, d domain.Decision, note string) (*domain.URL, error) {
	p, err := domain.NormalizePath(path)
	if err != nil {
		return nil, err
	}
	if !d.IsValid() {
		return nil, apperr.NewValidationError("validation failed", map[string][]string{"decision": {"phải là gone hoặc undo"}})
	}
	return repo.Decide(ctx, p, d, strings.TrimSpace(note))
}
