-- =============================================================================
-- EventHub :: Notification service  (database: notification_db)
--
-- Consumes domain events (registration confirmed, event cancelled, invitation
-- created, ...) and delivers email / SMS / push / in-app messages.
-- Secrets (reset links, OTPs, invitation tokens) are injected at render time
-- and NEVER persisted in notifications.variables.
-- =============================================================================

CREATE SCHEMA notification;

CREATE TYPE notification.channel  AS ENUM ('email', 'sms', 'push', 'in_app');
CREATE TYPE notification.category AS ENUM ('security', 'transactional', 'event_update', 'marketing');

CREATE TABLE notification.templates (
    id            uuid        PRIMARY KEY DEFAULT uuidv7(),
    key           text        NOT NULL CHECK (key ~ '^[a-z0-9_.]+$'),   -- e.g. 'ticket.issued'
    channel       notification.channel  NOT NULL,
    category      notification.category NOT NULL,
    locale        text        NOT NULL,
    revision      integer     NOT NULL CHECK (revision > 0),
    subject       text,
    body_html     text,
    body_text     text        NOT NULL,
    is_active     boolean     NOT NULL DEFAULT false,
    created_by    uuid        NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (key, channel, locale, revision),
    CHECK (channel <> 'email' OR subject IS NOT NULL)
);
CREATE UNIQUE INDEX templates_one_active_uq ON notification.templates (key, channel, locale) WHERE is_active;

CREATE TABLE notification.preferences (
    user_id     uuid        NOT NULL,                        -- -> identity.users (logical)
    category    notification.category NOT NULL,
    channel     notification.channel  NOT NULL,
    enabled     boolean     NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, category, channel),
    CHECK (enabled OR category NOT IN ('security', 'transactional'))   -- cannot opt out of receipts / security
);

-- Push / in-app device registrations.
CREATE TABLE notification.devices (
    id              uuid        PRIMARY KEY DEFAULT uuidv7(),
    user_id         uuid        NOT NULL,
    platform        text        NOT NULL CHECK (platform IN ('ios', 'android', 'web')),
    token_ciphertext bytea      NOT NULL,
    token_hash      bytea       NOT NULL UNIQUE,
    last_seen_at    timestamptz NOT NULL DEFAULT now(),
    revoked_at      timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX devices_user_idx ON notification.devices (user_id) WHERE revoked_at IS NULL;

CREATE TYPE notification.delivery_status AS ENUM ('queued', 'sending', 'sent', 'delivered', 'opened', 'bounced', 'failed', 'suppressed');

-- High-volume, time-series: partitioned monthly, old partitions dropped by retention policy.
CREATE TABLE notification.notifications (
    id                    uuid        NOT NULL DEFAULT uuidv7(),
    created_at            timestamptz NOT NULL DEFAULT now(),
    user_id               uuid,
    recipient_ciphertext  bytea       NOT NULL,              -- email / phone, encrypted
    channel               notification.channel  NOT NULL,
    category              notification.category NOT NULL,
    template_key          text        NOT NULL,
    template_revision     integer     NOT NULL,
    locale                text        NOT NULL,
    variables             jsonb       NOT NULL DEFAULT '{}', -- non-secret render vars only
    correlation_id        text        NOT NULL,              -- source domain event id
    status                notification.delivery_status NOT NULL DEFAULT 'queued',
    provider              text,
    provider_message_id   text,
    attempts              smallint    NOT NULL DEFAULT 0,
    next_attempt_at       timestamptz,
    last_error            text,
    sent_at               timestamptz,
    delivered_at          timestamptz,
    PRIMARY KEY (id, created_at)
) PARTITION BY RANGE (created_at);
CREATE TABLE notification.notifications_default PARTITION OF notification.notifications DEFAULT;
CREATE INDEX notifications_retry_idx ON notification.notifications (next_attempt_at) WHERE status IN ('queued', 'failed');
CREATE INDEX notifications_user_idx  ON notification.notifications (user_id, created_at DESC);
CREATE INDEX notifications_provider_idx ON notification.notifications (provider, provider_message_id);

-- In-app inbox (bell icon).
CREATE TABLE notification.inbox_items (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    user_id     uuid        NOT NULL,
    title       text        NOT NULL,
    body        text        NOT NULL,
    link_path   text        CHECK (link_path ~ '^/'),        -- relative only: no open redirect
    read_at     timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX inbox_items_unread_idx ON notification.inbox_items (user_id, created_at DESC) WHERE read_at IS NULL;

-- Hard bounces / complaints: never send again.
CREATE TABLE notification.suppressions (
    channel          notification.channel NOT NULL,
    recipient_hash   bytea       NOT NULL,                   -- HMAC of normalised address
    reason           text        NOT NULL CHECK (reason IN ('hard_bounce', 'complaint', 'unsubscribed', 'manual')),
    created_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (channel, recipient_hash)
);
