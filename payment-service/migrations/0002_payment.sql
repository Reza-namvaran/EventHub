-- =============================================================================
-- EventHub :: Payment service  (database: payment_db)
--
-- PCI scope reduction: card data NEVER touches EventHub. The attendee is
-- redirected to the gateway's hosted page; only the gateway's opaque
-- references are stored. A payment is "succeeded" only after a server-side
-- verification call to the gateway (or a signature-verified webhook), never on
-- the strength of the browser redirect.
--
-- Money is recorded twice, on purpose:
--   payments / refunds  -> operational state machine
--   ledger_*            -> immutable double-entry ledger (source for finance,
--                          reconciliation and organiser payouts)
-- =============================================================================

CREATE SCHEMA payment;

CREATE TYPE payment.payment_status AS ENUM (
    'created', 'pending', 'succeeded', 'failed', 'cancelled', 'expired', 'partially_refunded', 'refunded'
);

CREATE TABLE payment.payments (
    id                      uuid        PRIMARY KEY DEFAULT uuidv7(),
    reservation_id          uuid        NOT NULL,              -- -> ticketing.reservations (logical)
    event_id                uuid        NOT NULL,
    organization_id         uuid        NOT NULL,
    user_id                 uuid        NOT NULL,
    amount_minor            bigint      NOT NULL CHECK (amount_minor > 0),
    refunded_minor          bigint      NOT NULL DEFAULT 0 CHECK (refunded_minor >= 0),
    currency                char(3)     NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    status                  payment.payment_status NOT NULL DEFAULT 'created',
    provider                text        NOT NULL,              -- gateway adapter key
    provider_payment_ref    text,                              -- gateway's authority / intent id
    provider_checkout_url   text,
    idempotency_key         text        NOT NULL UNIQUE,       -- also sent to the gateway
    failure_code            text,
    failure_message         text,
    expires_at              timestamptz NOT NULL,              -- aligned with reservation hold
    verified_at             timestamptz,                       -- server-side verification moment
    succeeded_at            timestamptz,
    created_at              timestamptz NOT NULL DEFAULT now(),
    updated_at              timestamptz NOT NULL DEFAULT now(),
    version                 integer     NOT NULL DEFAULT 1,
    UNIQUE (provider, provider_payment_ref),
    CHECK (refunded_minor <= amount_minor),
    CHECK (status NOT IN ('succeeded', 'partially_refunded', 'refunded') OR (succeeded_at IS NOT NULL AND verified_at IS NOT NULL)),
    CHECK (status <> 'refunded' OR refunded_minor = amount_minor),
    CHECK (status <> 'failed'   OR failure_code IS NOT NULL)
);
-- at most one live payment per reservation (no double charge)
CREATE UNIQUE INDEX payments_one_live_per_reservation_uq
    ON payment.payments (reservation_id) WHERE status IN ('created', 'pending', 'succeeded', 'partially_refunded');
CREATE INDEX payments_org_time_idx    ON payment.payments (organization_id, created_at DESC);
CREATE INDEX payments_event_idx       ON payment.payments (event_id, status);
CREATE INDEX payments_user_idx        ON payment.payments (user_id, created_at DESC);
CREATE INDEX payments_reconcile_idx   ON payment.payments (expires_at) WHERE status IN ('created', 'pending');
CREATE TRIGGER payments_touch BEFORE UPDATE ON payment.payments FOR EACH ROW EXECUTE FUNCTION infra.touch_row();

-- Every state transition, partitioned monthly (pg_partman manages partitions).
CREATE TYPE payment.transition_source AS ENUM ('api', 'redirect', 'webhook', 'reconciliation', 'admin');

CREATE TABLE payment.payment_transitions (
    id                 uuid        NOT NULL DEFAULT uuidv7(),
    payment_id         uuid        NOT NULL REFERENCES payment.payments (id),
    from_status        payment.payment_status,
    to_status          payment.payment_status NOT NULL,
    source             payment.transition_source NOT NULL,
    provider_event_id  text,
    details            jsonb       NOT NULL DEFAULT '{}',      -- redacted gateway response
    occurred_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (id, occurred_at)
) PARTITION BY RANGE (occurred_at);
CREATE TABLE payment.payment_transitions_default PARTITION OF payment.payment_transitions DEFAULT;
CREATE INDEX payment_transitions_payment_idx ON payment.payment_transitions (payment_id, occurred_at);
CREATE TRIGGER payment_transitions_append_only BEFORE UPDATE OR DELETE ON payment.payment_transitions
    FOR EACH ROW EXECUTE FUNCTION infra.forbid_mutation();

-- Raw inbound gateway callbacks: stored first, processed asynchronously.
CREATE TYPE payment.webhook_status AS ENUM ('received', 'processed', 'ignored', 'failed');

CREATE TABLE payment.gateway_webhooks (
    id                 uuid        PRIMARY KEY DEFAULT uuidv7(),
    provider           text        NOT NULL,
    provider_event_id  text        NOT NULL,
    signature_valid    boolean     NOT NULL,
    payload            jsonb       NOT NULL,                   -- redacted: no PAN, CVV or full names
    status             payment.webhook_status NOT NULL DEFAULT 'received',
    attempts           integer     NOT NULL DEFAULT 0,
    error              text,
    received_at        timestamptz NOT NULL DEFAULT now(),
    processed_at       timestamptz,
    UNIQUE (provider, provider_event_id)                        -- replay protection
);
CREATE INDEX gateway_webhooks_pending_idx ON payment.gateway_webhooks (received_at) WHERE status IN ('received', 'failed');

CREATE TYPE payment.refund_reason AS ENUM ('event_cancelled', 'attendee_request', 'duplicate', 'fraud', 'late_payment', 'other');
CREATE TYPE payment.refund_status AS ENUM ('requested', 'pending', 'succeeded', 'failed');

CREATE TABLE payment.refunds (
    id                   uuid        PRIMARY KEY DEFAULT uuidv7(),
    payment_id           uuid        NOT NULL REFERENCES payment.payments (id),
    amount_minor         bigint      NOT NULL CHECK (amount_minor > 0),
    currency             char(3)     NOT NULL,
    reason               payment.refund_reason NOT NULL,
    status               payment.refund_status NOT NULL DEFAULT 'requested',
    provider_refund_ref  text,
    idempotency_key      text        NOT NULL UNIQUE,
    requested_by         uuid        NOT NULL,                  -- user or system actor
    note                 text,
    created_at           timestamptz NOT NULL DEFAULT now(),
    completed_at         timestamptz,
    updated_at           timestamptz NOT NULL DEFAULT now(),
    version              integer     NOT NULL DEFAULT 1,
    CHECK (status <> 'succeeded' OR completed_at IS NOT NULL)
);
CREATE INDEX refunds_payment_idx ON payment.refunds (payment_id);
CREATE TRIGGER refunds_touch BEFORE UPDATE ON payment.refunds FOR EACH ROW EXECUTE FUNCTION infra.touch_row();

-- -----------------------------------------------------------------------------
-- Double-entry ledger. Immutable; corrections are reversing transactions.
-- -----------------------------------------------------------------------------
CREATE TYPE payment.ledger_account_kind AS ENUM ('gateway_clearing', 'platform_revenue', 'organizer_payable', 'refunds_payable', 'gateway_fees');

CREATE TABLE payment.ledger_accounts (
    id               uuid        PRIMARY KEY DEFAULT uuidv7(),
    kind             payment.ledger_account_kind NOT NULL,
    organization_id  uuid,                                      -- set for organizer_payable
    currency         char(3)     NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    UNIQUE NULLS NOT DISTINCT (kind, organization_id, currency),
    CHECK ((kind = 'organizer_payable') = (organization_id IS NOT NULL))
);

CREATE TYPE payment.ledger_txn_kind AS ENUM ('capture', 'refund', 'platform_fee', 'gateway_fee', 'payout', 'adjustment');

CREATE TABLE payment.ledger_transactions (
    id           uuid        PRIMARY KEY DEFAULT uuidv7(),
    kind         payment.ledger_txn_kind NOT NULL,
    payment_id   uuid        REFERENCES payment.payments (id),
    refund_id    uuid        REFERENCES payment.refunds (id),
    reverses_id  uuid        REFERENCES payment.ledger_transactions (id),
    description  text        NOT NULL,
    occurred_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ledger_transactions_payment_idx ON payment.ledger_transactions (payment_id);

CREATE TYPE payment.entry_direction AS ENUM ('debit', 'credit');

CREATE TABLE payment.ledger_entries (
    id              uuid        PRIMARY KEY DEFAULT uuidv7(),
    transaction_id  uuid        NOT NULL REFERENCES payment.ledger_transactions (id),
    account_id      uuid        NOT NULL REFERENCES payment.ledger_accounts (id),
    direction       payment.entry_direction NOT NULL,
    amount_minor    bigint      NOT NULL CHECK (amount_minor > 0),
    currency        char(3)     NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ledger_entries_txn_idx     ON payment.ledger_entries (transaction_id);
CREATE INDEX ledger_entries_account_idx ON payment.ledger_entries (account_id, created_at);

CREATE TRIGGER ledger_transactions_append_only BEFORE UPDATE OR DELETE ON payment.ledger_transactions
    FOR EACH ROW EXECUTE FUNCTION infra.forbid_mutation();
CREATE TRIGGER ledger_entries_append_only BEFORE UPDATE OR DELETE ON payment.ledger_entries
    FOR EACH ROW EXECUTE FUNCTION infra.forbid_mutation();

-- Debits must equal credits per transaction and currency, checked at COMMIT.
CREATE OR REPLACE FUNCTION payment.assert_balanced() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE imbalance bigint;
BEGIN
    SELECT coalesce(sum(CASE direction WHEN 'debit' THEN amount_minor ELSE -amount_minor END), 0)
      INTO imbalance
      FROM payment.ledger_entries
     WHERE transaction_id = NEW.transaction_id AND currency = NEW.currency;
    IF imbalance <> 0 THEN
        RAISE EXCEPTION 'ledger transaction % is unbalanced by % %', NEW.transaction_id, imbalance, NEW.currency
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NULL;
END $$;

CREATE CONSTRAINT TRIGGER ledger_entries_balanced
    AFTER INSERT ON payment.ledger_entries
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION payment.assert_balanced();

DO $$ BEGIN CREATE ROLE payment_app NOLOGIN; EXCEPTION WHEN duplicate_object THEN NULL; END $$;
GRANT USAGE ON SCHEMA payment, infra TO payment_app;
GRANT SELECT, INSERT, UPDATE ON ALL TABLES IN SCHEMA payment TO payment_app;
REVOKE UPDATE ON payment.ledger_transactions, payment.ledger_entries, payment.payment_transitions FROM payment_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA infra TO payment_app;
