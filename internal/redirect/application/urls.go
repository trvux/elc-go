package application

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/u-huey/elc-go/internal/platform/apperr"
	"github.com/u-huey/elc-go/internal/redirect/domain"
)

// maxURLPage is far past any real ledger and keeps the offset from overflowing.
const maxURLPage = 1_000_000

// storable reports whether Postgres accepts s as text.
func storable(s string) bool { return utf8.ValidString(s) && !strings.ContainsRune(s, 0) }

func invalidText(field string) error {
	return apperr.NewValidationError("validation failed", map[string][]string{field: {"chứa ký tự không hợp lệ"}})
}

// ListURLs returns one page (1-based) of the URL ledger.
func ListURLs(ctx context.Context, repo domain.URLRepository, status, search string, noindex bool, page int) (*domain.URLPage, error) {
	s := domain.URLStatus(status)
	if s != "" && !s.IsValid() {
		return nil, apperr.NewValidationError("validation failed", map[string][]string{"status": {"trạng thái không hợp lệ"}})
	}
	if !storable(search) {
		return nil, invalidText("q")
	}
	page = min(max(page, 1), maxURLPage)
	return repo.ListURLs(ctx, domain.URLFilter{
		Status: s, Search: strings.TrimSpace(search), Noindex: noindex,
		Limit: DefaultPageSize, Offset: (page - 1) * DefaultPageSize,
	})
}

// NoindexReason takes the path exactly as the ledger stores it.
func NoindexReason(ctx context.Context, repo domain.SitemapRepository, path string) (domain.NoindexReason, error) {
	if !strings.HasPrefix(path, "/") || !storable(path) {
		return "", apperr.NewValidationError("validation failed", map[string][]string{"path": {"đường dẫn không hợp lệ"}})
	}
	return repo.NoindexReason(ctx, path)
}

// DecideURL takes the path exactly as the ledger stores it.
func DecideURL(ctx context.Context, repo domain.URLRepository, path string, d domain.Decision, note string) (*domain.URL, error) {
	if !strings.HasPrefix(path, "/") || !storable(path) {
		return nil, apperr.NewValidationError("validation failed", map[string][]string{"path": {"đường dẫn không hợp lệ"}})
	}
	if !storable(note) {
		return nil, invalidText("note")
	}
	if !d.IsValid() {
		return nil, apperr.NewValidationError("validation failed", map[string][]string{"decision": {"phải là gone hoặc undo"}})
	}
	return repo.Decide(ctx, path, d, strings.TrimSpace(note))
}
