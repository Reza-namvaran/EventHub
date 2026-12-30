-- =============================================================================
-- EventHub :: Organisation service  (database: org_db)
--
-- Every event is owned by an organisation. An individual organiser gets a
-- 'personal' organisation automatically, so one ownership model covers
-- individuals, teams, universities and businesses.
--
-- Authorisation = RBAC: permissions (fixed, code-defined) -> roles (system or
-- custom per org) -> member_roles. Effective permissions are pushed into the
-- JWT / cached in Redis per (user, org) and invalidated via outbox events.
-- user_id columns reference identity.users logically (other database, no FK).
-- =============================================================================

CREATE SCHEMA org;

CREATE TYPE org.organization_kind   AS ENUM ('personal', 'team', 'education', 'business', 'non_profit');
CREATE TYPE org.organization_status AS ENUM ('active', 'suspended', 'closed');

CREATE TABLE org.organizations (
    id                 uuid        PRIMARY KEY DEFAULT uuidv7(),
    slug               citext      NOT NULL CHECK (slug ~ '^[a-z0-9]([a-z0-9-]{1,61}[a-z0-9])$'),
    kind               org.organization_kind   NOT NULL,
    name               text        NOT NULL CHECK (length(name) BETWEEN 2 AND 120),
    legal_name         text,
    description        text        CHECK (length(description) <= 5000),
    logo_media_key     text,
    website_url        text        CHECK (website_url ~ '^https://'),
    support_email      citext,
    country_code       char(2)     CHECK (country_code ~ '^[A-Z]{2}$'),
    default_currency   char(3)     NOT NULL DEFAULT 'USD' CHECK (default_currency ~ '^[A-Z]{3}$'),
    default_time_zone  text        NOT NULL DEFAULT 'UTC',
    status             org.organization_status NOT NULL DEFAULT 'active',
    owner_user_id      uuid        NOT NULL,                -- -> identity.users (logical)
    verified_at        timestamptz,                         -- KYC / trust badge
    suspended_reason   text,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    deleted_at         timestamptz,
    version            integer     NOT NULL DEFAULT 1,
    CHECK (status <> 'suspended' OR suspended_reason IS NOT NULL)
);
CREATE UNIQUE INDEX organizations_slug_live_uq     ON org.organizations (slug) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX organizations_one_personal_uq  ON org.organizations (owner_user_id) WHERE kind = 'personal' AND deleted_at IS NULL;
CREATE INDEX        organizations_owner_idx        ON org.organizations (owner_user_id);
CREATE TRIGGER organizations_touch BEFORE UPDATE ON org.organizations FOR EACH ROW EXECUTE FUNCTION infra.touch_row();

-- Code-defined permission catalogue.
CREATE TABLE org.permissions (
    key          text PRIMARY KEY CHECK (key ~ '^[a-z_]+\.[a-z_]+$'),   -- resource.action
    description  text NOT NULL
);

-- System roles have organization_id NULL and are shared; custom roles belong to one org.
CREATE TABLE org.roles (
    id               uuid        PRIMARY KEY DEFAULT uuidv7(),
    organization_id  uuid        REFERENCES org.organizations (id) ON DELETE CASCADE,
    key              text        NOT NULL CHECK (key ~ '^[a-z_]{2,40}$'),
    name             text        NOT NULL,
    description      text,
    is_system        boolean     NOT NULL DEFAULT false,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    version          integer     NOT NULL DEFAULT 1,
    CHECK (is_system = (organization_id IS NULL)),
    UNIQUE NULLS NOT DISTINCT (organization_id, key)
);
CREATE TRIGGER roles_touch BEFORE UPDATE ON org.roles FOR EACH ROW EXECUTE FUNCTION infra.touch_row();

CREATE TABLE org.role_permissions (
    role_id         uuid NOT NULL REFERENCES org.roles (id) ON DELETE CASCADE,
    permission_key  text NOT NULL REFERENCES org.permissions (key),
    PRIMARY KEY (role_id, permission_key)
);

CREATE TYPE org.member_status AS ENUM ('active', 'suspended', 'removed');

CREATE TABLE org.organization_members (
    organization_id  uuid        NOT NULL REFERENCES org.organizations (id) ON DELETE CASCADE,
    user_id          uuid        NOT NULL,                   -- -> identity.users (logical)
    status           org.member_status NOT NULL DEFAULT 'active',
    title            text,                                   -- display job title
    invited_by       uuid,
    joined_at        timestamptz NOT NULL DEFAULT now(),
    removed_at       timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    version          integer     NOT NULL DEFAULT 1,
    PRIMARY KEY (organization_id, user_id),
    CHECK (status <> 'removed' OR removed_at IS NOT NULL)
);
CREATE INDEX organization_members_user_idx ON org.organization_members (user_id) WHERE status = 'active';
CREATE TRIGGER organization_members_touch BEFORE UPDATE ON org.organization_members FOR EACH ROW EXECUTE FUNCTION infra.touch_row();

CREATE TABLE org.member_roles (
    organization_id  uuid        NOT NULL,
    user_id          uuid        NOT NULL,
    role_id          uuid        NOT NULL REFERENCES org.roles (id) ON DELETE CASCADE,
    granted_by       uuid        NOT NULL,
    granted_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, user_id, role_id),
    FOREIGN KEY (organization_id, user_id)
        REFERENCES org.organization_members (organization_id, user_id) ON DELETE CASCADE
);
CREATE INDEX member_roles_role_idx ON org.member_roles (role_id);

-- A custom role may only be granted inside its own organisation.
CREATE OR REPLACE FUNCTION org.check_member_role_scope() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE role_org uuid;
BEGIN
    SELECT organization_id INTO role_org FROM org.roles WHERE id = NEW.role_id;
    IF role_org IS NOT NULL AND role_org <> NEW.organization_id THEN
        RAISE EXCEPTION 'role % belongs to another organisation', NEW.role_id
            USING ERRCODE = 'foreign_key_violation';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER member_roles_scope BEFORE INSERT OR UPDATE ON org.member_roles
    FOR EACH ROW EXECUTE FUNCTION org.check_member_role_scope();

CREATE TYPE org.invitation_status AS ENUM ('pending', 'accepted', 'revoked', 'expired');

CREATE TABLE org.invitations (
    id               uuid        PRIMARY KEY DEFAULT uuidv7(),
    organization_id  uuid        NOT NULL REFERENCES org.organizations (id) ON DELETE CASCADE,
    email            citext      NOT NULL,
    role_id          uuid        NOT NULL REFERENCES org.roles (id),
    token_hash       bytea       NOT NULL UNIQUE,            -- SHA-256 of the emailed token; raw token never stored
    status           org.invitation_status NOT NULL DEFAULT 'pending',
    invited_by       uuid        NOT NULL,
    accepted_by      uuid,
    expires_at       timestamptz NOT NULL,
    accepted_at      timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    CHECK (status <> 'accepted' OR (accepted_by IS NOT NULL AND accepted_at IS NOT NULL))
);
CREATE UNIQUE INDEX invitations_one_pending_uq ON org.invitations (organization_id, email) WHERE status = 'pending';

-- -----------------------------------------------------------------------------
-- Seed: permission catalogue and system roles.
-- -----------------------------------------------------------------------------
INSERT INTO org.permissions (key, description) VALUES
    ('org.update',          'Edit organisation profile'),
    ('member.manage',       'Invite, remove and change roles of members'),
    ('event.create',        'Create draft events'),
    ('event.update',        'Edit events'),
    ('event.publish',       'Publish, unpublish and cancel events'),
    ('ticket_type.manage',  'Create and price ticket types'),
    ('registration.view',   'View attendee lists'),
    ('registration.export', 'Export attendee lists (contains personal data)'),
    ('ticket.scan',         'Scan and validate tickets at the door'),
    ('payment.view',        'View payments and revenue'),
    ('payment.refund',      'Issue refunds');

INSERT INTO org.roles (key, name, is_system) VALUES
    ('owner',          'Owner',           true),
    ('admin',          'Administrator',   true),
    ('organizer',      'Event organiser', true),
    ('check_in_staff', 'Check-in staff',  true),
    ('finance',        'Finance',         true);

INSERT INTO org.role_permissions (role_id, permission_key)
SELECT r.id, p.key FROM org.roles r CROSS JOIN org.permissions p
WHERE r.is_system AND (
       r.key IN ('owner', 'admin')
    OR (r.key = 'organizer'      AND p.key IN ('event.create','event.update','event.publish','ticket_type.manage','registration.view','registration.export','ticket.scan'))
    OR (r.key = 'check_in_staff' AND p.key IN ('ticket.scan'))
    OR (r.key = 'finance'        AND p.key IN ('payment.view','payment.refund','registration.view'))
);
