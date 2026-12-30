// Package ticketing is the domain and port of the Ticketing service:
// ticket types and inventory, reservations, registrations, tickets,
// check-in, organiser dashboard and exports.
package entities

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// Business errors returned by the adapter (mapped to HTTP 409 / 422).
var (
	ErrSoldOut             = errors.New("sold out")
	ErrSalesClosed         = errors.New("ticket sales are closed")
	ErrQuantityNotAllowed  = errors.New("quantity outside the allowed range for this ticket type")
	ErrPerUserLimit        = errors.New("per-user ticket limit reached")
	ErrAlreadyRegistered   = errors.New("already registered for this event")
	ErrCheckoutInProgress  = errors.New("another checkout for this event is still open")
	ErrHoldExpired         = errors.New("reservation hold expired")
	ErrMixedCurrencies     = errors.New("ticket types in one order must share a currency")
	ErrReservationNotFound = errors.New("reservation not found")
)

type TicketKind string

const (
	KindFree          TicketKind = "free"
	KindGeneral       TicketKind = "general"
	KindEarlyBird     TicketKind = "early_bird"
	KindVIP           TicketKind = "vip"
	KindGroup         TicketKind = "group"
	KindComplimentary TicketKind = "complimentary"
)

// EventSnapshot is the payload of event.event.* messages; Ticketing keeps it
// in event_projection so it never calls the Event service synchronously.
type EventSnapshot struct {
	EventID              uuid.UUID  `json:"event_id"`
	OrganizationID       uuid.UUID  `json:"organization_id"`
	Title                string     `json:"title"`
	Status               string     `json:"status"`
	Visibility           string     `json:"visibility"`
	StartsAt             time.Time  `json:"starts_at"`
	EndsAt               time.Time  `json:"ends_at"`
	TimeZone             string     `json:"time_zone"`
	RegistrationOpensAt  *time.Time `json:"registration_opens_at"`
	RegistrationClosesAt *time.Time `json:"registration_closes_at"`
	Capacity             int        `json:"capacity"`
	Version              int        `json:"version"`
}

type TicketType struct {
	ID               uuid.UUID
	EventID          uuid.UUID
	OrganizationID   uuid.UUID
	Name             string
	Description      *string
	Kind             TicketKind
	Status           string
	PriceMinor       int64
	Currency         string
	QuantityTotal    *int
	QuantityReserved int
	QuantitySold     int
	MinPerOrder      int16
	MaxPerOrder      int16
	MaxPerUser       *int16
	SalesStartAt     *time.Time
	SalesEndAt       *time.Time
	SortOrder        int
	Version          int
}

// Availability is what the public event page shows for each ticket type:
// the smaller of the type's own stock and the event's remaining capacity.
type Availability struct {
	TicketType TicketType
	Remaining  int
	OnSaleNow  bool
}

type NewTicketType struct {
	Name          string
	Description   *string
	Kind          TicketKind
	PriceMinor    int64
	Currency      string
	QuantityTotal *int
	MinPerOrder   int16
	MaxPerOrder   int16
	MaxPerUser    *int16
	SalesStartAt  *time.Time
	SalesEndAt    *time.Time
	SortOrder     int
}

type ReserveItem struct {
	TicketTypeID uuid.UUID
	Quantity     int16
}

type ReserveRequest struct {
	EventID        uuid.UUID
	UserID         uuid.UUID
	HolderName     string // printed on every ticket of this order
	Items          []ReserveItem
	IdempotencyKey string
	HoldFor        time.Duration // how long stock is held while the attendee pays
}

type Reservation struct {
	ID             uuid.UUID
	EventID        uuid.UUID
	OrganizationID uuid.UUID
	UserID         uuid.UUID
	Status         string
	Currency       string
	SubtotalMinor  int64
	FeesMinor      int64
	TotalMinor     int64
	PaymentID      *uuid.UUID
	ExpiresAt      time.Time
	ConfirmedAt    *time.Time
	CreatedAt      time.Time
	// Set when the order was free and confirmed in the same transaction.
	Registration *Registration
}

type Registration struct {
	ID          uuid.UUID
	Reservation uuid.UUID
	EventID     uuid.UUID
	UserID      uuid.UUID
	Status      string
	ConfirmedAt time.Time
	Tickets     []Ticket
}

type Ticket struct {
	ID           uuid.UUID
	Code         string // human-readable fallback for manual entry
	TicketTypeID uuid.UUID
	HolderName   string
	Status       string
	QRToken      string // signed token rendered as the QR image; not stored
	IssuedAt     time.Time
}

type ScanResult string

const (
	ScanAdmitted         ScanResult = "admitted"
	ScanDuplicate        ScanResult = "duplicate"
	ScanInvalidSignature ScanResult = "invalid_signature"
	ScanVoid             ScanResult = "void"
	ScanRefunded         ScanResult = "refunded"
	ScanWrongEvent       ScanResult = "wrong_event"
	ScanTooEarly         ScanResult = "too_early"
	ScanUnknownTicket    ScanResult = "unknown_ticket"
)

type CheckInRequest struct {
	OrganizationID  uuid.UUID
	EventID         uuid.UUID
	QRToken         string // either the scanned QR token...
	Code            string // ...or the code typed in by hand
	DeviceID        *uuid.UUID
	ScannedBy       uuid.UUID
	Gate            *string
	ClientScanID    uuid.UUID // generated on the device: offline re-sync is idempotent
	ClientScannedAt time.Time
}

type CheckInOutcome struct {
	Result         ScanResult
	TicketID       *uuid.UUID
	HolderName     string
	TicketTypeName string
	CheckedInAt    *time.Time // for duplicates: when the first admission happened
}

type AttendeeRow struct {
	TicketID       uuid.UUID
	Code           string
	HolderName     string
	TicketTypeName string
	TicketStatus   string
	RegisteredAt   time.Time
	CheckedInAt    *time.Time
}

type TicketTypeStats struct {
	TicketTypeID  uuid.UUID
	Name          string
	Kind          TicketKind
	PriceMinor    int64
	Currency      string
	QuantityTotal *int
	Sold          int
	Reserved      int
	CheckedIn     int
	GrossMinor    int64
}

type Dashboard struct {
	EventID       uuid.UUID
	Capacity      int
	Sold          int
	Reserved      int
	Remaining     int
	CheckedIn     int
	Registrations int
	ByTicketType  []TicketTypeStats
}
