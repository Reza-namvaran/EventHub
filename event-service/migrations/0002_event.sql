-- =============================================================================
-- EventHub :: Event service  (database: event_db)
--
-- Owns the event catalogue: events, categories, venues, media, tags, private
-- access codes and the online-meeting secret. Discovery traffic is served from
-- Elasticsearch (fed by the outbox -> NATS -> indexer), Redis and read
-- replicas; this database stays the write model and the fallback search path.
-- organization_id / *_by columns reference other services logically.
-- =============================================================================

CREATE EXTENSION IF NOT EXISTS pg_trgm;      -- type-ahead suggestions fallback

CREATE SCHEMA event;

CREATE TABLE event.categories (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    parent_id   uuid        REFERENCES event.categories (id),
    slug        citext      NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9-]{2,60}$'),
    name        text        NOT NULL,
    icon        text,                                  -- Heroicon name
    sort_order  integer     NOT NULL DEFAULT 0,
    is_active   boolean     NOT NULL DEFAULT true,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    version     integer     NOT NULL DEFAULT 1,
    CHECK (parent_id IS DISTINCT FROM id)
);
CREATE TRIGGER categories_touch BEFORE UPDATE ON event.categories FOR EACH ROW EXECUTE FUNCTION infra.touch_row();

CREATE TABLE event.venues (
    id                   uuid          PRIMARY KEY DEFAULT uuidv7(),
    organization_id      uuid          NOT NULL,              -- -> org.organizations (logical)
    name                 text          NOT NULL,
    address_line1        text          NOT NULL,
    address_line2        text,
    city                 text          NOT NULL,
    region               text,
    postal_code          text,
    country_code         char(2)       NOT NULL CHECK (country_code ~ '^[A-Z]{2}$'),
    latitude             numeric(9,6)  CHECK (latitude  BETWEEN -90  AND 90),
    longitude            numeric(9,6)  CHECK (longitude BETWEEN -180 AND 180),
    time_zone            text          NOT NULL,
    max_capacity         integer       CHECK (max_capacity > 0),
    accessibility_notes  text,
    created_at           timestamptz   NOT NULL DEFAULT now(),
    updated_at           timestamptz   NOT NULL DEFAULT now(),
    deleted_at           timestamptz,
    version              integer       NOT NULL DEFAULT 1,
    UNIQUE (id, organization_id),                              -- target of tenant-safe composite FK
    CHECK ((latitude IS NULL) = (longitude IS NULL))
);
CREATE INDEX venues_org_idx  ON event.venues (organization_id) WHERE deleted_at IS NULL;
CREATE INDEX venues_city_idx ON event.venues (country_code, city);
CREATE TRIGGER venues_touch BEFORE UPDATE ON event.venues FOR EACH ROW EXECUTE FUNCTION infra.touch_row();

CREATE TYPE event.event_format     AS ENUM ('in_person', 'online', 'hybrid');
CREATE TYPE event.event_visibility AS ENUM ('public', 'unlisted', 'private');
CREATE TYPE event.event_status     AS ENUM ('draft', 'published', 'unpublished', 'cancelled', 'completed', 'archived');

CREATE TABLE event.events (
    id                      uuid        PRIMARY KEY DEFAULT uuidv7(),
    organization_id         uuid        NOT NULL,              -- tenant key; -> org.organizations (logical)
    created_by              uuid        NOT NULL,              -- -> identity.users (logical)
    category_id             uuid        NOT NULL REFERENCES event.categories (id),
    venue_id                uuid,
    slug                    citext      NOT NULL CHECK (slug ~ '^[a-z0-9-]{3,120}$'),
    title                   text        NOT NULL CHECK (length(title) BETWEEN 3 AND 200),
    summary                 text        CHECK (length(summary) <= 300),
    description_md          text        CHECK (length(description_md) <= 50000),   -- sanitised on render
    format                  event.event_format     NOT NULL,
    visibility              event.event_visibility NOT NULL DEFAULT 'public',
    status                  event.event_status     NOT NULL DEFAULT 'draft',
    language                text        NOT NULL DEFAULT 'en',
    min_age                 smallint    CHECK (min_age BETWEEN 0 AND 21),
    starts_at               timestamptz NOT NULL,
    ends_at                 timestamptz NOT NULL,
    time_zone               text        NOT NULL,              -- IANA, for display in local time
    registration_opens_at   timestamptz,
    registration_closes_at  timestamptz,
    capacity                integer     NOT NULL CHECK (capacity > 0),
    -- denormalised from ticketing (event-driven) for the price filter / cards
    price_from_minor        bigint      CHECK (price_from_minor >= 0),
    price_currency          char(3)     CHECK (price_currency ~ '^[A-Z]{3}$'),
    publish_at              timestamptz,                       -- scheduled publication
    published_at            timestamptz,
    cancelled_at            timestamptz,
    cancellation_reason     text,
    search_vector           tsvector GENERATED ALWAYS AS (
                                setweight(to_tsvector('simple'::regconfig, coalesce(title, '')),          'A') ||
                                setweight(to_tsvector('simple'::regconfig, coalesce(summary, '')),        'B') ||
                                setweight(to_tsvector('simple'::regconfig, coalesce(description_md, '')), 'C')
                            ) STORED,
    created_at              timestamptz NOT NULL DEFAULT now(),
    updated_at              timestamptz NOT NULL DEFAULT now(),
    deleted_at              timestamptz,
    version                 integer     NOT NULL DEFAULT 1,

    -- venue must belong to the SAME organisation (tenant-safe FK)
    FOREIGN KEY (venue_id, organization_id) REFERENCES event.venues (id, organization_id),
    UNIQUE (id, organization_id),
    CHECK (ends_at > starts_at),
    CHECK (registration_opens_at  IS NULL OR registration_closes_at IS NULL OR registration_opens_at < registration_closes_at),
    CHECK (registration_closes_at IS NULL OR registration_closes_at <= ends_at),
    CHECK (format <> 'online' OR venue_id IS NULL),
    CHECK (format =  'online' OR venue_id IS NOT NULL OR status = 'draft'),
    CHECK (status <> 'published' OR published_at IS NOT NULL),
    CHECK (status <> 'cancelled' OR (cancelled_at IS NOT NULL AND cancellation_reason IS NOT NULL)),
    CHECK ((price_from_minor IS NULL) = (price_currency IS NULL))
);
CREATE UNIQUE INDEX events_org_slug_uq     ON event.events (organization_id, slug) WHERE deleted_at IS NULL;
CREATE INDEX events_discovery_idx          ON event.events (starts_at)
    WHERE status = 'published' AND visibility = 'public' AND deleted_at IS NULL;
CREATE INDEX events_category_idx           ON event.events (category_id, starts_at)
    WHERE status = 'published' AND visibility = 'public' AND deleted_at IS NULL;
CREATE INDEX events_org_dashboard_idx      ON event.events (organization_id, starts_at DESC) WHERE deleted_at IS NULL;
CREATE INDEX events_venue_idx              ON event.events (venue_id) WHERE venue_id IS NOT NULL;
CREATE INDEX events_scheduled_publish_idx  ON event.events (publish_at) WHERE status = 'draft' AND publish_at IS NOT NULL;
CREATE INDEX events_search_idx             ON event.events USING gin (search_vector);
CREATE INDEX events_title_trgm_idx         ON event.events USING gin (title gin_trgm_ops);
CREATE TRIGGER events_touch BEFORE UPDATE ON event.events FOR EACH ROW EXECUTE FUNCTION infra.touch_row();

-- Status transitions (append-only), for support and dispute handling.
CREATE TABLE event.event_status_history (
    id           uuid        PRIMARY KEY DEFAULT uuidv7(),
    event_id     uuid        NOT NULL REFERENCES event.events (id) ON DELETE CASCADE,
    from_status  event.event_status,
    to_status    event.event_status NOT NULL,
    changed_by   uuid        NOT NULL,
    reason       text,
    changed_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX event_status_history_event_idx ON event.event_status_history (event_id, changed_at);
CREATE TRIGGER event_status_history_append_only BEFORE UPDATE ON event.event_status_history
    FOR EACH ROW EXECUTE FUNCTION infra.forbid_mutation();

-- Join link is a secret: only revealed to ticket holders. Kept out of the hot
-- events row so it is never accidentally serialised, cached or indexed.
CREATE TABLE event.event_online_access (
    event_id              uuid        PRIMARY KEY REFERENCES event.events (id) ON DELETE CASCADE,
    provider              text        NOT NULL,                -- zoom, meet, teams, custom
    join_url_ciphertext   bytea       NOT NULL,
    passcode_ciphertext   bytea,
    key_id                text        NOT NULL,                -- KMS key version used
    reveal_from           timestamptz,                         -- e.g. 30 min before start
    updated_at            timestamptz NOT NULL DEFAULT now(),
    version               integer     NOT NULL DEFAULT 1
);
CREATE TRIGGER event_online_access_touch BEFORE UPDATE ON event.event_online_access FOR EACH ROW EXECUTE FUNCTION infra.touch_row();

CREATE TYPE event.media_kind AS ENUM ('cover', 'gallery', 'thumbnail');

CREATE TABLE event.event_media (
    id             uuid        PRIMARY KEY DEFAULT uuidv7(),
    event_id       uuid        NOT NULL REFERENCES event.events (id) ON DELETE CASCADE,
    kind           event.media_kind NOT NULL,
    storage_key    text        NOT NULL UNIQUE,                -- object storage, served via CDN
    content_type   text        NOT NULL CHECK (content_type IN ('image/jpeg', 'image/png', 'image/webp', 'image/avif')),
    bytes          integer     NOT NULL CHECK (bytes BETWEEN 1 AND 10485760),
    width          integer     NOT NULL CHECK (width  > 0),
    height         integer     NOT NULL CHECK (height > 0),
    sha256         bytea       NOT NULL,
    alt_text       text        NOT NULL DEFAULT '',            -- accessibility
    sort_order     integer     NOT NULL DEFAULT 0,
    scan_status    text        NOT NULL DEFAULT 'pending' CHECK (scan_status IN ('pending', 'clean', 'rejected')),
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX event_media_one_cover_uq ON event.event_media (event_id) WHERE kind = 'cover';
CREATE INDEX event_media_event_idx ON event.event_media (event_id, sort_order);

CREATE TABLE event.tags (
    id    uuid   PRIMARY KEY DEFAULT uuidv7(),
    slug  citext NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9-]{2,40}$'),
    name  text   NOT NULL
);

CREATE TABLE event.event_tags (
    event_id  uuid NOT NULL REFERENCES event.events (id) ON DELETE CASCADE,
    tag_id    uuid NOT NULL REFERENCES event.tags (id)   ON DELETE CASCADE,
    PRIMARY KEY (event_id, tag_id)
);
CREATE INDEX event_tags_tag_idx ON event.event_tags (tag_id);

-- Access codes for private events (hash only; compared in constant time).
CREATE TABLE event.event_access_codes (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    event_id    uuid        NOT NULL REFERENCES event.events (id) ON DELETE CASCADE,
    code_hash   bytea       NOT NULL,
    label       text,
    max_uses    integer     CHECK (max_uses > 0),
    used_count  integer     NOT NULL DEFAULT 0 CHECK (used_count >= 0),
    expires_at  timestamptz,
    created_by  uuid        NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    revoked_at  timestamptz,
    UNIQUE (event_id, code_hash),
    CHECK (max_uses IS NULL OR used_count <= max_uses)
);
