package presentation

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/u-huey/elc-go/internal/review/domain"
)

type memRepo struct{ domain.ReviewRepository }

func (memRepo) Create(_ context.Context, r *domain.Review) (*domain.Review, error) { return r, nil }

type spyNotifier struct {
	got   chan *domain.Review
	block chan struct{} // when set, Notify hangs until closed (a slow chat)
	panic bool
}

func (s *spyNotifier) Notify(_ context.Context, r *domain.Review) {
	if s.block != nil {
		<-s.block
	}
	s.got <- r
	if s.panic {
		panic("chat exploded")
	}
}

func post(t *testing.T, h *ReviewHandler) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	r.Post("/reviews/{entityType}/{entityID}/", h.Create)
	body := `{"rating":5,"comment":"Rất tốt","reviewer_name":"An"}`
	req := httptest.NewRequest(http.MethodPost, "/reviews/product/11111111-1111-1111-1111-111111111111/", strings.NewReader(body))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// #56: telling staff happens after the review is saved and never decides the answer.
func TestCreateAnswers201AndTellsStaffInTheBackground(t *testing.T) {
	spy := &spyNotifier{got: make(chan *domain.Review, 1)}
	rec := post(t, NewReviewHandler(memRepo{}).WithNotifier(spy))
	if rec.Code != http.StatusCreated {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	select {
	case r := <-spy.got:
		if r.ReviewerName() != "An" || r.Rating() != 5 {
			t.Errorf("notified about the wrong review: %+v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("staff were not told")
	}
}

func TestACreateIsNotHeldUpByASlowChat(t *testing.T) {
	spy := &spyNotifier{got: make(chan *domain.Review, 1), block: make(chan struct{})}
	defer close(spy.block)
	done := make(chan int, 1)
	go func() { done <- post(t, NewReviewHandler(memRepo{}).WithNotifier(spy)).Code }()
	select {
	case code := <-done:
		if code != http.StatusCreated {
			t.Fatalf("got %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the answer waited for the chat")
	}
}

func TestWithoutANotifierCreateStillWorks(t *testing.T) {
	if rec := post(t, NewReviewHandler(memRepo{})); rec.Code != http.StatusCreated {
		t.Fatalf("got %d", rec.Code)
	}
}
