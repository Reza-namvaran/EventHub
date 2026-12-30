-- =============================================================================
-- EventHub :: shared building blocks
-- Run this FIRST in EVERY service database (identity, org, event, ticketing,
-- payment, notification, audit). Each service owns its own database; nothing
-- here is shared at runtime, it is only shared as a migration template.
--
-- Target: PostgreSQL 18+ (native uuidv7()).
-- =============================================================================

CREATE EXTENSION IF NOT EXISTS citext;     -- case-insensitive email / slug
CREATE EXTENSION IF NOT EXISTS pgcrypto;   -- digest() for hashing in maintenance jobs

CREATE SCHEMA IF NOT EXISTS infra;

-- -----------------------------------------------------------------------------
-- updated_at + optimistic-locking version bump.
-- The application updates with: UPDATE ... WHERE id = $1 AND version = $2
-- and treats 0 rows affected as a concurrent-modification conflict (HTTP 409).
-- -----------------------------------------------------------------------------
CREATE OR REPLACE FUNCTION infra.touch_row() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at := now();
    NEW.version    := OLD.version + 1;
    RETURN NEW;
END $$;

-- Append-only guard for ledgers, histories and audit tables.
CREATE OR REPLACE FUNCTION infra.forbid_mutation() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'table %.% is append-only', TG_TABLE_SCHEMA, TG_TABLE_NAME
        USING ERRCODE = 'insufficient_privilege';
END $$;

-- -----------------------------------------------------------------------------
-- Transactional outbox: domain events are written in the SAME transaction as
-- the state change, then relayed to NATS JetStream (Nats-Msg-Id = id, so the
-- broker de-duplicates re-sends). Guarantees no lost or phantom events.
-- -----------------------------------------------------------------------------
CREATE TABLE infra.outbox_events (
    id              uuid        PRIMARY KEY DEFAULT uuidv7(),
    aggregate_type  text        NOT NULL,                 -- e.g. 'reservation'
    aggregate_id    uuid        NOT NULL,
    event_type      text        NOT NULL,                 -- e.g. 'ticketing.reservation.confirmed.v1'
    subject         text        NOT NULL,                 -- NATS subject
    payload         jsonb       NOT NULL,
    headers         jsonb       NOT NULL DEFAULT '{}',    -- traceparent, org id, schema version
    occurred_at     timestamptz NOT NULL DEFAULT now(),
    published_at    timestamptz,
    publish_attempts integer    NOT NULL DEFAULT 0
);
CREATE INDEX outbox_unpublished_idx
    ON infra.outbox_events (occurred_at) WHERE published_at IS NULL;

-- -----------------------------------------------------------------------------
-- Inbox: idempotent consumers. Insert (consumer, message_id) in the same
-- transaction as the side effect; a duplicate delivery hits the PK and is skipped.
-- -----------------------------------------------------------------------------
CREATE TABLE infra.inbox_messages (
    consumer      text        NOT NULL,
    message_id    text        NOT NULL,     -- Nats-Msg-Id
    received_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (consumer, message_id)
);

-- -----------------------------------------------------------------------------
-- HTTP Idempotency-Key store for unsafe endpoints (reserve, pay, refund, check-in).
-- Redis serves the hot path; this table is the durable source of truth.
-- -----------------------------------------------------------------------------
CREATE TABLE infra.idempotency_keys (
    scope          text        NOT NULL,     -- e.g. 'POST /v1/reservations'
    principal_id   uuid        NOT NULL,     -- user or service account
    key            text        NOT NULL CHECK (length(key) BETWEEN 8 AND 128),
    request_hash   bytea       NOT NULL,     -- SHA-256 of canonical request
    status_code    smallint,
    response_body  jsonb,
    locked_until   timestamptz,              -- in-flight marker
    created_at     timestamptz NOT NULL DEFAULT now(),
    expires_at     timestamptz NOT NULL DEFAULT now() + interval '24 hours',
    PRIMARY KEY (scope, principal_id, key)
);
CREATE INDEX idempotency_expiry_idx ON infra.idempotency_keys (expires_at);
