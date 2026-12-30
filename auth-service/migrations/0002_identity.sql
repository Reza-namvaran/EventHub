-- =============================================================================
-- EventHub :: Identity service  (database: identity_db)
--
-- Keycloak is the system of record for CREDENTIALS: password hashes, MFA/TOTP
-- secrets, OTPs, sessions, refresh tokens, email-verification and
-- password-reset tokens all live in Keycloak's own HA database and are never
-- copied here. This service holds the application PROFILE keyed by the
-- Keycloak subject, plus platform roles, consent and privacy requests.
-- =============================================================================

CREATE SCHEMA identity;

CREATE TYPE identity.user_status AS ENUM (
    'pending_verification', 'active', 'suspended', 'deactivated',
    'pending_erasure', 'erased'
);

CREATE TABLE identity.users (
    id                    uuid        PRIMARY KEY DEFAULT uuidv7(),
    idp_subject           text        NOT NULL UNIQUE,           -- Keycloak "sub"
    email                 citext      NOT NULL,
    email_verified_at     timestamptz,
    phone_ciphertext      bytea,                                 -- envelope-encrypted (KMS/Vault)
    phone_blind_index     bytea,                                 -- HMAC for equality lookup
    display_name          text        NOT NULL CHECK (length(display_name) BETWEEN 1 AND 100),
    given_name            text,
    family_name           text,
    avatar_media_key      text,                                  -- object-storage key, never a raw URL
    locale                text        NOT NULL DEFAULT 'en' CHECK (locale ~ '^[a-z]{2}(-[A-Z]{2})?$'),
    time_zone             text        NOT NULL DEFAULT 'UTC',    -- IANA name
    status                identity.user_status NOT NULL DEFAULT 'pending_verification',
    mfa_enrolled          boolean     NOT NULL DEFAULT false,    -- mirrored from Keycloak events
    data_key_id           text        NOT NULL,                  -- per-user DEK: destroy = crypto-shred
    last_login_at         timestamptz,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    deleted_at            timestamptz,
    version               integer     NOT NULL DEFAULT 1,
    CHECK (status <> 'active' OR email_verified_at IS NOT NULL)
);
CREATE UNIQUE INDEX users_email_live_uq    ON identity.users (email) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX users_phone_bidx_uq    ON identity.users (phone_blind_index) WHERE phone_blind_index IS NOT NULL AND deleted_at IS NULL;
CREATE INDEX        users_status_idx       ON identity.users (status) WHERE deleted_at IS NULL;
CREATE TRIGGER users_touch BEFORE UPDATE ON identity.users FOR EACH ROW EXECUTE FUNCTION infra.touch_row();

-- Platform-level (not organisation-level) roles. Time-boxed grants supported.
CREATE TYPE identity.platform_role AS ENUM (
    'platform_admin', 'support_agent', 'finance_ops', 'trust_safety'
);

CREATE TABLE identity.user_platform_roles (
    user_id      uuid        NOT NULL REFERENCES identity.users (id) ON DELETE CASCADE,
    role         identity.platform_role NOT NULL,
    granted_by   uuid        NOT NULL REFERENCES identity.users (id),
    reason       text        NOT NULL,
    granted_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz,
    PRIMARY KEY (user_id, role),
    CHECK (expires_at IS NULL OR expires_at > granted_at),
    CHECK (granted_by <> user_id)                     -- no self-elevation
);

-- Consent ledger (append-only: a withdrawal is a new row with granted = false).
CREATE TYPE identity.consent_purpose AS ENUM (
    'terms_of_service', 'privacy_policy', 'marketing_email', 'analytics'
);

CREATE TABLE identity.user_consents (
    id              uuid        PRIMARY KEY DEFAULT uuidv7(),
    user_id         uuid        NOT NULL REFERENCES identity.users (id) ON DELETE CASCADE,
    purpose         identity.consent_purpose NOT NULL,
    policy_version  text        NOT NULL,
    granted         boolean     NOT NULL,
    source_ip_hash  bytea,                               -- HMAC, never the raw IP
    user_agent_hash bytea,
    recorded_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX user_consents_latest_idx ON identity.user_consents (user_id, purpose, recorded_at DESC);
CREATE TRIGGER user_consents_append_only BEFORE UPDATE OR DELETE ON identity.user_consents
    FOR EACH ROW EXECUTE FUNCTION infra.forbid_mutation();

-- Data subject requests (export / erasure).
CREATE TYPE identity.privacy_request_kind   AS ENUM ('export', 'erasure', 'rectification');
CREATE TYPE identity.privacy_request_status AS ENUM ('received', 'in_progress', 'completed', 'rejected');

CREATE TABLE identity.privacy_requests (
    id               uuid        PRIMARY KEY DEFAULT uuidv7(),
    user_id          uuid        NOT NULL REFERENCES identity.users (id),
    kind             identity.privacy_request_kind   NOT NULL,
    status           identity.privacy_request_status NOT NULL DEFAULT 'received',
    artefact_key     text,                              -- export bundle in object storage
    rejection_reason text,
    due_at           timestamptz NOT NULL,              -- statutory deadline
    requested_at     timestamptz NOT NULL DEFAULT now(),
    completed_at     timestamptz,
    updated_at       timestamptz NOT NULL DEFAULT now(),
    version          integer     NOT NULL DEFAULT 1,
    CHECK (status <> 'completed' OR completed_at IS NOT NULL),
    CHECK (status <> 'rejected'  OR rejection_reason IS NOT NULL)
);
CREATE UNIQUE INDEX privacy_requests_one_open_uq
    ON identity.privacy_requests (user_id, kind) WHERE status IN ('received', 'in_progress');
CREATE TRIGGER privacy_requests_touch BEFORE UPDATE ON identity.privacy_requests FOR EACH ROW EXECUTE FUNCTION infra.touch_row();
