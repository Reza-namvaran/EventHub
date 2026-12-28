package outbound

import (
	"context"

	"github.com/google/uuid"

	"event-service/internal/domain/entities"
)

// EventRepository is the outbound port implemented by adapters/outbound/postgres.
type EventRepository interface {
	CreateVenue(ctx context.Context, v entities.Venue) (entities.Venue, error)
	ListCategories(ctx context.Context) ([]entities.Category, error)

	CreateDraft(ctx context.Context, orgID, createdBy uuid.UUID, d entities.Draft) (entities.Event, error)
	UpdateDraft(ctx context.Context, orgID, id uuid.UUID, expectedVersion int, by uuid.UUID, d entities.Draft) (entities.Event, error)
	Publish(ctx context.Context, orgID, id, by uuid.UUID) (entities.Event, error)
	Unpublish(ctx context.Context, orgID, id, by uuid.UUID, reason string) (entities.Event, error)
	Cancel(ctx context.Context, orgID, id, by uuid.UUID, reason string) (entities.Event, error)

	GetForOrganizer(ctx context.Context, orgID, id uuid.UUID) (entities.Event, error)
	GetPublicBySlug(ctx context.Context, orgID uuid.UUID, slug string) (entities.Event, error)
	ListByOrganization(ctx context.Context, orgID uuid.UUID, status *entities.Status, limit int) ([]entities.Event, error)

	Search(ctx context.Context, f entities.SearchFilter) ([]entities.Card, error)
	// Suggest returns at most 3 titles for the search box as the user types.
	Suggest(ctx context.Context, prefix string) ([]entities.Suggestion, error)
	// SetPriceFrom is driven by ticketing events so the price filter works.
	SetPriceFrom(ctx context.Context, eventID uuid.UUID, minPriceMinor *int64, currency *string) error
}
