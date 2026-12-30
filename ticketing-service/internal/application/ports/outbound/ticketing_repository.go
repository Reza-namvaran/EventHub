package outbound

import (
	"context"
	"io"

	"github.com/google/uuid"

	"ticketing-service/internal/domain/entities"
)

// TicketingRepository is the outbound port implemented by adapters/outbound/postgres.
type TicketingRepository interface {
	// Consumers of other services' events (idempotent via inbox).
	ApplyEventSnapshot(ctx context.Context, messageID string, s entities.EventSnapshot) error
	ConfirmPaid(ctx context.Context, messageID string, reservationID, paymentID uuid.UUID) (entities.Registration, error)
	FailPayment(ctx context.Context, messageID string, reservationID uuid.UUID) error

	// Organiser side.
	CreateTicketType(ctx context.Context, orgID, eventID, by uuid.UUID, t entities.NewTicketType) (entities.TicketType, error)
	SetTicketTypeStatus(ctx context.Context, orgID, ticketTypeID uuid.UUID, status string) error
	Dashboard(ctx context.Context, orgID, eventID uuid.UUID) (entities.Dashboard, error)
	ListAttendees(ctx context.Context, orgID, eventID uuid.UUID, after *uuid.UUID, limit int) ([]entities.AttendeeRow, error)
	ExportAttendeesCSV(ctx context.Context, orgID, eventID uuid.UUID, w io.Writer) (int64, error)
	CheckIn(ctx context.Context, req entities.CheckInRequest) (entities.CheckInOutcome, error)

	// Attendee side.
	Availability(ctx context.Context, eventID uuid.UUID) ([]entities.Availability, error)
	Reserve(ctx context.Context, req entities.ReserveRequest) (entities.Reservation, error)
	CancelReservation(ctx context.Context, userID, reservationID uuid.UUID) error
	MyTickets(ctx context.Context, userID uuid.UUID, limit int) ([]entities.Ticket, error)

	// Background job: releases held stock of unpaid reservations.
	ExpireDue(ctx context.Context, batch int) (int, error)
}
