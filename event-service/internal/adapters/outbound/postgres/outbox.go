package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// OutboxEvent is a domain event written in the same transaction as the state
// change that caused it (transactional outbox pattern).
type OutboxEvent struct {
	AggregateType string
	AggregateID   uuid.UUID
	EventType     string // e.g. "ticketing.reservation.confirmed.v1"
	Subject       string // NATS subject
	Payload       any
	Headers       map[string]string
}

const insertOutboxSQL = `
INSERT INTO infra.outbox_events (aggregate_type, aggregate_id, event_type, subject, payload, headers)
VALUES ($1, $2, $3, $4, $5, $6)`

// Enqueue must be called with the SAME tx as the business change.
func Enqueue(ctx context.Context, tx pgx.Tx, ev OutboxEvent) error {
	payload, err := json.Marshal(ev.Payload)
	if err != nil {
		return fmt.Errorf("marshal outbox payload: %w", err)
	}
	headers, err := json.Marshal(ev.Headers)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, insertOutboxSQL, ev.AggregateType, ev.AggregateID, ev.EventType, ev.Subject, payload, headers)
	return Translate(err)
}

// Publisher is the port to the message broker (NATS JetStream adapter in production).
type Publisher interface {
	// Publish must use msgID as the Nats-Msg-Id header so the broker drops re-sends.
	Publish(ctx context.Context, subject, msgID string, payload []byte, headers map[string]string) error
}

// Claim a batch of unpublished events. SKIP LOCKED lets several relay
// replicas run at once without publishing the same row twice concurrently.
const claimOutboxSQL = `
SELECT id, subject, payload, headers
FROM infra.outbox_events
WHERE published_at IS NULL
ORDER BY occurred_at
LIMIT $1
FOR UPDATE SKIP LOCKED`

const markPublishedSQL = `
UPDATE infra.outbox_events
SET published_at = now(), publish_attempts = publish_attempts + 1
WHERE id = ANY($1)`

// RelayOnce publishes up to batch events and returns how many were sent.
// Delivery is at-least-once; consumers de-duplicate with the inbox table.
func RelayOnce(ctx context.Context, pool *pgxpool.Pool, pub Publisher, batch int) (int, error) {
	sent := 0
	err := WithTx(ctx, pool, SystemScope, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, claimOutboxSQL, batch)
		if err != nil {
			return err
		}
		type msg struct {
			id      uuid.UUID
			subject string
			payload []byte
			headers map[string]string
		}
		msgs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (msg, error) {
			var m msg
			err := r.Scan(&m.id, &m.subject, &m.payload, &m.headers)
			return m, err
		})
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, 0, len(msgs))
		for _, m := range msgs {
			if err := pub.Publish(ctx, m.subject, m.id.String(), m.payload, m.headers); err != nil {
				break // publish the prefix that succeeded; the rest is retried next tick
			}
			ids = append(ids, m.id)
		}
		if len(ids) == 0 {
			return nil
		}
		_, err = tx.Exec(ctx, markPublishedSQL, ids)
		sent = len(ids)
		return err
	})
	return sent, err
}

// PurgePublished deletes relayed events older than the retention window.
func PurgePublished(ctx context.Context, q Querier, olderThan time.Duration) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM infra.outbox_events WHERE published_at < now() - make_interval(secs => $1)`, olderThan.Seconds())
	return tag.RowsAffected(), err
}

// MarkProcessed records that consumer handled messageID. It returns false if
// the message was already processed, in which case the caller skips the side
// effect. Call it inside the same tx as the side effect.
func MarkProcessed(ctx context.Context, tx pgx.Tx, consumer, messageID string) (bool, error) {
	tag, err := tx.Exec(ctx, `
		INSERT INTO infra.inbox_messages (consumer, message_id) VALUES ($1, $2)
		ON CONFLICT DO NOTHING`, consumer, messageID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}
