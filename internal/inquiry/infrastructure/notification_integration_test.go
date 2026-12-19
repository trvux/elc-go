//go:build integration

package infrastructure

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/u-huey/elc-go/internal/inquiry/domain"
	"github.com/u-huey/elc-go/internal/platform/db"
)

func TestPostgresInquiryRepository_NotificationQueue(t *testing.T) {
	ctx := context.Background()
	pool, err := db.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatalf("failed to connect: %v", err)
	}
	defer pool.Close()
	repo := NewPostgresInquiryRepository(pool)

	create := func(channel domain.ContactChannel) string {
		in, err := domain.NewInquiry("Thử hàng chờ", "0900000000", nil, nil, nil, nil, nil, "", nil, nil, nil,
			channel, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		created, err := repo.Create(ctx, in)
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM inquiries WHERE id = $1`, created.ID()) })
		return created.ID()
	}
	form, click := create(domain.ChannelForm), create(domain.ChannelZalo)

	find := func(at time.Time, id string) *domain.Notification {
		due, err := repo.Due(ctx, at, 1000)
		if err != nil {
			t.Fatalf("Due: %v", err)
		}
		for _, n := range due {
			if n.InquiryID == id {
				return n
			}
		}
		return nil
	}
	now := time.Now().Add(time.Second)

	got := find(now, form)
	if got == nil || got.Name != "Thử hàng chờ" || got.Phone != "0900000000" || got.Attempts != 0 {
		t.Fatalf("form lead must be queued with its details, got %+v", got)
	}
	if find(now, click) != nil {
		t.Error("a contact click has no details and must not be queued")
	}

	got.Attempts, got.Delivered = 1, []string{"chat-a"}
	if err := repo.Retry(ctx, got, now.Add(time.Hour), "zalo down"); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if find(now, form) != nil {
		t.Error("not due before its next attempt")
	}
	again := find(now.Add(2*time.Hour), form)
	if again == nil || again.Attempts != 1 || !slices.Equal(again.Delivered, []string{"chat-a"}) {
		t.Fatalf("retry must keep attempts and delivered chats, got %+v", again)
	}
	if err := repo.Sent(ctx, again, now); err != nil {
		t.Fatalf("Sent: %v", err)
	}
	if find(now.Add(2*time.Hour), form) != nil {
		t.Error("sent leaves the queue")
	}
}
