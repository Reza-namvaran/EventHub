package outbound

import (
	"context"

	"github.com/google/uuid"

	"payment-service/internal/domain/entities"
)

// PaymentRepository is the outbound port implemented by adapters/outbound/postgres.
type PaymentRepository interface {
	// Create is idempotent on IdempotencyKey; a second live payment for the same reservation is refused.
	Create(ctx context.Context, p entities.NewPayment) (entities.Payment, error)
	AttachCheckout(ctx context.Context, id uuid.UUID, providerRef, checkoutURL string) (entities.Payment, error)
	// RecordWebhook stores the raw callback first; isNew is false for a replay.
	RecordWebhook(ctx context.Context, w entities.Webhook) (id uuid.UUID, isNew bool, err error)
	MarkWebhookProcessed(ctx context.Context, id uuid.UUID, status string, errMsg *string) error
	// MarkSucceeded must only be called after server-side verification with the gateway.
	MarkSucceeded(ctx context.Context, id uuid.UUID, source entities.Source, providerEventID *string) (entities.Payment, error)
	MarkFailed(ctx context.Context, id uuid.UUID, code, message string, source entities.Source) (entities.Payment, error)
	RequestRefund(ctx context.Context, paymentID uuid.UUID, amount int64, reason string, requestedBy uuid.UUID, idempotencyKey string) (entities.Refund, error)
	CompleteRefund(ctx context.Context, refundID uuid.UUID, providerRef string) error
	GetByID(ctx context.Context, id uuid.UUID) (entities.Payment, error)
	ListForEvent(ctx context.Context, orgID, eventID uuid.UUID, limit int) ([]entities.Payment, error)
	Balances(ctx context.Context, orgID uuid.UUID) ([]entities.AccountBalance, error)
	// ExpireStale marks abandoned checkouts expired (after a reconciliation check with the gateway).
	ExpireStale(ctx context.Context, batch int) (int, error)
}
