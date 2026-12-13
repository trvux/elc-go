package application

import (
	"context"
	"strings"
	"sync"
	"unicode/utf8"

	"go.uber.org/zap"

	search "github.com/trvux/elc-go/internal/search/domain"
)

type Service struct {
	finders []search.Finder
	log     *zap.Logger
}

// New takes the finders in the order their results are returned. A nil log is fine.
func New(log *zap.Logger, finders ...search.Finder) *Service {
	if log == nil {
		log = zap.NewNop()
	}
	return &Service{finders: finders, log: log}
}

// Search runs every finder at once. A finder that fails is logged and left out,
// so one broken kind never hides the others. The result is never nil.
func (s *Service) Search(ctx context.Context, q string) []search.Hit {
	out := []search.Hit{}
	q = strings.TrimSpace(q)
	if utf8.RuneCountInString(q) < search.MinQueryRunes {
		return out
	}

	results := make([][]search.Hit, len(s.finders))
	var wg sync.WaitGroup
	for i, f := range s.finders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hits, err := f.Find(ctx, q, search.PerKind)
			if err != nil {
				s.log.Warn("public search: kind skipped", zap.String("kind", string(f.Kind())), zap.Error(err))
				return
			}
			if len(hits) > search.PerKind {
				hits = hits[:search.PerKind]
			}
			results[i] = hits
		}()
	}
	wg.Wait()

	for _, hits := range results {
		out = append(out, hits...)
	}
	return out
}
