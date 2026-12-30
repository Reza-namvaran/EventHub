package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"payment-service/internal/application/ports/outbound"
	"payment-service/internal/domain/entities"
)

type PaymentRepository struct {
	pool *pgxpool.Pool
	// PlatformFeeBps is the platform's commission in basis points (100 = 1%).
	PlatformFeeBps int64
}

func NewPaymentRepository(pool *pgxpool.Pool, platformFeeBps int64) *PaymentRepository {
	return &PaymentRepository{pool: pool, PlatformFeeBps: platformFeeBps}
}

var _ outbound.PaymentRepository = (*PaymentRepository)(nil)

const paymentColumns = `id, reservation_id, event_id, organization_id, user_id, amount_minor, refunded_minor, currency,
	status, provider, provider_payment_ref, provider_checkout_url, failure_code, expires_at, verified_at,
	succeeded_at, created_at, version`

func scanPayment(row pgx.Row) (entities.Payment, error) {
	var p entities.Payment
	err := row.Scan(&p.ID, &p.ReservationID, &p.EventID, &p.OrganizationID, &p.UserID, &p.AmountMinor, &p.RefundedMinor,
		&p.Currency, &p.Status, &p.Provider, &p.ProviderPaymentRef, &p.ProviderCheckoutURL, &p.FailureCode,
		&p.ExpiresAt, &p.VerifiedAt, &p.SucceededAt, &p.CreatedAt, &p.Version)
	return p, Translate(err)
}

func transition(ctx context.Context, tx pgx.Tx, id uuid.UUID, from *entities.Status, to entities.Status, src entities.Source, providerEventID *string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO payment.payment_transitions (payment_id, from_status, to_status, source, provider_event_id)
		VALUES ($1, $2, $3, $4, $5)`, id, from, to, src, providerEventID)
	return Translate(err)
}

// -----------------------------------------------------------------------------
// Create and checkout
// -----------------------------------------------------------------------------

func (r *PaymentRepository) Create(ctx context.Context, n entities.NewPayment) (entities.Payment, error) {
	var p entities.Payment
	err := WithTx(ctx, r.pool, Scope{UserID: n.UserID}, func(tx pgx.Tx) error {
		var err error
		// Replay of the same request: hand back the original entities.
		p, err = scanPayment(tx.QueryRow(ctx, `SELECT `+paymentColumns+` FROM payment.payments WHERE idempotency_key = $1`, n.IdempotencyKey))
		if err == nil {
			return nil
		}
		if !errors.Is(err, outbound.ErrNotFound) {
			return err
		}
		p, err = scanPayment(tx.QueryRow(ctx, `
			INSERT INTO payment.payments (reservation_id, event_id, organization_id, user_id, amount_minor, currency,
			                              provider, idempotency_key, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			RETURNING `+paymentColumns,
			n.ReservationID, n.EventID, n.OrganizationID, n.UserID, n.AmountMinor, n.Currency, n.Provider, n.IdempotencyKey, n.ExpiresAt))
		if err != nil {
			return err // payments_one_live_per_reservation_uq => ErrConflict: no double charge
		}
		return transition(ctx, tx, p.ID, nil, entities.StatusCreated, entities.SourceAPI, nil)
	})
	return p, err
}

func (r *PaymentRepository) AttachCheckout(ctx context.Context, id uuid.UUID, providerRef, checkoutURL string) (entities.Payment, error) {
	var p entities.Payment
	err := WithTx(ctx, r.pool, SystemScope, func(tx pgx.Tx) error {
		var err error
		p, err = scanPayment(tx.QueryRow(ctx, `
			UPDATE payment.payments
			   SET status = 'pending', provider_payment_ref = $2, provider_checkout_url = $3
			 WHERE id = $1 AND status = 'created'
			RETURNING `+paymentColumns, id, providerRef, checkoutURL))
		if err != nil {
			return err
		}
		from := entities.StatusCreated
		return transition(ctx, tx, id, &from, entities.StatusPending, entities.SourceAPI, nil)
	})
	return p, err
}

// -----------------------------------------------------------------------------
// Webhooks: store first, process asynchronously, replays are ignored
// -----------------------------------------------------------------------------

func (r *PaymentRepository) RecordWebhook(ctx context.Context, w entities.Webhook) (uuid.UUID, bool, error) {
	var id uuid.UUID
	err := r.pool.QueryRow(ctx, `
		INSERT INTO payment.gateway_webhooks (provider, provider_event_id, signature_valid, payload, status)
		VALUES ($1, $2, $3, $4, CASE WHEN $3 THEN 'received' ELSE 'ignored' END::payment.webhook_status)
		ON CONFLICT (provider, provider_event_id) DO NOTHING
		RETURNING id`, w.Provider, w.ProviderEventID, w.SignatureValid, w.Payload).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, nil // replayed delivery
	}
	return id, err == nil, Translate(err)
}

func (r *PaymentRepository) MarkWebhookProcessed(ctx context.Context, id uuid.UUID, status string, errMsg *string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE payment.gateway_webhooks
		   SET status = $2, error = $3, attempts = attempts + 1,
		       processed_at = CASE WHEN $2 IN ('processed', 'ignored') THEN now() END
		 WHERE id = $1`, id, status, errMsg)
	return Translate(err)
}

// -----------------------------------------------------------------------------
// Success: state, ledger and outbox in ONE transaction
// -----------------------------------------------------------------------------

func (r *PaymentRepository) MarkSucceeded(ctx context.Context, id uuid.UUID, src entities.Source, providerEventID *string) (entities.Payment, error) {
	var p entities.Payment
	err := WithTx(ctx, r.pool, SystemScope, func(tx pgx.Tx) error {
		var err error
		p, err = scanPayment(tx.QueryRow(ctx, `SELECT `+paymentColumns+` FROM payment.payments WHERE id = $1 FOR UPDATE`, id))
		if err != nil {
			return err
		}
		from := p.Status
		switch from {
		case entities.StatusSucceeded, entities.StatusPartiallyRefunded, entities.StatusRefunded:
			return nil // the redirect and the webhook both arrive: second one is a no-op
		case entities.StatusCreated, entities.StatusPending, entities.StatusExpired:
			// Expired still counts: the gateway took the money, so Ticketing
			// either confirms or answers with late_payment and we refund.
		default:
			return fmt.Errorf("%w: %s -> succeeded", entities.ErrIllegalTransition, from)
		}
		p, err = scanPayment(tx.QueryRow(ctx, `
			UPDATE payment.payments
			   SET status = 'succeeded', verified_at = now(), succeeded_at = now()
			 WHERE id = $1
			RETURNING `+paymentColumns, id))
		if err != nil {
			return err
		}
		if err := transition(ctx, tx, id, &from, entities.StatusSucceeded, src, providerEventID); err != nil {
			return err
		}
		if err := r.postCapture(ctx, tx, p); err != nil {
			return err
		}
		return Enqueue(ctx, tx, OutboxEvent{
			AggregateType: "payment", AggregateID: p.ID,
			EventType: "payment.payment.succeeded.v1", Subject: "payment.payment.succeeded",
			Payload: map[string]any{"payment_id": p.ID, "reservation_id": p.ReservationID, "event_id": p.EventID,
				"organization_id": p.OrganizationID, "amount_minor": p.AmountMinor, "currency": p.Currency},
		})
	})
	return p, err
}

// postCapture books the money:
//
//	debit  gateway_clearing    amount         (the gateway owes us)
//	credit organizer_payable   amount - fee   (we owe the organiser)
//	credit platform_revenue    fee            (our commission)
//
// The deferred trigger rejects the COMMIT if debits and credits differ.
func (r *PaymentRepository) postCapture(ctx context.Context, tx pgx.Tx, p entities.Payment) error {
	fee := p.AmountMinor * r.PlatformFeeBps / 10_000
	var txnID uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO payment.ledger_transactions (kind, payment_id, description)
		VALUES ('capture', $1, 'ticket sale') RETURNING id`, p.ID).Scan(&txnID); err != nil {
		return Translate(err)
	}
	lines := []struct {
		kind  string
		org   *uuid.UUID
		dir   string
		value int64
	}{
		{"gateway_clearing", nil, "debit", p.AmountMinor},
		{"organizer_payable", &p.OrganizationID, "credit", p.AmountMinor - fee},
		{"platform_revenue", nil, "credit", fee},
	}
	for _, l := range lines {
		if l.value == 0 {
			continue
		}
		accountID, err := ensureAccount(ctx, tx, l.kind, l.org, p.Currency)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO payment.ledger_entries (transaction_id, account_id, direction, amount_minor, currency)
			VALUES ($1, $2, $3, $4, $5)`, txnID, accountID, l.dir, l.value, p.Currency); err != nil {
			return Translate(err)
		}
	}
	return nil
}

// ensureAccount is get-or-create; ON CONFLICT DO NOTHING makes concurrent creators safe.
func ensureAccount(ctx context.Context, tx pgx.Tx, kind string, orgID *uuid.UUID, currency string) (uuid.UUID, error) {
	if _, err := tx.Exec(ctx, `
		INSERT INTO payment.ledger_accounts (kind, organization_id, currency) VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING`, kind, orgID, currency); err != nil {
		return uuid.Nil, Translate(err)
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT id FROM payment.ledger_accounts
		 WHERE kind = $1 AND organization_id IS NOT DISTINCT FROM $2 AND currency = $3`, kind, orgID, currency).Scan(&id)
	return id, Translate(err)
}

func (r *PaymentRepository) MarkFailed(ctx context.Context, id uuid.UUID, code, message string, src entities.Source) (entities.Payment, error) {
	var p entities.Payment
	err := WithTx(ctx, r.pool, SystemScope, func(tx pgx.Tx) error {
		var from entities.Status
		if err := tx.QueryRow(ctx, `SELECT status FROM payment.payments WHERE id = $1 FOR UPDATE`, id).Scan(&from); err != nil {
			return Translate(err)
		}
		if from != entities.StatusCreated && from != entities.StatusPending {
			return fmt.Errorf("%w: %s -> failed", entities.ErrIllegalTransition, from)
		}
		var err error
		p, err = scanPayment(tx.QueryRow(ctx, `
			UPDATE payment.payments SET status = 'failed', failure_code = $2, failure_message = $3
			 WHERE id = $1 RETURNING `+paymentColumns, id, code, message))
		if err != nil {
			return err
		}
		if err := transition(ctx, tx, id, &from, entities.StatusFailed, src, nil); err != nil {
			return err
		}
		return Enqueue(ctx, tx, OutboxEvent{
			AggregateType: "payment", AggregateID: id,
			EventType: "payment.payment.failed.v1", Subject: "payment.payment.failed",
			Payload: map[string]any{"payment_id": id, "reservation_id": p.ReservationID, "failure_code": code},
		})
	})
	return p, err
}

// -----------------------------------------------------------------------------
// Refunds
// -----------------------------------------------------------------------------

// RequestRefund reserves the amount immediately (refunded_minor), so two
// concurrent refund clicks can never return more than was paid.
func (r *PaymentRepository) RequestRefund(ctx context.Context, paymentID uuid.UUID, amount int64, reason string, requestedBy uuid.UUID, idempotencyKey string) (entities.Refund, error) {
	var rf entities.Refund
	err := WithTx(ctx, r.pool, Scope{UserID: requestedBy}, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT id, payment_id, amount_minor, currency, reason, status, created_at
			  FROM payment.refunds WHERE idempotency_key = $1`, idempotencyKey).
			Scan(&rf.ID, &rf.PaymentID, &rf.AmountMinor, &rf.Currency, &rf.Reason, &rf.Status, &rf.CreatedAt)
		if err == nil {
			return nil // replay
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		var status entities.Status
		var paid, refunded int64
		var currency string
		if err := tx.QueryRow(ctx, `
			SELECT status, amount_minor, refunded_minor, currency FROM payment.payments WHERE id = $1 FOR UPDATE`,
			paymentID).Scan(&status, &paid, &refunded, &currency); err != nil {
			return Translate(err)
		}
		if status != entities.StatusSucceeded && status != entities.StatusPartiallyRefunded {
			return entities.ErrNotRefundable
		}
		if amount <= 0 || refunded+amount > paid {
			return entities.ErrRefundTooLarge
		}
		newStatus := entities.StatusPartiallyRefunded
		if refunded+amount == paid {
			newStatus = entities.StatusRefunded
		}
		if _, err := tx.Exec(ctx, `
			UPDATE payment.payments SET refunded_minor = refunded_minor + $2, status = $3 WHERE id = $1`,
			paymentID, amount, newStatus); err != nil {
			return Translate(err)
		}
		if err := transition(ctx, tx, paymentID, &status, newStatus, entities.SourceAPI, nil); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO payment.refunds (payment_id, amount_minor, currency, reason, status, idempotency_key, requested_by)
			VALUES ($1, $2, $3, $4, 'pending', $5, $6)
			RETURNING id, payment_id, amount_minor, currency, reason, status, created_at`,
			paymentID, amount, currency, reason, idempotencyKey, requestedBy).
			Scan(&rf.ID, &rf.PaymentID, &rf.AmountMinor, &rf.Currency, &rf.Reason, &rf.Status, &rf.CreatedAt)
		if err != nil {
			return Translate(err)
		}
		return Enqueue(ctx, tx, OutboxEvent{
			AggregateType: "payment", AggregateID: paymentID,
			EventType: "payment.refund.requested.v1", Subject: "payment.refund.requested",
			Payload: map[string]any{"refund_id": rf.ID, "payment_id": paymentID, "amount_minor": amount, "currency": currency},
		})
	})
	return rf, err
}

// CompleteRefund runs when the gateway confirms the refund; only then is it booked.
func (r *PaymentRepository) CompleteRefund(ctx context.Context, refundID uuid.UUID, providerRef string) error {
	return WithTx(ctx, r.pool, SystemScope, func(tx pgx.Tx) error {
		var paymentID, orgID uuid.UUID
		var amount int64
		var currency string
		err := tx.QueryRow(ctx, `
			UPDATE payment.refunds r
			   SET status = 'succeeded', provider_refund_ref = $2, completed_at = now()
			  FROM payment.payments p
			 WHERE r.id = $1 AND r.status = 'pending' AND p.id = r.payment_id
			RETURNING r.payment_id, p.organization_id, r.amount_minor, r.currency`, refundID, providerRef).
			Scan(&paymentID, &orgID, &amount, &currency)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // already completed: idempotent
		}
		if err != nil {
			return Translate(err)
		}
		var txnID uuid.UUID
		if err := tx.QueryRow(ctx, `
			INSERT INTO payment.ledger_transactions (kind, payment_id, refund_id, description)
			VALUES ('refund', $1, $2, 'refund to attendee') RETURNING id`, paymentID, refundID).Scan(&txnID); err != nil {
			return Translate(err)
		}
		// debit organizer_payable (we owe the organiser less), credit gateway_clearing (money leaves)
		payable, err := ensureAccount(ctx, tx, "organizer_payable", &orgID, currency)
		if err != nil {
			return err
		}
		clearing, err := ensureAccount(ctx, tx, "gateway_clearing", nil, currency)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO payment.ledger_entries (transaction_id, account_id, direction, amount_minor, currency)
			VALUES ($1, $2, 'debit', $4, $5), ($1, $3, 'credit', $4, $5)`, txnID, payable, clearing, amount, currency)
		return Translate(err)
	})
}

// -----------------------------------------------------------------------------
// Reads and jobs
// -----------------------------------------------------------------------------

func (r *PaymentRepository) GetByID(ctx context.Context, id uuid.UUID) (entities.Payment, error) {
	return scanPayment(r.pool.QueryRow(ctx, `SELECT `+paymentColumns+` FROM payment.payments WHERE id = $1`, id))
}

func (r *PaymentRepository) ListForEvent(ctx context.Context, orgID, eventID uuid.UUID, limit int) ([]entities.Payment, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+paymentColumns+` FROM payment.payments
		 WHERE organization_id = $1 AND event_id = $2
		 ORDER BY created_at DESC LIMIT $3`, orgID, eventID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (entities.Payment, error) { return scanPayment(row) })
}

// Balances is derived from the ledger only, never from the payments table:
// the ledger is the financial source of truth.
func (r *PaymentRepository) Balances(ctx context.Context, orgID uuid.UUID) ([]entities.AccountBalance, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT a.kind, a.organization_id, a.currency,
		       coalesce(sum(CASE e.direction WHEN 'credit' THEN e.amount_minor ELSE -e.amount_minor END), 0)::bigint
		  FROM payment.ledger_accounts a
		  LEFT JOIN payment.ledger_entries e ON e.account_id = a.id
		 WHERE a.organization_id = $1
		 GROUP BY a.id
		 ORDER BY a.kind, a.currency`, orgID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (entities.AccountBalance, error) {
		var b entities.AccountBalance
		err := row.Scan(&b.Kind, &b.OrganizationID, &b.Currency, &b.BalanceMinor)
		return b, err
	})
}

func (r *PaymentRepository) ExpireStale(ctx context.Context, batch int) (int, error) {
	n := 0
	err := WithTx(ctx, r.pool, SystemScope, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			WITH due AS (
			    SELECT id, status FROM payment.payments
			     WHERE status IN ('created', 'pending') AND expires_at < now() - interval '15 minutes'
			     ORDER BY expires_at LIMIT $1
			     FOR UPDATE SKIP LOCKED
			)
			UPDATE payment.payments p SET status = 'expired'
			  FROM due WHERE p.id = due.id
			RETURNING p.id, due.status`, batch)
		if err != nil {
			return err
		}
		type row struct {
			id   uuid.UUID
			from entities.Status
		}
		expired, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
			var x row
			return x, r.Scan(&x.id, &x.from)
		})
		if err != nil {
			return err
		}
		for _, x := range expired {
			if err := transition(ctx, tx, x.id, &x.from, entities.StatusExpired, entities.SourceReconciliation, nil); err != nil {
				return err
			}
		}
		n = len(expired)
		return nil
	})
	return n, err
}
