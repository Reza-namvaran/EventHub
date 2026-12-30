// The rule that matters most here: stock is changed only by guarded UPDATE
// statements whose WHERE clause re-checks availability. PostgreSQL row locks
// serialise concurrent buyers of the same ticket type, and the CHECK
// constraints in 04_ticketing.sql reject any oversell this code might miss.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ticketing-service/internal/application/ports/outbound"
	"ticketing-service/internal/domain/entities"
)

type TicketingRepository struct {
	pool   *pgxpool.Pool
	signer outbound.TicketSigner
	// DoorsOpenBefore: how long before the start scanners may admit people.
	DoorsOpenBefore time.Duration
}

func NewTicketingRepository(pool *pgxpool.Pool, signer outbound.TicketSigner) *TicketingRepository {
	return &TicketingRepository{pool: pool, signer: signer, DoorsOpenBefore: 4 * time.Hour}
}

var _ outbound.TicketingRepository = (*TicketingRepository)(nil)

// =============================================================================
// Event projection (consumer of event.event.* messages)
// =============================================================================

// Out-of-order delivery is harmless: a snapshot only applies if its version
// is newer than the one stored.
const upsertProjectionSQL = `
INSERT INTO ticketing.event_projection AS p
       (event_id, organization_id, title, status, visibility, starts_at, ends_at, time_zone,
        registration_opens_at, registration_closes_at, source_version, synced_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, now())
ON CONFLICT (event_id) DO UPDATE
   SET title = EXCLUDED.title, status = EXCLUDED.status, visibility = EXCLUDED.visibility,
       starts_at = EXCLUDED.starts_at, ends_at = EXCLUDED.ends_at, time_zone = EXCLUDED.time_zone,
       registration_opens_at = EXCLUDED.registration_opens_at,
       registration_closes_at = EXCLUDED.registration_closes_at,
       source_version = EXCLUDED.source_version, synced_at = now()
 WHERE p.source_version < EXCLUDED.source_version`

// Lowering capacity below what is already sold or held fails the CHECK
// constraint: the message is dead-lettered and the organiser is alerted.
const upsertInventorySQL = `
INSERT INTO ticketing.event_inventory AS i (event_id, capacity) VALUES ($1, $2)
ON CONFLICT (event_id) DO UPDATE SET capacity = EXCLUDED.capacity
 WHERE i.capacity <> EXCLUDED.capacity`

func (r *TicketingRepository) ApplyEventSnapshot(ctx context.Context, messageID string, s entities.EventSnapshot) error {
	return WithTx(ctx, r.pool, SystemScope, func(tx pgx.Tx) error {
		if first, err := MarkProcessed(ctx, tx, "ticketing.event-snapshot", messageID); err != nil || !first {
			return err
		}
		tag, err := tx.Exec(ctx, upsertProjectionSQL, s.EventID, s.OrganizationID, s.Title, s.Status, s.Visibility,
			s.StartsAt, s.EndsAt, s.TimeZone, s.RegistrationOpensAt, s.RegistrationClosesAt, s.Version)
		if err != nil {
			return Translate(err)
		}
		if tag.RowsAffected() == 0 {
			return nil // stale snapshot
		}
		if _, err := tx.Exec(ctx, upsertInventorySQL, s.EventID, s.Capacity); err != nil {
			return Translate(err)
		}
		if s.Status == "cancelled" || s.Status == "unpublished" {
			_, err = tx.Exec(ctx, `UPDATE ticketing.ticket_types SET status = 'paused' WHERE event_id = $1 AND status = 'on_sale'`, s.EventID)
		}
		return Translate(err)
	})
}

// =============================================================================
// Ticket types (organiser)
// =============================================================================

const ticketTypeColumns = `t.id, t.event_id, t.organization_id, t.name, t.description, t.kind, t.status, t.price_minor,
	t.currency, t.quantity_total, t.quantity_reserved, t.quantity_sold, t.min_per_order, t.max_per_order,
	t.max_per_user, t.sales_start_at, t.sales_end_at, t.sort_order, t.version`

func scanTicketType(row pgx.Row, extra ...any) (entities.TicketType, error) {
	var t entities.TicketType
	dest := []any{&t.ID, &t.EventID, &t.OrganizationID, &t.Name, &t.Description, &t.Kind, &t.Status, &t.PriceMinor,
		&t.Currency, &t.QuantityTotal, &t.QuantityReserved, &t.QuantitySold, &t.MinPerOrder, &t.MaxPerOrder,
		&t.MaxPerUser, &t.SalesStartAt, &t.SalesEndAt, &t.SortOrder, &t.Version}
	err := row.Scan(append(dest, extra...)...)
	return t, Translate(err)
}

// The composite FK (event_id, organization_id) makes it impossible to attach
// a ticket type to an event of another organisation.
const insertTicketTypeSQL = `
INSERT INTO ticketing.ticket_types AS t
       (event_id, organization_id, name, description, kind, price_minor, currency, quantity_total,
        min_per_order, max_per_order, max_per_user, sales_start_at, sales_end_at, sort_order)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
RETURNING ` + ticketTypeColumns

func (r *TicketingRepository) CreateTicketType(ctx context.Context, orgID, eventID, by uuid.UUID, n entities.NewTicketType) (entities.TicketType, error) {
	if n.MinPerOrder == 0 {
		n.MinPerOrder = 1
	}
	if n.MaxPerOrder == 0 {
		n.MaxPerOrder = 10
	}
	return scanTicketType(r.pool.QueryRow(ctx, insertTicketTypeSQL, eventID, orgID, n.Name, n.Description, n.Kind,
		n.PriceMinor, n.Currency, n.QuantityTotal, n.MinPerOrder, n.MaxPerOrder, n.MaxPerUser,
		n.SalesStartAt, n.SalesEndAt, n.SortOrder))
}

// SetTicketTypeStatus opens or pauses sales and publishes the event's new
// "from" price so the Event service's price filter stays correct.
func (r *TicketingRepository) SetTicketTypeStatus(ctx context.Context, orgID, ticketTypeID uuid.UUID, status string) error {
	return WithTx(ctx, r.pool, Scope{OrgID: orgID}, func(tx pgx.Tx) error {
		var eventID uuid.UUID
		err := tx.QueryRow(ctx, `
			UPDATE ticketing.ticket_types SET status = $3
			 WHERE id = $1 AND organization_id = $2 AND deleted_at IS NULL
			RETURNING event_id`, ticketTypeID, orgID, status).Scan(&eventID)
		if err != nil {
			return Translate(err)
		}
		var minPrice *int64
		var currency *string
		if err := tx.QueryRow(ctx, `
			SELECT min(price_minor), min(currency)
			  FROM ticketing.ticket_types
			 WHERE event_id = $1 AND status = 'on_sale' AND deleted_at IS NULL AND NOT is_hidden`,
			eventID).Scan(&minPrice, &currency); err != nil {
			return err
		}
		return Enqueue(ctx, tx, OutboxEvent{
			AggregateType: "event", AggregateID: eventID,
			EventType: "ticketing.price.changed.v1", Subject: "ticketing.price.changed",
			Payload: map[string]any{"event_id": eventID, "price_from_minor": minPrice, "currency": currency},
		})
	})
}

// =============================================================================
// Availability (public event page)
// =============================================================================

const availabilitySQL = `
SELECT ` + ticketTypeColumns + `,
       GREATEST(0, LEAST(
           coalesce(t.quantity_total - t.quantity_sold - t.quantity_reserved, 2147483647),
           i.capacity - i.sold - i.reserved)) AS remaining,
       (t.status = 'on_sale'
        AND (t.sales_start_at IS NULL OR t.sales_start_at <= now())
        AND (t.sales_end_at   IS NULL OR t.sales_end_at   >  now())) AS on_sale_now
  FROM ticketing.ticket_types t
  JOIN ticketing.event_inventory i ON i.event_id = t.event_id
 WHERE t.event_id = $1 AND t.deleted_at IS NULL AND NOT t.is_hidden AND t.status IN ('on_sale', 'paused')
 ORDER BY t.sort_order, t.price_minor`

func (r *TicketingRepository) Availability(ctx context.Context, eventID uuid.UUID) ([]entities.Availability, error) {
	rows, err := r.pool.Query(ctx, availabilitySQL, eventID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (entities.Availability, error) {
		var a entities.Availability
		var err error
		a.TicketType, err = scanTicketType(row, &a.Remaining, &a.OnSaleNow)
		return a, err
	})
}

// =============================================================================
// Reserve: the oversell-proof path
// =============================================================================

const reservationColumns = `id, event_id, organization_id, user_id, status, currency, subtotal_minor, fees_minor,
	total_minor, payment_id, expires_at, confirmed_at, created_at`

func scanReservation(row pgx.Row) (entities.Reservation, error) {
	var res entities.Reservation
	err := row.Scan(&res.ID, &res.EventID, &res.OrganizationID, &res.UserID, &res.Status, &res.Currency,
		&res.SubtotalMinor, &res.FeesMinor, &res.TotalMinor, &res.PaymentID, &res.ExpiresAt, &res.ConfirmedAt, &res.CreatedAt)
	return res, Translate(err)
}

const salesOpenSQL = `
SELECT organization_id,
       status = 'published'
       AND (registration_opens_at IS NULL OR registration_opens_at <= now())
       AND coalesce(registration_closes_at, ends_at) > now()
  FROM ticketing.event_projection
 WHERE event_id = $1`

// Reserves n of one ticket type only if every rule still holds at this instant.
const reserveTicketTypeSQL = `
UPDATE ticketing.ticket_types t
   SET quantity_reserved = t.quantity_reserved + $3
 WHERE t.id = $1 AND t.event_id = $2
   AND t.status = 'on_sale' AND t.deleted_at IS NULL
   AND (t.sales_start_at IS NULL OR t.sales_start_at <= now())
   AND (t.sales_end_at   IS NULL OR t.sales_end_at   >  now())
   AND $3 BETWEEN t.min_per_order AND t.max_per_order
   AND (t.quantity_total IS NULL OR t.quantity_sold + t.quantity_reserved + $3 <= t.quantity_total)
RETURNING t.price_minor, t.currency, t.max_per_user`

// Event-wide capacity across all ticket types.
const reserveCapacitySQL = `
UPDATE ticketing.event_inventory
   SET reserved = reserved + $2
 WHERE event_id = $1 AND reserved + sold + $2 <= capacity`

const heldByUserSQL = `
SELECT coalesce(sum(ri.quantity), 0)
  FROM ticketing.reservation_items ri
  JOIN ticketing.reservations r ON r.id = ri.reservation_id
 WHERE r.user_id = $1 AND ri.ticket_type_id = $2 AND r.status IN ('pending_payment', 'confirmed')`

const insertReservationSQL = `
INSERT INTO ticketing.reservations
       (event_id, organization_id, user_id, holder_name, currency, subtotal_minor, fees_minor, total_minor,
        idempotency_key, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, 0, $6, $7, now() + make_interval(secs => $8))
RETURNING ` + reservationColumns

func (r *TicketingRepository) Reserve(ctx context.Context, req entities.ReserveRequest) (entities.Reservation, error) {
	items, err := normaliseItems(req.Items)
	if err != nil {
		return entities.Reservation{}, err
	}
	if req.HoldFor <= 0 {
		req.HoldFor = 10 * time.Minute
	}
	var res entities.Reservation
	err = WithTx(ctx, r.pool, Scope{UserID: req.UserID}, func(tx pgx.Tx) error {
		// 1. Same Idempotency-Key again (double click, client retry): return the original.
		res, err = scanReservation(tx.QueryRow(ctx,
			`SELECT `+reservationColumns+` FROM ticketing.reservations WHERE user_id = $1 AND idempotency_key = $2`,
			req.UserID, req.IdempotencyKey))
		if err == nil {
			if res.Status == "confirmed" {
				reg, err := r.registrationByReservation(ctx, tx, res.ID)
				res.Registration = &reg
				return err
			}
			return nil
		}
		if !errors.Is(err, outbound.ErrNotFound) {
			return err
		}

		// 2. Is the event selling now?
		var orgID uuid.UUID
		var open bool
		if err := tx.QueryRow(ctx, salesOpenSQL, req.EventID).Scan(&orgID, &open); err != nil {
			return Translate(err)
		}
		if !open {
			return entities.ErrSalesClosed
		}

		// 3. Fail fast on "already registered" before touching stock.
		var registered bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM ticketing.registrations
			                WHERE event_id = $1 AND user_id = $2 AND status = 'confirmed')`,
			req.EventID, req.UserID).Scan(&registered); err != nil {
			return err
		}
		if registered {
			return entities.ErrAlreadyRegistered
		}

		// 4. Hold each ticket type. Items are sorted by id so concurrent
		//    orders lock rows in the same order and cannot deadlock.
		var subtotal int64
		var totalQty int
		currency := ""
		for _, it := range items {
			var price int64
			var cur string
			var maxPerUser *int16
			err := tx.QueryRow(ctx, reserveTicketTypeSQL, it.TicketTypeID, req.EventID, it.Quantity).Scan(&price, &cur, &maxPerUser)
			if errors.Is(err, pgx.ErrNoRows) {
				return r.whyNotReservable(ctx, tx, req.EventID, it)
			}
			if err != nil {
				return Translate(err)
			}
			if currency != "" && cur != currency {
				return entities.ErrMixedCurrencies
			}
			currency = cur
			if maxPerUser != nil {
				var held int
				if err := tx.QueryRow(ctx, heldByUserSQL, req.UserID, it.TicketTypeID).Scan(&held); err != nil {
					return err
				}
				if held+int(it.Quantity) > int(*maxPerUser) {
					return entities.ErrPerUserLimit
				}
			}
			subtotal += price * int64(it.Quantity)
			totalQty += int(it.Quantity)
		}

		// 5. Event-wide capacity.
		tag, err := tx.Exec(ctx, reserveCapacitySQL, req.EventID, totalQty)
		if err != nil {
			return Translate(err)
		}
		if tag.RowsAffected() == 0 {
			return entities.ErrSoldOut
		}

		// 6. The reservation itself.
		res, err = scanReservation(tx.QueryRow(ctx, insertReservationSQL, req.EventID, orgID, req.UserID, req.HolderName,
			currency, subtotal, req.IdempotencyKey, req.HoldFor.Seconds()))
		switch {
		case IsConstraint(err, "reservations_one_open_uq"):
			return entities.ErrCheckoutInProgress
		case err != nil:
			return err
		}
		for _, it := range items {
			if _, err := tx.Exec(ctx, `
				INSERT INTO ticketing.reservation_items (reservation_id, event_id, ticket_type_id, quantity, unit_price_minor)
				SELECT $1, $2, t.id, $4, t.price_minor FROM ticketing.ticket_types t WHERE t.id = $3`,
				res.ID, req.EventID, it.TicketTypeID, it.Quantity); err != nil {
				return Translate(err)
			}
		}

		// 7. Free order: confirm in the same transaction, no payment leg.
		if res.TotalMinor == 0 {
			reg, err := r.confirm(ctx, tx, res.ID, nil)
			if err != nil {
				return err
			}
			res.Status, res.Registration = "confirmed", &reg
			res.ConfirmedAt = &reg.ConfirmedAt
			return nil
		}
		return Enqueue(ctx, tx, OutboxEvent{
			AggregateType: "reservation", AggregateID: res.ID,
			EventType: "ticketing.reservation.created.v1", Subject: "ticketing.reservation.created",
			Payload: map[string]any{"reservation_id": res.ID, "event_id": res.EventID, "organization_id": res.OrganizationID,
				"user_id": res.UserID, "total_minor": res.TotalMinor, "currency": res.Currency, "expires_at": res.ExpiresAt},
		})
	})
	return res, err
}

func normaliseItems(in []entities.ReserveItem) ([]entities.ReserveItem, error) {
	if len(in) == 0 || len(in) > 10 {
		return nil, entities.ErrQuantityNotAllowed
	}
	merged := map[uuid.UUID]int16{}
	for _, it := range in {
		if it.Quantity <= 0 {
			return nil, entities.ErrQuantityNotAllowed
		}
		merged[it.TicketTypeID] += it.Quantity
	}
	out := make([]entities.ReserveItem, 0, len(merged))
	for id, q := range merged {
		out = append(out, entities.ReserveItem{TicketTypeID: id, Quantity: q})
	}
	slices.SortFunc(out, func(a, b entities.ReserveItem) int { return slices.Compare(a.TicketTypeID[:], b.TicketTypeID[:]) })
	return out, nil
}

// whyNotReservable turns "0 rows updated" into a precise, user-facing reason.
func (r *TicketingRepository) whyNotReservable(ctx context.Context, tx pgx.Tx, eventID uuid.UUID, it entities.ReserveItem) error {
	var onSale, inWindow, qtyOK bool
	err := tx.QueryRow(ctx, `
		SELECT status = 'on_sale' AND deleted_at IS NULL,
		       (sales_start_at IS NULL OR sales_start_at <= now()) AND (sales_end_at IS NULL OR sales_end_at > now()),
		       $3 BETWEEN min_per_order AND max_per_order
		  FROM ticketing.ticket_types WHERE id = $1 AND event_id = $2`, it.TicketTypeID, eventID, it.Quantity).
		Scan(&onSale, &inWindow, &qtyOK)
	switch {
	case err != nil:
		return Translate(err)
	case !onSale || !inWindow:
		return entities.ErrSalesClosed
	case !qtyOK:
		return entities.ErrQuantityNotAllowed
	default:
		return entities.ErrSoldOut
	}
}

// =============================================================================
// Confirm: held stock becomes sold, registration and tickets are issued
// =============================================================================

func (r *TicketingRepository) confirm(ctx context.Context, tx pgx.Tx, reservationID uuid.UUID, paymentID *uuid.UUID) (entities.Registration, error) {
	var reg entities.Registration
	var orgID uuid.UUID
	var holder string
	err := tx.QueryRow(ctx, `
		UPDATE ticketing.reservations
		   SET status = 'confirmed', confirmed_at = now(), payment_id = $2
		 WHERE id = $1 AND status = 'pending_payment'
		RETURNING event_id, organization_id, user_id, holder_name`, reservationID, paymentID).
		Scan(&reg.EventID, &orgID, &reg.UserID, &holder)
	if err != nil {
		return reg, Translate(err)
	}

	// reserved -> sold, per ticket type and for the whole event
	if _, err := tx.Exec(ctx, `
		UPDATE ticketing.ticket_types t
		   SET quantity_reserved = t.quantity_reserved - ri.quantity,
		       quantity_sold     = t.quantity_sold     + ri.quantity
		  FROM ticketing.reservation_items ri
		 WHERE ri.reservation_id = $1 AND t.id = ri.ticket_type_id`, reservationID); err != nil {
		return reg, Translate(err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE ticketing.event_inventory i
		   SET reserved = i.reserved - q.n, sold = i.sold + q.n
		  FROM (SELECT sum(quantity)::int AS n FROM ticketing.reservation_items WHERE reservation_id = $1) q
		 WHERE i.event_id = $2`, reservationID, reg.EventID); err != nil {
		return reg, Translate(err)
	}

	err = tx.QueryRow(ctx, `
		INSERT INTO ticketing.registrations (reservation_id, event_id, organization_id, user_id)
		VALUES ($1, $2, $3, $4)
		RETURNING id, status, confirmed_at`, reservationID, reg.EventID, orgID, reg.UserID).
		Scan(&reg.ID, &reg.Status, &reg.ConfirmedAt)
	if IsConstraint(Translate(err), "registrations_one_active_uq") {
		return reg, entities.ErrAlreadyRegistered
	}
	if err != nil {
		return reg, Translate(err)
	}
	reg.Reservation = reservationID

	// One ticket per seat.
	rows, err := tx.Query(ctx, `
		SELECT ticket_type_id, quantity FROM ticketing.reservation_items
		 WHERE reservation_id = $1 ORDER BY ticket_type_id`, reservationID)
	if err != nil {
		return reg, err
	}
	type line struct {
		typeID uuid.UUID
		qty    int16
	}
	lines, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (line, error) {
		var l line
		return l, row.Scan(&l.typeID, &l.qty)
	})
	if err != nil {
		return reg, err
	}
	for _, l := range lines {
		for range l.qty {
			t, err := r.issueTicket(ctx, tx, reg, orgID, l.typeID, holder)
			if err != nil {
				return reg, err
			}
			reg.Tickets = append(reg.Tickets, t)
		}
	}

	ticketIDs := make([]uuid.UUID, len(reg.Tickets))
	for i, t := range reg.Tickets {
		ticketIDs[i] = t.ID
	}
	return reg, Enqueue(ctx, tx, OutboxEvent{
		AggregateType: "registration", AggregateID: reg.ID,
		EventType: "ticketing.registration.confirmed.v1", Subject: "ticketing.registration.confirmed",
		Payload: map[string]any{"registration_id": reg.ID, "reservation_id": reservationID, "event_id": reg.EventID,
			"organization_id": orgID, "user_id": reg.UserID, "ticket_ids": ticketIDs},
	})
}

// The 10-character code has 50 random bits; a clash is very unlikely but is
// handled with ON CONFLICT and a fresh code rather than a failed order.
func (r *TicketingRepository) issueTicket(ctx context.Context, tx pgx.Tx, reg entities.Registration, orgID, typeID uuid.UUID, holder string) (entities.Ticket, error) {
	nonce := entities.NewQRNonce()
	for range 5 {
		t := entities.Ticket{Code: entities.NewTicketCode(), TicketTypeID: typeID, HolderName: holder}
		err := tx.QueryRow(ctx, `
			INSERT INTO ticketing.tickets (registration_id, event_id, organization_id, ticket_type_id,
			                               holder_user_id, holder_name, code, qr_nonce, qr_key_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (code) DO NOTHING
			RETURNING id, status, issued_at`,
			reg.ID, reg.EventID, orgID, typeID, reg.UserID, holder, t.Code, nonce, r.signer.KeyID()).
			Scan(&t.ID, &t.Status, &t.IssuedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			continue // code clash: try another
		}
		if err != nil {
			return t, Translate(err)
		}
		t.QRToken, err = r.signer.Sign(t.ID, reg.EventID, nonce)
		return t, err
	}
	return entities.Ticket{}, errors.New("could not generate a unique ticket code")
}

func (r *TicketingRepository) registrationByReservation(ctx context.Context, q Querier, reservationID uuid.UUID) (entities.Registration, error) {
	var reg entities.Registration
	err := q.QueryRow(ctx, `
		SELECT id, reservation_id, event_id, user_id, status, confirmed_at
		  FROM ticketing.registrations WHERE reservation_id = $1`, reservationID).
		Scan(&reg.ID, &reg.Reservation, &reg.EventID, &reg.UserID, &reg.Status, &reg.ConfirmedAt)
	if err != nil {
		return reg, Translate(err)
	}
	rows, err := q.Query(ctx, `
		SELECT id, code, ticket_type_id, holder_name, status, issued_at, qr_nonce
		  FROM ticketing.tickets WHERE registration_id = $1 ORDER BY id`, reg.ID)
	if err != nil {
		return reg, err
	}
	reg.Tickets, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (entities.Ticket, error) {
		var t entities.Ticket
		var nonce []byte
		if err := row.Scan(&t.ID, &t.Code, &t.TicketTypeID, &t.HolderName, &t.Status, &t.IssuedAt, &nonce); err != nil {
			return t, err
		}
		var err error
		t.QRToken, err = r.signer.Sign(t.ID, reg.EventID, nonce) // Ed25519 is deterministic: same token every time
		return t, err
	})
	return reg, err
}

// ConfirmPaid consumes payment.payment.succeeded. It is idempotent (inbox +
// status check) and safe against the expiry sweeper (row lock on the reservation).
func (r *TicketingRepository) ConfirmPaid(ctx context.Context, messageID string, reservationID, paymentID uuid.UUID) (entities.Registration, error) {
	var reg entities.Registration
	late := false
	err := WithTx(ctx, r.pool, SystemScope, func(tx pgx.Tx) error {
		if _, err := MarkProcessed(ctx, tx, "ticketing.payment-succeeded", messageID); err != nil {
			return err
		}
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM ticketing.reservations WHERE id = $1 FOR UPDATE`, reservationID).Scan(&status); err != nil {
			return Translate(err)
		}
		switch status {
		case "confirmed": // duplicate delivery
			var err error
			reg, err = r.registrationByReservation(ctx, tx, reservationID)
			return err
		case "pending_payment":
			var err error
			reg, err = r.confirm(ctx, tx, reservationID, &paymentID)
			return err
		default: // expired / cancelled: the money must go back
			late = true
			return Enqueue(ctx, tx, OutboxEvent{
				AggregateType: "reservation", AggregateID: reservationID,
				EventType: "ticketing.reservation.late_payment.v1", Subject: "ticketing.reservation.late_payment",
				Payload: map[string]any{"reservation_id": reservationID, "payment_id": paymentID, "status": status},
			})
		}
	})
	if err == nil && late {
		return reg, entities.ErrHoldExpired
	}
	return reg, err
}

// =============================================================================
// Releasing held stock: payment failed, user cancelled, or hold expired
// =============================================================================

// One statement: mark the reservations and give their held stock back.
// Data-modifying CTEs all run even though the last SELECT reads only one.
const releaseSQL = `
WITH target AS (
    SELECT id FROM ticketing.reservations
     WHERE id = ANY($1) AND status = 'pending_payment'
     FOR UPDATE
), upd AS (
    UPDATE ticketing.reservations r
       SET status = $2::ticketing.reservation_status,
           cancelled_at = CASE WHEN $2::text = 'cancelled' THEN now() END
      FROM target WHERE r.id = target.id
    RETURNING r.id, r.event_id
), per_type AS (
    SELECT ri.ticket_type_id, sum(ri.quantity)::int AS n
      FROM ticketing.reservation_items ri JOIN upd ON upd.id = ri.reservation_id
     GROUP BY ri.ticket_type_id
), per_event AS (
    SELECT upd.event_id, sum(ri.quantity)::int AS n
      FROM ticketing.reservation_items ri JOIN upd ON upd.id = ri.reservation_id
     GROUP BY upd.event_id
), tt AS (
    UPDATE ticketing.ticket_types t SET quantity_reserved = t.quantity_reserved - per_type.n
      FROM per_type WHERE t.id = per_type.ticket_type_id
), inv AS (
    UPDATE ticketing.event_inventory i SET reserved = i.reserved - per_event.n
      FROM per_event WHERE i.event_id = per_event.event_id
)
SELECT id, event_id FROM upd`

func (r *TicketingRepository) release(ctx context.Context, tx pgx.Tx, ids []uuid.UUID, newStatus string) (int, error) {
	rows, err := tx.Query(ctx, releaseSQL, ids, newStatus)
	if err != nil {
		return 0, Translate(err)
	}
	type rel struct{ id, eventID uuid.UUID }
	released, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (rel, error) {
		var x rel
		return x, row.Scan(&x.id, &x.eventID)
	})
	if err != nil {
		return 0, Translate(err)
	}
	for _, x := range released {
		if err := Enqueue(ctx, tx, OutboxEvent{
			AggregateType: "reservation", AggregateID: x.id,
			EventType: "ticketing.reservation." + newStatus + ".v1", Subject: "ticketing.reservation." + newStatus,
			Payload: map[string]any{"reservation_id": x.id, "event_id": x.eventID},
		}); err != nil {
			return 0, err
		}
	}
	return len(released), nil
}

// ExpireDue is run every few seconds by any number of worker replicas:
// SKIP LOCKED hands each replica a different batch.
func (r *TicketingRepository) ExpireDue(ctx context.Context, batch int) (int, error) {
	n := 0
	err := WithTx(ctx, r.pool, SystemScope, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id FROM ticketing.reservations
			 WHERE status = 'pending_payment' AND expires_at < now()
			 ORDER BY expires_at
			 LIMIT $1
			 FOR UPDATE SKIP LOCKED`, batch)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil || len(ids) == 0 {
			return err
		}
		n, err = r.release(ctx, tx, ids, "expired")
		return err
	})
	return n, err
}

func (r *TicketingRepository) CancelReservation(ctx context.Context, userID, reservationID uuid.UUID) error {
	return WithTx(ctx, r.pool, Scope{UserID: userID}, func(tx pgx.Tx) error {
		// RLS limits the user to their own reservations; the WHERE says so explicitly too.
		var owner uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT user_id FROM ticketing.reservations WHERE id = $1 AND user_id = $2`,
			reservationID, userID).Scan(&owner); err != nil {
			return entities.ErrReservationNotFound
		}
		n, err := r.release(ctx, tx, []uuid.UUID{reservationID}, "cancelled")
		if err == nil && n == 0 {
			return fmt.Errorf("%w: reservation is no longer pending", outbound.ErrInvariant)
		}
		return err
	})
}

func (r *TicketingRepository) FailPayment(ctx context.Context, messageID string, reservationID uuid.UUID) error {
	return WithTx(ctx, r.pool, SystemScope, func(tx pgx.Tx) error {
		if first, err := MarkProcessed(ctx, tx, "ticketing.payment-failed", messageID); err != nil || !first {
			return err
		}
		_, err := r.release(ctx, tx, []uuid.UUID{reservationID}, "payment_failed")
		return err
	})
}

// =============================================================================
// Check-in at the door
// =============================================================================

const admitSQL = `
UPDATE ticketing.tickets
   SET status = 'checked_in', checked_in_at = now()
 WHERE id = $1 AND event_id = $2 AND organization_id = $4 AND status = 'valid'
   AND ($3::bytea IS NULL OR qr_nonce = $3)
RETURNING holder_name, checked_in_at, ticket_type_id`

func (r *TicketingRepository) CheckIn(ctx context.Context, req entities.CheckInRequest) (entities.CheckInOutcome, error) {
	var out entities.CheckInOutcome
	// The gate acts for the organisation only. Passing the scanner's user ID
	// would let RLS's "holders see their own tickets" rule match at the door,
	// so staff could find their own ticket while scanning for another organisation.
	err := WithTx(ctx, r.pool, Scope{OrgID: req.OrganizationID}, func(tx pgx.Tx) error {
		// Offline device re-sending a batch: answer with the original result.
		var prevTicket *uuid.UUID
		err := tx.QueryRow(ctx, `
			SELECT result, ticket_id FROM ticketing.attendance_records
			 WHERE scanned_by = $1 AND client_scan_id = $2`, req.ScannedBy, req.ClientScanID).Scan(&out.Result, &prevTicket)
		if err == nil {
			out.TicketID = prevTicket
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		out = r.evaluateScan(ctx, tx, req)

		_, err = tx.Exec(ctx, `
			INSERT INTO ticketing.attendance_records
			       (event_id, organization_id, ticket_id, device_id, scanned_by, result, gate, client_scan_id, client_scanned_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			req.EventID, req.OrganizationID, out.TicketID, req.DeviceID, req.ScannedBy, out.Result, req.Gate,
			req.ClientScanID, req.ClientScannedAt)
		return Translate(err)
	})
	return out, err
}

// evaluateScan decides the outcome; only the "admitted" branch changes the ticket.
func (r *TicketingRepository) evaluateScan(ctx context.Context, tx pgx.Tx, req entities.CheckInRequest) entities.CheckInOutcome {
	var out entities.CheckInOutcome
	var ticketID uuid.UUID
	var nonce []byte

	if req.QRToken != "" {
		tid, eid, n, err := r.signer.Verify(req.QRToken)
		if err != nil {
			out.Result = entities.ScanInvalidSignature
			return out
		}
		out.TicketID = &tid
		if eid != req.EventID {
			out.Result = entities.ScanWrongEvent
			return out
		}
		ticketID, nonce = tid, n
	} else {
		if err := tx.QueryRow(ctx, `SELECT id FROM ticketing.tickets WHERE code = upper($1) AND organization_id = $2`, req.Code, req.OrganizationID).Scan(&ticketID); err != nil {
			out.Result = entities.ScanUnknownTicket // also when RLS hides another organisation's ticket
			return out
		}
		out.TicketID = &ticketID
	}

	var startsAt time.Time
	if err := tx.QueryRow(ctx, `SELECT starts_at FROM ticketing.event_projection WHERE event_id = $1`, req.EventID).Scan(&startsAt); err == nil &&
		time.Now().Before(startsAt.Add(-r.DoorsOpenBefore)) {
		out.Result = entities.ScanTooEarly
		return out
	}

	// The atomic admission: exactly one concurrent scan can turn 'valid' into 'checked_in'.
	var typeID uuid.UUID
	var at time.Time
	err := tx.QueryRow(ctx, admitSQL, ticketID, req.EventID, nonce, req.OrganizationID).Scan(&out.HolderName, &at, &typeID)
	if err == nil {
		out.Result, out.CheckedInAt = entities.ScanAdmitted, &at
		_ = tx.QueryRow(ctx, `SELECT name FROM ticketing.ticket_types WHERE id = $1`, typeID).Scan(&out.TicketTypeName)
		return out
	}

	// Not admitted: say exactly why.
	var eventID uuid.UUID
	var status string
	var storedNonce []byte
	var firstAt *time.Time
	if err := tx.QueryRow(ctx, `
		SELECT event_id, status, qr_nonce, checked_in_at, holder_name FROM ticketing.tickets
		 WHERE id = $1 AND organization_id = $2`, ticketID, req.OrganizationID).
		Scan(&eventID, &status, &storedNonce, &firstAt, &out.HolderName); err != nil {
		out.Result, out.TicketID = entities.ScanUnknownTicket, nil
		return out
	}
	switch {
	case eventID != req.EventID:
		out.Result = entities.ScanWrongEvent
	case nonce != nil && !entities.NonceMatches(nonce, storedNonce):
		out.Result = entities.ScanVoid // an older copy of a reissued ticket
	case status == "checked_in":
		out.Result, out.CheckedInAt = entities.ScanDuplicate, firstAt
	case status == "refunded":
		out.Result = entities.ScanRefunded
	default:
		out.Result = entities.ScanVoid
	}
	return out
}

// =============================================================================
// Organiser dashboard, attendee list and export
// =============================================================================

const dashboardByTypeSQL = `
SELECT t.id, t.name, t.kind, t.price_minor, t.currency, t.quantity_total, t.quantity_sold, t.quantity_reserved,
       coalesce(ci.n, 0), coalesce(g.gross, 0)
  FROM ticketing.ticket_types t
  LEFT JOIN (SELECT ticket_type_id, count(*)::int AS n
               FROM ticketing.tickets
              WHERE event_id = $1 AND status = 'checked_in'
              GROUP BY ticket_type_id) ci ON ci.ticket_type_id = t.id
  LEFT JOIN (SELECT ri.ticket_type_id, sum(ri.quantity * ri.unit_price_minor)::bigint AS gross
               FROM ticketing.reservation_items ri
               JOIN ticketing.reservations r ON r.id = ri.reservation_id
              WHERE r.event_id = $1 AND r.status = 'confirmed'
              GROUP BY ri.ticket_type_id) g ON g.ticket_type_id = t.id
 WHERE t.event_id = $1 AND t.organization_id = $2 AND t.deleted_at IS NULL
 ORDER BY t.sort_order, t.price_minor`

func (r *TicketingRepository) Dashboard(ctx context.Context, orgID, eventID uuid.UUID) (entities.Dashboard, error) {
	d := entities.Dashboard{EventID: eventID}
	err := WithTx(ctx, r.pool, Scope{OrgID: orgID}, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT i.capacity, i.sold, i.reserved, i.capacity - i.sold - i.reserved,
			       (SELECT count(*) FROM ticketing.tickets WHERE event_id = $1 AND status = 'checked_in'),
			       (SELECT count(*) FROM ticketing.registrations WHERE event_id = $1 AND status = 'confirmed')
			  FROM ticketing.event_inventory i
			  JOIN ticketing.event_projection p ON p.event_id = i.event_id
			 WHERE i.event_id = $1 AND p.organization_id = $2`, eventID, orgID).
			Scan(&d.Capacity, &d.Sold, &d.Reserved, &d.Remaining, &d.CheckedIn, &d.Registrations)
		if err != nil {
			return Translate(err)
		}
		rows, err := tx.Query(ctx, dashboardByTypeSQL, eventID, orgID)
		if err != nil {
			return err
		}
		d.ByTicketType, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (entities.TicketTypeStats, error) {
			var s entities.TicketTypeStats
			err := row.Scan(&s.TicketTypeID, &s.Name, &s.Kind, &s.PriceMinor, &s.Currency, &s.QuantityTotal,
				&s.Sold, &s.Reserved, &s.CheckedIn, &s.GrossMinor)
			return s, err
		})
		return err
	})
	return d, err
}

const attendeesSQL = `
SELECT tk.id, tk.code, tk.holder_name, tt.name, tk.status, rg.confirmed_at, tk.checked_in_at
  FROM ticketing.tickets tk
  JOIN ticketing.registrations rg ON rg.id = tk.registration_id
  JOIN ticketing.ticket_types  tt ON tt.id = tk.ticket_type_id
 WHERE tk.event_id = $1 AND tk.organization_id = $2
   AND ($3::uuid IS NULL OR tk.id > $3)
 ORDER BY tk.id
 LIMIT $4`

func (r *TicketingRepository) ListAttendees(ctx context.Context, orgID, eventID uuid.UUID, after *uuid.UUID, limit int) ([]entities.AttendeeRow, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var out []entities.AttendeeRow
	err := WithTx(ctx, r.pool, Scope{OrgID: orgID}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, attendeesSQL, eventID, orgID, after, limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (entities.AttendeeRow, error) {
			var a entities.AttendeeRow
			err := row.Scan(&a.TicketID, &a.Code, &a.HolderName, &a.TicketTypeName, &a.TicketStatus, &a.RegisteredAt, &a.CheckedInAt)
			return a, err
		})
		return err
	})
	return out, err
}

// ExportAttendeesCSV streams the attendee list with COPY ... TO STDOUT: the
// server writes CSV directly, so 100k rows need no memory in Go. COPY cannot
// take bind parameters; the only inputs are uuid.UUID values, whose String()
// is fixed hex, so the literals cannot inject SQL. Cells that start with
// = + - @ are prefixed with ' to stop spreadsheet formula injection.
func (r *TicketingRepository) ExportAttendeesCSV(ctx context.Context, orgID, eventID uuid.UUID, w io.Writer) (int64, error) {
	var n int64
	err := WithTx(ctx, r.pool, Scope{OrgID: orgID}, func(tx pgx.Tx) error {
		sql := fmt.Sprintf(`
COPY (
  SELECT tk.code AS ticket_code,
         CASE WHEN left(tk.holder_name, 1) IN ('=', '+', '-', '@') THEN '''' || tk.holder_name ELSE tk.holder_name END AS holder_name,
         tt.name AS ticket_type,
         tk.status AS status,
         to_char(rg.confirmed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') AS registered_at,
         to_char(tk.checked_in_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') AS checked_in_at
    FROM ticketing.tickets tk
    JOIN ticketing.registrations rg ON rg.id = tk.registration_id
    JOIN ticketing.ticket_types  tt ON tt.id = tk.ticket_type_id
   WHERE tk.event_id = '%s' AND tk.organization_id = '%s'
   ORDER BY rg.confirmed_at, tk.code
) TO STDOUT WITH (FORMAT csv, HEADER true)`, eventID.String(), orgID.String())
		tag, err := tx.Conn().PgConn().CopyTo(ctx, w, sql)
		n = tag.RowsAffected()
		if err != nil {
			return err
		}
		return Enqueue(ctx, tx, OutboxEvent{ // exports of personal data are audited
			AggregateType: "event", AggregateID: eventID,
			EventType: "audit.registration.exported.v1", Subject: "audit.ticketing.export",
			Payload: map[string]any{"event_id": eventID, "organization_id": orgID, "rows": n, "format": "csv"},
		})
	})
	return n, err
}

func (r *TicketingRepository) MyTickets(ctx context.Context, userID uuid.UUID, limit int) ([]entities.Ticket, error) {
	var out []entities.Ticket
	err := WithTx(ctx, r.pool, Scope{UserID: userID}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, event_id, code, ticket_type_id, holder_name, status, issued_at, qr_nonce
			  FROM ticketing.tickets
			 WHERE holder_user_id = $1
			 ORDER BY issued_at DESC
			 LIMIT $2`, userID, limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (entities.Ticket, error) {
			var t entities.Ticket
			var eventID uuid.UUID
			var nonce []byte
			if err := row.Scan(&t.ID, &eventID, &t.Code, &t.TicketTypeID, &t.HolderName, &t.Status, &t.IssuedAt, &nonce); err != nil {
				return t, err
			}
			var err error
			if t.Status == "valid" {
				t.QRToken, err = r.signer.Sign(t.ID, eventID, nonce)
			}
			return t, err
		})
		return err
	})
	return out, err
}
