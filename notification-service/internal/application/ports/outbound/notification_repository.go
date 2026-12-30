package outbound

import (
	"context"

	"github.com/google/uuid"

	"notification-service/internal/domain/entities"
)

// NotificationRepository is the outbound port implemented by adapters/outbound/postgres.
type NotificationRepository interface {
	// Enqueue applies preferences and the suppression list; it returns
	// queued=false when the message was suppressed or opted out.
	Enqueue(ctx context.Context, messageID string, o entities.Outgoing) (queued bool, err error)
	ActiveTemplate(ctx context.Context, key string, ch entities.Channel, locale string) (entities.Template, error)
	// ClaimDue hands a batch to one sender worker (SKIP LOCKED).
	ClaimDue(ctx context.Context, batch int) ([]entities.Delivery, error)
	MarkSent(ctx context.Context, d entities.Delivery, provider, providerMessageID string) error
	MarkFailed(ctx context.Context, d entities.Delivery, errMsg string, permanent bool) error
	MarkBounced(ctx context.Context, provider, providerMessageID string, ch entities.Channel, recipientHash []byte, hard bool) error
	SetPreference(ctx context.Context, userID uuid.UUID, cat entities.Category, ch entities.Channel, enabled bool) error
	AddInboxItem(ctx context.Context, userID uuid.UUID, title, body string, linkPath *string) error
	ListInbox(ctx context.Context, userID uuid.UUID, unreadOnly bool, limit int) ([]entities.InboxItem, error)
	MarkInboxRead(ctx context.Context, userID uuid.UUID, ids []uuid.UUID) (int64, error)
}
