-- =============================================================================
-- EventHub :: Ticketing service  (database: ticketing_db)
--
-- The consistency-critical core: inventory, reservations (checkout holds),
-- registrations, tickets, check-in and exports.
--
-- Oversell protection is enforced by the DATABASE, not the application:
--   UPDATE ticketing.ticket_types
--      SET quantity_reserved = quantity_reserved + $n
--    WHERE id = $id AND status = 'on_sale'
--      AND (quantity_total IS NULL OR quantity_sold + quantity_reserved + $n <= quantity_total);
--   -- same guarded UPDATE on ticketing.event_inventory (event-wide capacity)
-- 0 rows affected => sold out. The CHECK constraints below are the last line
-- of defence even if application code is wrong.
--
-- Shard key (Citus / app-level sharding when one primary is not enough): event_id.
-- Every hot table therefore carries event_id and organization_id.
-- =============================================================================

CREATE SCHEMA ticketing;

-- -----------------------------------------------------------------------------
-- Local read model of events, fed from event.* outbox events. Lets ticketing
-- validate sales windows without a synchronous call to the event service.
-- -----------------------------------------------------------------------------
CREATE TABLE ticketing.event_projection (
    event_id                uuid        PRIMARY KEY,
    organization_id         uuid        NOT NULL,
    title                   text        NOT NULL,
    status                  text        NOT NULL,      -- mirrors event.event_status
    visibility              text        NOT NULL,
    starts_at               timestamptz NOT NULL,
    ends_at                 timestamptz NOT NULL,
    time_zone               text        NOT NULL,
    registration_opens_at   timestamptz,
    registration_closes_at  timestamptz,
    source_version          integer     NOT NULL,      -- drop out-of-order messages: apply only if newer
    synced_at               timestamptz NOT NULL DEFAULT now(),
    UNIQUE (event_id, organization_id)
);

-- Event-wide capacity counter (across all ticket types).
CREATE TABLE ticketing.event_inventory (
    event_id    uuid        PRIMARY KEY REFERENCES ticketing.event_projection (event_id),
    capacity    integer     NOT NULL CHECK (capacity > 0),
    reserved    integer     NOT NULL DEFAULT 0 CHECK (reserved >= 0),
    sold        integer     NOT NULL DEFAULT 0 CHECK (sold >= 0),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    version     integer     NOT NULL DEFAULT 1,
    CONSTRAINT event_inventory_no_oversell CHECK (reserved + sold <= capacity)
);
CREATE TRIGGER event_inventory_touch BEFORE UPDATE ON ticketing.event_inventory FOR EACH ROW EXECUTE FUNCTION infra.touch_row();

CREATE TYPE ticketing.ticket_kind        AS ENUM ('free', 'general', 'early_bird', 'vip', 'group', 'complimentary');
CREATE TYPE ticketing.ticket_type_status AS ENUM ('draft', 'on_sale', 'paused', 'archived');

CREATE TABLE ticketing.ticket_types (
    id                 uuid        PRIMARY KEY DEFAULT uuidv7(),
    event_id           uuid        NOT NULL,
    organization_id    uuid        NOT NULL,
    name               text        NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
    description        text        CHECK (length(description) <= 1000),
    kind               ticketing.ticket_kind        NOT NULL,
    status             ticketing.ticket_type_status NOT NULL DEFAULT 'draft',
    price_minor        bigint      NOT NULL CHECK (price_minor >= 0),     -- minor units, never float
    currency           char(3)     NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    quantity_total     integer     CHECK (quantity_total > 0),           -- NULL = bounded by event capacity only
    quantity_reserved  integer     NOT NULL DEFAULT 0 CHECK (quantity_reserved >= 0),
    quantity_sold      integer     NOT NULL DEFAULT 0 CHECK (quantity_sold >= 0),
    min_per_order      smallint    NOT NULL DEFAULT 1,
    max_per_order      smallint    NOT NULL DEFAULT 10,
    max_per_user       smallint,                                          -- anti-scalping cap across orders
    sales_start_at     timestamptz,
    sales_end_at       timestamptz,
    is_hidden          boolean     NOT NULL DEFAULT false,                -- unlocked by access code
    sort_order         integer     NOT NULL DEFAULT 0,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    deleted_at         timestamptz,
    version            integer     NOT NULL DEFAULT 1,

    FOREIGN KEY (event_id, organization_id) REFERENCES ticketing.event_projection (event_id, organization_id),
    UNIQUE (id, event_id),
    CONSTRAINT ticket_types_no_oversell CHECK (quantity_total IS NULL OR quantity_reserved + quantity_sold <= quantity_total),
    CHECK ((kind IN ('free', 'complimentary')) = (price_minor = 0)),
    CHECK (min_per_order >= 1 AND max_per_order >= min_per_order),
    CHECK (max_per_user IS NULL OR max_per_user >= min_per_order),
    CHECK (sales_start_at IS NULL OR sales_end_at IS NULL OR sales_start_at < sales_end_at)
);
CREATE UNIQUE INDEX ticket_types_event_name_uq ON ticketing.ticket_types (event_id, name) WHERE deleted_at IS NULL;
CREATE INDEX ticket_types_event_idx ON ticketing.ticket_types (event_id, sort_order) WHERE deleted_at IS NULL;
CREATE TRIGGER ticket_types_touch BEFORE UPDATE ON ticketing.ticket_types FOR EACH ROW EXECUTE FUNCTION infra.touch_row();

-- -----------------------------------------------------------------------------
-- Reservation = the order / checkout hold. Holds inventory until expires_at,
-- then a sweeper (SELECT ... FOR UPDATE SKIP LOCKED) releases it.
-- -----------------------------------------------------------------------------
CREATE TYPE ticketing.reservation_status AS ENUM ('pending_payment', 'confirmed', 'expired', 'cancelled', 'payment_failed');

CREATE TABLE ticketing.reservations (
    id               uuid        PRIMARY KEY DEFAULT uuidv7(),
    event_id         uuid        NOT NULL REFERENCES ticketing.event_projection (event_id),
    organization_id  uuid        NOT NULL,
    user_id          uuid        NOT NULL,                          -- -> identity.users (logical)
    holder_name      text        NOT NULL CHECK (length(holder_name) BETWEEN 1 AND 120),  -- printed on the tickets
    status           ticketing.reservation_status NOT NULL DEFAULT 'pending_payment',
    currency         char(3)     NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    subtotal_minor   bigint      NOT NULL CHECK (subtotal_minor >= 0),
    fees_minor       bigint      NOT NULL DEFAULT 0 CHECK (fees_minor >= 0),
    total_minor      bigint      NOT NULL,
    payment_id       uuid,                                          -- -> payment.payments (logical)
    idempotency_key  text        NOT NULL,
    access_code_id   uuid,                                          -- -> event.event_access_codes (logical)
    expires_at       timestamptz NOT NULL,
    confirmed_at     timestamptz,
    cancelled_at     timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    version          integer     NOT NULL DEFAULT 1,
    UNIQUE (id, event_id),
    UNIQUE (user_id, idempotency_key),                              -- double-click / retry safe
    CHECK (total_minor = subtotal_minor + fees_minor),
    CHECK (status <> 'confirmed' OR confirmed_at IS NOT NULL),
    CHECK (status <> 'confirmed' OR total_minor = 0 OR payment_id IS NOT NULL)
);
-- one open checkout per user per event (stops hold-hoarding bots)
CREATE UNIQUE INDEX reservations_one_open_uq ON ticketing.reservations (event_id, user_id) WHERE status = 'pending_payment';
CREATE INDEX reservations_expiry_idx  ON ticketing.reservations (expires_at) WHERE status = 'pending_payment';
CREATE INDEX reservations_user_idx    ON ticketing.reservations (user_id, created_at DESC);
CREATE INDEX reservations_payment_idx ON ticketing.reservations (payment_id) WHERE payment_id IS NOT NULL;
CREATE TRIGGER reservations_touch BEFORE UPDATE ON ticketing.reservations FOR EACH ROW EXECUTE FUNCTION infra.touch_row();

CREATE TABLE ticketing.reservation_items (
    reservation_id    uuid     NOT NULL,
    event_id          uuid     NOT NULL,
    ticket_type_id    uuid     NOT NULL,
    quantity          smallint NOT NULL CHECK (quantity > 0),
    unit_price_minor  bigint   NOT NULL CHECK (unit_price_minor >= 0),   -- price snapshot at reservation time
    PRIMARY KEY (reservation_id, ticket_type_id),
    FOREIGN KEY (reservation_id, event_id) REFERENCES ticketing.reservations (id, event_id) ON DELETE CASCADE,
    FOREIGN KEY (ticket_type_id, event_id) REFERENCES ticketing.ticket_types (id, event_id)
);
CREATE INDEX reservation_items_ticket_type_idx ON ticketing.reservation_items (ticket_type_id);

-- -----------------------------------------------------------------------------
-- Registration = confirmed participation, created exactly once per reservation.
-- -----------------------------------------------------------------------------
CREATE TYPE ticketing.registration_status AS ENUM ('confirmed', 'cancelled', 'refunded');

CREATE TABLE ticketing.registrations (
    id               uuid        PRIMARY KEY DEFAULT uuidv7(),
    reservation_id   uuid        NOT NULL UNIQUE,
    event_id         uuid        NOT NULL,
    organization_id  uuid        NOT NULL,
    user_id          uuid        NOT NULL,
    status           ticketing.registration_status NOT NULL DEFAULT 'confirmed',
    confirmed_at     timestamptz NOT NULL DEFAULT now(),
    cancelled_at     timestamptz,
    cancel_reason    text,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    version          integer     NOT NULL DEFAULT 1,
    FOREIGN KEY (reservation_id, event_id) REFERENCES ticketing.reservations (id, event_id),
    UNIQUE (id, event_id),
    CHECK (status = 'confirmed' OR cancelled_at IS NOT NULL)
);
-- Product policy "no duplicate registrations": one active registration per user per event.
-- Drop this index if multiple separate orders per user are allowed (max_per_user still caps).
CREATE UNIQUE INDEX registrations_one_active_uq ON ticketing.registrations (event_id, user_id) WHERE status = 'confirmed';
CREATE INDEX registrations_event_idx ON ticketing.registrations (event_id, confirmed_at);
CREATE INDEX registrations_user_idx  ON ticketing.registrations (user_id, confirmed_at DESC);
CREATE TRIGGER registrations_touch BEFORE UPDATE ON ticketing.registrations FOR EACH ROW EXECUTE FUNCTION infra.touch_row();

-- -----------------------------------------------------------------------------
-- Ticket = one admission. The QR encodes a compact token
--   { tid, eid, nonce, kid } signed with Ed25519 (private key in KMS/Vault)
-- so scanners can verify OFFLINE with the public key. Only the nonce and key
-- id are stored; reissuing a ticket rotates the nonce and kills old QR codes.
-- -----------------------------------------------------------------------------
CREATE TYPE ticketing.ticket_status AS ENUM ('valid', 'checked_in', 'void', 'refunded');

CREATE TABLE ticketing.tickets (
    id                     uuid        PRIMARY KEY DEFAULT uuidv7(),
    registration_id        uuid        NOT NULL,
    event_id               uuid        NOT NULL,
    organization_id        uuid        NOT NULL,
    ticket_type_id         uuid        NOT NULL,
    holder_user_id         uuid,                                   -- NULL for named guests without an account
    holder_name            text        NOT NULL,
    holder_email_ciphertext bytea,
    code                   text        NOT NULL UNIQUE CHECK (code ~ '^[0-9A-HJKMNP-TV-Z]{10}$'),  -- Crockford base32, for manual entry
    qr_nonce               bytea       NOT NULL CHECK (length(qr_nonce) = 16),
    qr_key_id              text        NOT NULL,
    status                 ticketing.ticket_status NOT NULL DEFAULT 'valid',
    issued_at              timestamptz NOT NULL DEFAULT now(),
    checked_in_at          timestamptz,
    voided_at              timestamptz,
    void_reason            text,
    created_at             timestamptz NOT NULL DEFAULT now(),
    updated_at             timestamptz NOT NULL DEFAULT now(),
    version                integer     NOT NULL DEFAULT 1,
    FOREIGN KEY (registration_id, event_id) REFERENCES ticketing.registrations (id, event_id),
    FOREIGN KEY (ticket_type_id, event_id)  REFERENCES ticketing.ticket_types (id, event_id),
    CHECK (status <> 'checked_in' OR checked_in_at IS NOT NULL),
    CHECK (status NOT IN ('void', 'refunded') OR voided_at IS NOT NULL)
);
CREATE INDEX tickets_registration_idx ON ticketing.tickets (registration_id);
CREATE INDEX tickets_event_status_idx ON ticketing.tickets (event_id, status);
CREATE INDEX tickets_holder_idx       ON ticketing.tickets (holder_user_id, issued_at DESC) WHERE holder_user_id IS NOT NULL;
CREATE TRIGGER tickets_touch BEFORE UPDATE ON ticketing.tickets FOR EACH ROW EXECUTE FUNCTION infra.touch_row();

-- -----------------------------------------------------------------------------
-- Check-in. Duplicate prevention is a single atomic guarded UPDATE:
--   UPDATE ticketing.tickets SET status = 'checked_in', checked_in_at = now()
--    WHERE id = $1 AND event_id = $2 AND status = 'valid';
-- 1 row => admitted; 0 rows => duplicate / void. Every scan, good or bad, is logged.
-- -----------------------------------------------------------------------------
CREATE TABLE ticketing.check_in_devices (
    id                uuid        PRIMARY KEY DEFAULT uuidv7(),
    event_id          uuid        NOT NULL REFERENCES ticketing.event_projection (event_id),
    organization_id   uuid        NOT NULL,
    name              text        NOT NULL,
    registered_by     uuid        NOT NULL,
    device_public_key bytea       NOT NULL,          -- device signs offline scan batches
    last_seen_at      timestamptz,
    revoked_at        timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX check_in_devices_event_idx ON ticketing.check_in_devices (event_id) WHERE revoked_at IS NULL;

CREATE TYPE ticketing.scan_result AS ENUM (
    'admitted', 'duplicate', 'invalid_signature', 'void', 'refunded', 'wrong_event', 'too_early', 'unknown_ticket'
);

CREATE TABLE ticketing.attendance_records (
    id                 uuid        PRIMARY KEY DEFAULT uuidv7(),
    event_id           uuid        NOT NULL REFERENCES ticketing.event_projection (event_id),
    organization_id    uuid        NOT NULL,
    ticket_id          uuid        REFERENCES ticketing.tickets (id),   -- NULL when the code did not resolve
    device_id          uuid        REFERENCES ticketing.check_in_devices (id),
    scanned_by         uuid        NOT NULL,                            -- staff user
    result             ticketing.scan_result NOT NULL,
    gate               text,
    client_scan_id     uuid        NOT NULL,                            -- generated on device; offline-sync idempotency
    client_scanned_at  timestamptz NOT NULL,
    recorded_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (scanned_by, client_scan_id)
);
-- belt and braces: at most one successful admission per ticket
CREATE UNIQUE INDEX attendance_one_admission_uq ON ticketing.attendance_records (ticket_id) WHERE result = 'admitted';
CREATE INDEX attendance_event_time_idx ON ticketing.attendance_records (event_id, client_scanned_at);
CREATE TRIGGER attendance_records_append_only BEFORE UPDATE OR DELETE ON ticketing.attendance_records
    FOR EACH ROW EXECUTE FUNCTION infra.forbid_mutation();

-- -----------------------------------------------------------------------------
-- CSV / Excel exports run asynchronously; files land in object storage,
-- encrypted, behind short-lived signed URLs, and expire automatically.
-- -----------------------------------------------------------------------------
CREATE TYPE ticketing.export_kind   AS ENUM ('attendees_csv', 'attendees_xlsx', 'sales_csv', 'attendance_csv');
CREATE TYPE ticketing.export_status AS ENUM ('queued', 'running', 'succeeded', 'failed', 'expired');

CREATE TABLE ticketing.export_jobs (
    id               uuid        PRIMARY KEY DEFAULT uuidv7(),
    organization_id  uuid        NOT NULL,
    event_id         uuid        NOT NULL REFERENCES ticketing.event_projection (event_id),
    requested_by     uuid        NOT NULL,
    kind             ticketing.export_kind   NOT NULL,
    status           ticketing.export_status NOT NULL DEFAULT 'queued',
    filters          jsonb       NOT NULL DEFAULT '{}',
    row_count        integer,
    storage_key      text,
    sha256           bytea,
    error            text,
    created_at       timestamptz NOT NULL DEFAULT now(),
    started_at       timestamptz,
    finished_at      timestamptz,
    expires_at       timestamptz NOT NULL DEFAULT now() + interval '7 days',
    CHECK (status <> 'succeeded' OR (storage_key IS NOT NULL AND finished_at IS NOT NULL))
);
CREATE INDEX export_jobs_event_idx ON ticketing.export_jobs (event_id, created_at DESC);
CREATE INDEX export_jobs_queue_idx ON ticketing.export_jobs (created_at) WHERE status = 'queued';

-- -----------------------------------------------------------------------------
-- Row-level security: defence in depth for multi-tenancy. The service sets
--   SET LOCAL app.org_id = '<uuid>' / app.user_id = '<uuid>' / app.scope = 'system'
-- per transaction from the verified JWT. A bug that forgets a WHERE clause
-- still cannot read another organisation's attendees.
-- -----------------------------------------------------------------------------
CREATE OR REPLACE FUNCTION ticketing.ctx(name text) RETURNS uuid
LANGUAGE sql STABLE AS $$ SELECT nullif(current_setting('app.' || name, true), '')::uuid $$;

CREATE OR REPLACE FUNCTION ticketing.is_system() RETURNS boolean
LANGUAGE sql STABLE AS $$ SELECT coalesce(current_setting('app.scope', true), '') = 'system' $$;

ALTER TABLE ticketing.reservations       ENABLE ROW LEVEL SECURITY;
ALTER TABLE ticketing.registrations      ENABLE ROW LEVEL SECURITY;
ALTER TABLE ticketing.tickets            ENABLE ROW LEVEL SECURITY;
ALTER TABLE ticketing.attendance_records ENABLE ROW LEVEL SECURITY;
ALTER TABLE ticketing.export_jobs        ENABLE ROW LEVEL SECURITY;

CREATE POLICY tenant_or_owner ON ticketing.reservations
    USING (ticketing.is_system() OR organization_id = ticketing.ctx('org_id') OR user_id = ticketing.ctx('user_id'));
CREATE POLICY tenant_or_owner ON ticketing.registrations
    USING (ticketing.is_system() OR organization_id = ticketing.ctx('org_id') OR user_id = ticketing.ctx('user_id'));
CREATE POLICY tenant_or_holder ON ticketing.tickets
    USING (ticketing.is_system() OR organization_id = ticketing.ctx('org_id') OR holder_user_id = ticketing.ctx('user_id'));
CREATE POLICY tenant_only ON ticketing.attendance_records
    USING (ticketing.is_system() OR organization_id = ticketing.ctx('org_id'));
CREATE POLICY tenant_only ON ticketing.export_jobs
    USING (ticketing.is_system() OR organization_id = ticketing.ctx('org_id'));

-- Least-privilege runtime role: no DDL, no DELETE on business tables, no RLS bypass.
DO $$ BEGIN CREATE ROLE ticketing_app NOLOGIN; EXCEPTION WHEN duplicate_object THEN NULL; END $$;
GRANT USAGE ON SCHEMA ticketing, infra TO ticketing_app;
GRANT SELECT, INSERT, UPDATE ON ALL TABLES IN SCHEMA ticketing TO ticketing_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA infra TO ticketing_app;
REVOKE UPDATE ON ticketing.attendance_records FROM ticketing_app;
