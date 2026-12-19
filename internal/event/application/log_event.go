package application

import (
	"context"

	"github.com/u-huey/elc-go/internal/event/domain"
)

func LogEvent(ctx context.Context, repo domain.EventRepository, input domain.CreateEventInput) error {
	if input.Name == domain.EventSearch {
		event, keep, err := domain.NewSearchEvent(input.SearchTerm, input.ResultCount, input.PagePath, input.SessionID)
		if err != nil || !keep {
			return err
		}
		return repo.Create(ctx, event)
	}
	event, err := domain.NewEvent(input.Name, input.EntityType, input.EntityID, input.PagePath, input.SessionID)
	if err != nil {
		return err
	}
	return repo.Create(ctx, event)
}
