package application

import (
	"context"
	"testing"

	"github.com/u-huey/elc-go/internal/contentvar/domain"
	productdomain "github.com/u-huey/elc-go/internal/product/domain"
)

type captureRepo struct {
	productdomain.ProductRepository
	filter productdomain.ProductFilter
}

func (c *captureRepo) Count(_ context.Context, f productdomain.ProductFilter) (int, error) {
	c.filter = f
	return 0, nil
}

// These numbers render on public pages, so they must count only published
// products — a draft must not move a visitor-visible count.
func TestResolveCountsOnlyPublishedProducts(t *testing.T) {
	repo := &captureRepo{}
	r := NewResolver(repo, nil, nil, nil)
	_, err := r.Resolve(context.Background(), []domain.VariableRequest{{
		ID: "n", Metric: domain.MetricCount, Filter: domain.VariableFilter{CategorySlug: "may-lanh"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if repo.filter.Status == nil || *repo.filter.Status != productdomain.ProductStatusPublished {
		t.Errorf("filter must be pinned to published, got %+v", repo.filter.Status)
	}
}
