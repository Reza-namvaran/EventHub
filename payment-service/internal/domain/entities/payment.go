// Package payment is the domain and port of the Payment service.
// Card data never reaches EventHub: the attendee pays on the gateway's
// hosted page and only the gateway's references are stored.
package entities

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrNotRefundable     = errors.New("payment is not in a refundable state")
	ErrRefundTooLarge    = errors.New("refund exceeds the remaining paid amount")
	ErrIllegalTransition = errors.New("illegal payment status transition")
)

type Status string

const (
	StatusCreated           Status = "created"
	StatusPending           Status = "pending"
	StatusSucceeded         Status = "succeeded"
	StatusFailed            Status = "failed"
	StatusCancelled         Status = "cancelled"
	StatusExpired           Status = "expired"
	StatusPartiallyRefunded Status = "partially_refunded"
	StatusRefunded          Status = "refunded"
)

// Source records who moved the state machine (redirect vs webhook vs job).
type Source string

const (
	SourceAPI            Source = "api"
	SourceRedirect       Source = "redirect"
	SourceWebhook        Source = "webhook"
	SourceReconciliation Source = "reconciliation"
	SourceAdmin          Source = "admin"
)

type Payment struct {
	ID                  uuid.UUID
	ReservationID       uuid.UUID
	EventID             uuid.UUID
	OrganizationID      uuid.UUID
	UserID              uuid.UUID
	AmountMinor         int64
	RefundedMinor       int64
	Currency            string
	Status              Status
	Provider            string
	ProviderPaymentRef  *string
	ProviderCheckoutURL *string
	FailureCode         *string
	ExpiresAt           time.Time
	VerifiedAt          *time.Time
	SucceededAt         *time.Time
	CreatedAt           time.Time
	Version             int
}

type NewPayment struct {
	ReservationID  uuid.UUID
	EventID        uuid.UUID
	OrganizationID uuid.UUID
	UserID         uuid.UUID
	AmountMinor    int64
	Currency       string
	Provider       string
	IdempotencyKey string
	ExpiresAt      time.Time
}

type Refund struct {
	ID          uuid.UUID
	PaymentID   uuid.UUID
	AmountMinor int64
	Currency    string
	Reason      string
	Status      string
	CreatedAt   time.Time
}

type Webhook struct {
	Provider        string
	ProviderEventID string
	SignatureValid  bool
	Payload         json.RawMessage // already redacted by the gateway adapter
}

type AccountBalance struct {
	Kind           string
	OrganizationID *uuid.UUID
	Currency       string
	BalanceMinor   int64 // credits - debits
}
