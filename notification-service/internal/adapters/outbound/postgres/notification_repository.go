package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"notification-service/internal/application/ports/outbound"
	"notification-service/internal/domain/entities"
)

type NotificationRepository struct {
	pool        *pgxpool.Pool
	MaxAttempts int16
}

func NewNotificationRepository(pool *pgxpool.Pool) *NotificationRepository {
	return &NotificationRepository{pool: pool, MaxAttempts: 6}
}

var _ outbound.NotificationRepository = (*NotificationRepository)(nil)

// One statement decides and inserts: the row is written only if the
// recipient is not suppressed and the user has not opted out of the category
// (security and transactional cannot be switched off: a CHECK enforces it).
// The template revision is pinned at enqueue time, so editing a template
// never changes a message already in the queue.
const enqueueSQL = `
INSERT INTO notification.notifications
       (user_id, recipient_ciphertext, channel, category, template_key, template_revision, locale,
        variables, correlation_id, next_attempt_at)
SELECT $1, $2, $3, $4, t.key, t.revision, t.locale, $7, $8, now()
  FROM notification.templates t
 WHERE t.key = $5 AND t.channel = $3 AND t.locale = $6 AND t.is_active
   AND NOT EXISTS (SELECT 1 FROM notification.suppressions s
                    WHERE s.channel = $3 AND s.recipient_hash = $9)
   AND NOT EXISTS (SELECT 1 FROM notification.preferences p
                    WHERE p.user_id = $1 AND p.category = $4 AND p.channel = $3 AND NOT p.enabled)`

func (r *NotificationRepository) Enqueue(ctx context.Context, messageID string, o entities.Outgoing) (bool, error) {
	queued := false
	err := WithTx(ctx, r.pool, SystemScope, func(tx pgx.Tx) error {
		first, err := MarkProcessed(ctx, tx, "notification."+o.TemplateKey+"."+string(o.Channel), messageID)
		if err != nil || !first {
			return err
		}
		tag, err := tx.Exec(ctx, enqueueSQL, o.UserID, o.RecipientCiphertext, o.Channel, o.Category, o.TemplateKey,
			o.Locale, o.Variables, o.CorrelationID, o.RecipientHash)
		queued = err == nil && tag.RowsAffected() == 1
		return Translate(err)
	})
	return queued, err
}

func (r *NotificationRepository) ActiveTemplate(ctx context.Context, key string, ch entities.Channel, locale string) (entities.Template, error) {
	var t entities.Template
	err := r.pool.QueryRow(ctx, `
		SELECT key, revision, subject, body_html, body_text FROM notification.templates
		 WHERE key = $1 AND channel = $2 AND locale = $3 AND is_active`, key, ch, locale).
		Scan(&t.Key, &t.Revision, &t.Subject, &t.BodyHTML, &t.BodyText)
	return t, Translate(err)
}

// ClaimDue marks a batch as 'sending' so a crashed worker's batch is visible;
// a stale 'sending' row is picked up again after 5 minutes.
const claimSQL = `
WITH due AS (
    SELECT id, created_at FROM notification.notifications
     WHERE (status IN ('queued', 'failed') AND next_attempt_at <= now())
        OR (status = 'sending' AND next_attempt_at <= now() - interval '5 minutes')
     ORDER BY next_attempt_at
     LIMIT $1
     FOR UPDATE SKIP LOCKED
)
UPDATE notification.notifications n
   SET status = 'sending', attempts = n.attempts + 1, next_attempt_at = now()
  FROM due
 WHERE n.id = due.id AND n.created_at = due.created_at
RETURNING n.id, n.created_at, n.recipient_ciphertext, n.channel, n.template_key, n.template_revision,
          n.locale, n.variables, n.attempts`

func (r *NotificationRepository) ClaimDue(ctx context.Context, batch int) ([]entities.Delivery, error) {
	rows, err := r.pool.Query(ctx, claimSQL, batch)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (entities.Delivery, error) {
		var d entities.Delivery
		err := row.Scan(&d.ID, &d.CreatedAt, &d.RecipientCiphertext, &d.Channel, &d.TemplateKey, &d.TemplateRevision,
			&d.Locale, &d.Variables, &d.Attempts)
		return d, err
	})
}

// The partition key (created_at) is always in the WHERE so PostgreSQL only
// touches one monthly partition.
func (r *NotificationRepository) MarkSent(ctx context.Context, d entities.Delivery, provider, providerMessageID string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE notification.notifications
		   SET status = 'sent', provider = $3, provider_message_id = $4, sent_at = now(), last_error = NULL
		 WHERE id = $1 AND created_at = $2`, d.ID, d.CreatedAt, provider, providerMessageID)
	return Translate(err)
}

// Exponential backoff: 30s, 1m, 2m, 4m ... capped at 1h; give up after MaxAttempts.
func (r *NotificationRepository) MarkFailed(ctx context.Context, d entities.Delivery, errMsg string, permanent bool) error {
	backoff := min(30*time.Second<<max(d.Attempts-1, 0), time.Hour)
	status := "failed"
	if permanent || d.Attempts >= r.MaxAttempts {
		status = "bounced"
	}
	_, err := r.pool.Exec(ctx, `
		UPDATE notification.notifications
		   SET status = $3::notification.delivery_status, last_error = left($4, 1000),
		       next_attempt_at = CASE WHEN $3::notification.delivery_status = 'failed' THEN now() + make_interval(secs => $5) END
		 WHERE id = $1 AND created_at = $2`, d.ID, d.CreatedAt, status, errMsg, backoff.Seconds())
	return Translate(err)
}

func (r *NotificationRepository) MarkBounced(ctx context.Context, provider, providerMessageID string, ch entities.Channel, recipientHash []byte, hard bool) error {
	return WithTx(ctx, r.pool, SystemScope, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE notification.notifications SET status = 'bounced'
			 WHERE provider = $1 AND provider_message_id = $2`, provider, providerMessageID); err != nil {
			return err
		}
		if !hard {
			return nil
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO notification.suppressions (channel, recipient_hash, reason)
			VALUES ($1, $2, 'hard_bounce') ON CONFLICT DO NOTHING`, ch, recipientHash)
		return Translate(err)
	})
}

func (r *NotificationRepository) SetPreference(ctx context.Context, userID uuid.UUID, cat entities.Category, ch entities.Channel, enabled bool) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO notification.preferences (user_id, category, channel, enabled) VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, category, channel) DO UPDATE SET enabled = EXCLUDED.enabled, updated_at = now()`,
		userID, cat, ch, enabled)
	return Translate(err) // opting out of security mail => ErrInvariant (CHECK)
}

func (r *NotificationRepository) AddInboxItem(ctx context.Context, userID uuid.UUID, title, body string, linkPath *string) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO notification.inbox_items (user_id, title, body, link_path) VALUES ($1, $2, $3, $4)`,
		userID, title, body, linkPath)
	return Translate(err)
}

func (r *NotificationRepository) ListInbox(ctx context.Context, userID uuid.UUID, unreadOnly bool, limit int) ([]entities.InboxItem, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, title, body, link_path, read_at, created_at FROM notification.inbox_items
		 WHERE user_id = $1 AND (NOT $2 OR read_at IS NULL)
		 ORDER BY created_at DESC LIMIT $3`, userID, unreadOnly, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (entities.InboxItem, error) {
		var i entities.InboxItem
		err := row.Scan(&i.ID, &i.Title, &i.Body, &i.LinkPath, &i.ReadAt, &i.CreatedAt)
		return i, err
	})
}

// The user_id filter means a user can only mark their own items.
func (r *NotificationRepository) MarkInboxRead(ctx context.Context, userID uuid.UUID, ids []uuid.UUID) (int64, error) {
	if len(ids) == 0 {
		return 0, errors.New("no ids")
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE notification.inbox_items SET read_at = now()
		 WHERE user_id = $1 AND id = ANY($2) AND read_at IS NULL`, userID, ids)
	return tag.RowsAffected(), Translate(err)
}
