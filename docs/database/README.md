# EventHub data model (ERD)

Production data design for EventHub: one PostgreSQL database per microservice, joined by events on NATS JetStream rather than by cross‑database foreign keys. Each service keeps its own DDL in `<service>/migrations/` and its queries in `<service>/internal/adapters/outbound/postgres/`. The integrity and security rules below are checked by each service's integration tests in `<service>/tests/`, run against PostgreSQL 18.

> Naming: identifiers use US spelling (`organization`) to match code and libraries; prose uses UK spelling.

---

## 1. Design principles

| Principle | What it means here |
|---|---|
| **Database per service** | Each service owns its schema and is the only writer. Other services hold IDs as *logical references* (no FK) and keep local read models fed by events. |
| **The database enforces invariants** | Oversell, double check‑in, double charge, cross‑tenant links and unbalanced money are blocked by constraints, not only by application code. |
| **Events via transactional outbox** | A state change and its domain event commit in one transaction (`infra.outbox_events`); a relay publishes to JetStream; consumers de‑duplicate with `infra.inbox_messages`. |
| **Idempotent writes** | Every unsafe endpoint (reserve, pay, refund, scan) takes an `Idempotency-Key`, persisted in `infra.idempotency_keys` and unique constraints. |
| **Multi‑tenant by `organization_id`** | Tenant key on every tenant‑owned row, composite FKs so a child can never point at another tenant's parent, Row Level Security as defence in depth. |
| **UUIDv7 keys** | Globally unique (safe for sharding, merging and offline devices), time‑ordered (B‑tree friendly, unlike UUIDv4), non‑enumerable in URLs. |
| **Money as integers** | `*_minor bigint` + ISO 4217 `currency char(3)`. Never floats. |
| **Time as `timestamptz` (UTC)** | Plus an IANA `time_zone` on events and venues for local display. |
| **Optimistic locking** | `version` column bumped by trigger; updates use `WHERE version = $n`, conflict → HTTP 409. |
| **Soft delete where recovery matters** | `deleted_at` on user‑authored entities; partial unique indexes ignore deleted rows. Ledgers, histories, consents and the scan log are append‑only. |
| **Secrets and PII minimised** | Credentials live in Keycloak only; tokens stored as hashes; phone numbers, join links and holder emails envelope‑encrypted; lookups via HMAC blind indexes. |

---

## 2. Service and data ownership

```mermaid
flowchart LR
    subgraph Edge
        GW[API gateway<br/>WAF, rate limit, CAPTCHA]
        KC[(Keycloak<br/>credentials, MFA, OTP, sessions)]
    end
    subgraph Services
        ID[auth-service] --- IDDB[(identity_db)]
        ORG[authz-service] --- ORGDB[(org_db)]
        EV[event-service] --- EVDB[(event_db)]
        TK[ticketing-service] --- TKDB[(ticketing_db)]
        PAY[payment-service] --- PAYDB[(payment_db)]
        NOTI[notification-service] --- NDB[(notification_db)]
    end
    NATS{{NATS JetStream}}
    ES[(Elasticsearch<br/>search read model)]
    REDIS[(Redis<br/>cache, holds, rate limits)]
    S3[(Object storage<br/>media, exports)]
    PG[Payment gateway]

    GW --> ID & ORG & EV & TK & PAY
    KC -. events .-> ID
    ID & ORG & EV & TK & PAY & NOTI -- outbox --> NATS
    NATS --> TK & PAY & NOTI & ES
    EV --> S3
    TK --> S3
    TK & EV & ORG --> REDIS
    PAY <--> PG
```

The proposal's *Authentication Service* is `auth-service` and its *Organisation Service* (memberships and permissions) is `authz-service`. Every service follows the same hexagonal layout: entities in `internal/domain/entities`, repository interfaces (ports) in `internal/application/ports/outbound`, SQL in the adapter `internal/adapters/outbound/postgres`.

| Service | Owns | Consumes |
|---|---|---|
| auth-service | user profiles, platform roles, consents, privacy requests | Keycloak admin events |
| authz-service | organisations, members, roles, permissions, invitations | `identity.user.*` |
| event-service | events, categories, venues, media, tags, access codes, online access | `org.organization.*`, `ticketing.price.*` |
| ticketing-service | inventory, ticket types, reservations, registrations, tickets, check‑ins, exports | `event.event.*`, `payment.payment.*` |
| payment-service | payments, transitions, webhooks, refunds, double‑entry ledger | `ticketing.reservation.*`, `event.event.cancelled` |
| notification-service | templates, preferences, devices, deliveries, inbox, suppressions | everything user‑facing |

---

## 3. Platform overview ERD

Solid lines are real foreign keys inside one database. Dotted lines are logical references across services (ID only, kept consistent by events).

```mermaid
erDiagram
    USERS ||..o{ ORGANIZATION_MEMBERS : "is member (logical)"
    ORGANIZATIONS ||--o{ ORGANIZATION_MEMBERS : has
    ORGANIZATIONS ||..o{ EVENTS : "owns (logical)"
    ORGANIZATIONS ||..o{ VENUES : "owns (logical)"
    EVENT_CATEGORIES ||--o{ EVENTS : classifies
    VENUES |o--o{ EVENTS : hosts
    EVENTS ||..|| EVENT_PROJECTION : "replicated to ticketing"
    EVENT_PROJECTION ||--|| EVENT_INVENTORY : "capacity"
    EVENT_PROJECTION ||--o{ TICKET_TYPES : offers
    USERS ||..o{ RESERVATIONS : "places (logical)"
    RESERVATIONS ||--|{ RESERVATION_ITEMS : contains
    TICKET_TYPES ||--o{ RESERVATION_ITEMS : "priced in"
    RESERVATIONS ||--o| REGISTRATIONS : "confirmed as"
    RESERVATIONS ||..o{ PAYMENTS : "paid by (logical)"
    REGISTRATIONS ||--|{ TICKETS : issues
    TICKETS ||--o{ ATTENDANCE_RECORDS : "scanned in"
    PAYMENTS ||--o{ REFUNDS : has
    PAYMENTS ||--o{ LEDGER_TRANSACTIONS : "posts"
    USERS ||..o{ NOTIFICATIONS : "receives (logical)"
```

---

## 4. ERD per service

### 4.1 auth-service (`identity_db`)

Keycloak owns passwords, MFA/TOTP secrets, OTPs, sessions, email verification and password reset tokens in its own HA database. EventHub never stores them.

```mermaid
erDiagram
    users ||--o{ user_platform_roles : "granted"
    users ||--o{ user_consents : "records"
    users ||--o{ privacy_requests : "files"

    users {
        uuid id PK "UUIDv7"
        text idp_subject UK "Keycloak sub"
        citext email UK "unique among live users"
        timestamptz email_verified_at
        bytea phone_ciphertext "envelope encrypted"
        bytea phone_blind_index UK "HMAC lookup"
        text display_name
        text given_name
        text family_name
        text avatar_media_key
        text locale
        text time_zone "IANA"
        user_status status "pending_verification, active, suspended, deactivated, pending_erasure, erased"
        bool mfa_enrolled "mirrored from Keycloak"
        text data_key_id "per user DEK, destroy to crypto shred"
        timestamptz last_login_at
        timestamptz created_at
        timestamptz updated_at
        timestamptz deleted_at
        int version
    }
    user_platform_roles {
        uuid user_id PK, FK
        platform_role role PK "platform_admin, support_agent, finance_ops, trust_safety"
        uuid granted_by FK "never self"
        text reason
        timestamptz granted_at
        timestamptz expires_at "time boxed access"
    }
    user_consents {
        uuid id PK
        uuid user_id FK
        consent_purpose purpose
        text policy_version
        bool granted "append only"
        bytea source_ip_hash
        timestamptz recorded_at
    }
    privacy_requests {
        uuid id PK
        uuid user_id FK
        privacy_request_kind kind "export, erasure, rectification"
        privacy_request_status status
        text artefact_key
        timestamptz due_at
        timestamptz completed_at
    }
```

### 4.2 authz-service (`org_db`)

Individuals get a `personal` organisation, so one ownership model covers a student, a society and a company. Effective permissions are cached per (user, org) in Redis and invalidated by outbox events.

```mermaid
erDiagram
    organizations ||--o{ organization_members : has
    organizations ||--o{ roles : "defines custom"
    organizations ||--o{ invitations : sends
    organization_members ||--o{ member_roles : holds
    roles ||--o{ member_roles : "assigned via"
    roles ||--o{ role_permissions : grants
    permissions ||--o{ role_permissions : "included in"
    roles ||--o{ invitations : "offered"

    organizations {
        uuid id PK
        citext slug UK
        organization_kind kind "personal, team, education, business, non_profit"
        text name
        text legal_name
        text description
        text logo_media_key
        text website_url "https only"
        citext support_email
        char2 country_code
        char3 default_currency
        text default_time_zone
        organization_status status "active, suspended, closed"
        uuid owner_user_id "logical: identity.users"
        timestamptz verified_at
        timestamptz deleted_at
        int version
    }
    organization_members {
        uuid organization_id PK, FK
        uuid user_id PK "logical: identity.users"
        member_status status "active, suspended, removed"
        text title
        uuid invited_by
        timestamptz joined_at
        timestamptz removed_at
    }
    roles {
        uuid id PK
        uuid organization_id FK "NULL for system roles"
        text key UK "unique per org"
        text name
        bool is_system
    }
    permissions {
        text key PK "resource.action e.g. ticket.scan"
        text description
    }
    role_permissions {
        uuid role_id PK, FK
        text permission_key PK, FK
    }
    member_roles {
        uuid organization_id PK, FK
        uuid user_id PK, FK
        uuid role_id PK, FK "trigger: role must be system or same org"
        uuid granted_by
        timestamptz granted_at
    }
    invitations {
        uuid id PK
        uuid organization_id FK
        citext email "one pending per org"
        uuid role_id FK
        bytea token_hash UK "raw token only in the email"
        invitation_status status
        timestamptz expires_at
    }
```

Seeded system roles: `owner`, `admin`, `organizer`, `check_in_staff`, `finance` over 11 permissions (`event.publish`, `registration.export`, `ticket.scan`, `payment.refund`, …).

### 4.3 event-service (`event_db`)

Write model for the catalogue. Discovery reads go to Elasticsearch (full text, geo, facets, price) behind a Redis cache. A generated `tsvector` and a trigram index give a working fallback and power type‑ahead (up to three suggestions) if the search cluster is degraded.

```mermaid
erDiagram
    categories ||--o{ categories : "parent of"
    categories ||--o{ events : classifies
    venues |o--o{ events : "hosts (same org only)"
    events ||--o| event_online_access : "secret join link"
    events ||--o{ event_media : has
    events ||--o{ event_tags : tagged
    tags ||--o{ event_tags : labels
    events ||--o{ event_access_codes : "private access"
    events ||--o{ event_status_history : "audited transitions"

    events {
        uuid id PK
        uuid organization_id "tenant key, logical"
        uuid created_by "logical: identity.users"
        uuid category_id FK
        uuid venue_id FK "composite FK with organization_id"
        citext slug UK "unique per org"
        text title
        text summary
        text description_md "sanitised on render"
        event_format format "in_person, online, hybrid"
        event_visibility visibility "public, unlisted, private"
        event_status status "draft, published, unpublished, cancelled, completed, archived"
        text language
        smallint min_age
        timestamptz starts_at
        timestamptz ends_at "greater than starts_at"
        text time_zone
        timestamptz registration_opens_at
        timestamptz registration_closes_at "not after ends_at"
        int capacity
        bigint price_from_minor "projection from ticketing"
        char3 price_currency
        timestamptz publish_at "scheduled publish"
        timestamptz published_at
        timestamptz cancelled_at
        text cancellation_reason
        tsvector search_vector "generated, GIN"
        timestamptz deleted_at
        int version
    }
    categories {
        uuid id PK
        uuid parent_id FK
        citext slug UK
        text name
        text icon
        int sort_order
        bool is_active
    }
    venues {
        uuid id PK
        uuid organization_id UK "with id, for tenant safe FK"
        text name
        text address_line1
        text city
        char2 country_code
        numeric latitude
        numeric longitude
        text time_zone
        int max_capacity
    }
    event_online_access {
        uuid event_id PK, FK
        text provider
        bytea join_url_ciphertext
        bytea passcode_ciphertext
        text key_id "KMS key version"
        timestamptz reveal_from
    }
    event_media {
        uuid id PK
        uuid event_id FK
        media_kind kind "one cover per event"
        text storage_key UK
        text content_type "image allowlist"
        int bytes "10 MiB cap"
        bytea sha256
        text alt_text
        text scan_status "pending, clean, rejected"
    }
    tags {
        uuid id PK
        citext slug UK
        text name
    }
    event_tags {
        uuid event_id PK, FK
        uuid tag_id PK, FK
    }
    event_access_codes {
        uuid id PK
        uuid event_id FK
        bytea code_hash UK
        int max_uses
        int used_count
        timestamptz expires_at
        timestamptz revoked_at
    }
    event_status_history {
        uuid id PK
        uuid event_id FK
        event_status from_status
        event_status to_status
        uuid changed_by
        text reason
        timestamptz changed_at
    }
```

### 4.4 ticketing-service (`ticketing_db`): the consistency core

```mermaid
erDiagram
    event_projection ||--|| event_inventory : "event capacity"
    event_projection ||--o{ ticket_types : offers
    event_projection ||--o{ reservations : "for"
    reservations ||--|{ reservation_items : contains
    ticket_types ||--o{ reservation_items : "price snapshot"
    reservations ||--o| registrations : "confirmed once"
    registrations ||--|{ tickets : issues
    ticket_types ||--o{ tickets : "admits as"
    tickets ||--o{ attendance_records : "scan log"
    check_in_devices ||--o{ attendance_records : records
    event_projection ||--o{ check_in_devices : "registered for"
    event_projection ||--o{ export_jobs : "exported"

    event_projection {
        uuid event_id PK "from event service"
        uuid organization_id UK
        text title
        text status
        text visibility
        timestamptz starts_at
        timestamptz ends_at
        timestamptz registration_opens_at
        timestamptz registration_closes_at
        int source_version "ignore out of order events"
    }
    event_inventory {
        uuid event_id PK, FK
        int capacity
        int reserved
        int sold "CHECK reserved + sold <= capacity"
        int version
    }
    ticket_types {
        uuid id PK
        uuid event_id FK "composite FK with organization_id"
        uuid organization_id FK
        text name UK "unique per event"
        ticket_kind kind "free, general, early_bird, vip, group, complimentary"
        ticket_type_status status "draft, on_sale, paused, archived"
        bigint price_minor "0 only for free and complimentary"
        char3 currency
        int quantity_total "NULL = event capacity only"
        int quantity_reserved
        int quantity_sold "CHECK reserved + sold <= total"
        smallint min_per_order
        smallint max_per_order
        smallint max_per_user "anti scalping"
        timestamptz sales_start_at "early bird window"
        timestamptz sales_end_at
        bool is_hidden "unlocked by access code"
        int version
    }
    reservations {
        uuid id PK
        uuid event_id FK
        uuid organization_id
        uuid user_id "one open checkout per user and event"
        text holder_name "printed on the tickets"
        reservation_status status "pending_payment, confirmed, expired, cancelled, payment_failed"
        char3 currency
        bigint subtotal_minor
        bigint fees_minor
        bigint total_minor "CHECK = subtotal + fees"
        uuid payment_id "logical: payment.payments"
        text idempotency_key UK "with user_id"
        uuid access_code_id
        timestamptz expires_at "hold TTL, swept"
        timestamptz confirmed_at
        int version
    }
    reservation_items {
        uuid reservation_id PK, FK
        uuid ticket_type_id PK, FK
        uuid event_id FK "same event enforced"
        smallint quantity
        bigint unit_price_minor
    }
    registrations {
        uuid id PK
        uuid reservation_id UK, FK
        uuid event_id FK
        uuid organization_id
        uuid user_id "one confirmed per user and event"
        registration_status status "confirmed, cancelled, refunded"
        timestamptz confirmed_at
        timestamptz cancelled_at
        int version
    }
    tickets {
        uuid id PK
        uuid registration_id FK
        uuid event_id FK
        uuid organization_id
        uuid ticket_type_id FK
        uuid holder_user_id
        text holder_name
        bytea holder_email_ciphertext
        text code UK "10 char Crockford base32"
        bytea qr_nonce "rotate to revoke QR"
        text qr_key_id "Ed25519 signing key"
        ticket_status status "valid, checked_in, void, refunded"
        timestamptz issued_at
        timestamptz checked_in_at
        int version
    }
    check_in_devices {
        uuid id PK
        uuid event_id FK
        uuid organization_id
        text name
        bytea device_public_key
        timestamptz last_seen_at
        timestamptz revoked_at
    }
    attendance_records {
        uuid id PK
        uuid event_id FK
        uuid organization_id
        uuid ticket_id FK "one admitted row per ticket"
        uuid device_id FK
        uuid scanned_by
        scan_result result "admitted, duplicate, invalid_signature, void, refunded, wrong_event, too_early, unknown_ticket"
        text gate
        uuid client_scan_id UK "offline sync idempotency"
        timestamptz client_scanned_at
        timestamptz recorded_at
    }
    export_jobs {
        uuid id PK
        uuid organization_id
        uuid event_id FK
        uuid requested_by
        export_kind kind "attendees_csv, attendees_xlsx, sales_csv, attendance_csv"
        export_status status
        jsonb filters
        text storage_key "encrypted, signed URL"
        bytea sha256
        timestamptz expires_at "auto purge"
    }
```

**Ticket QR**: the code holds a compact token `{tid, eid, nonce, kid}` signed with Ed25519 (private key in KMS/Vault). Scanners verify offline with the public key, then sync. Reissuing a ticket rotates `qr_nonce`, which revokes old screenshots.

### 4.5 payment-service (`payment_db`)

Card data never touches EventHub: the attendee pays on the gateway's hosted page, so EventHub stays out of most PCI DSS scope. A payment becomes `succeeded` only after a server‑side verify call or a signature‑checked webhook, never because of the browser redirect.

```mermaid
erDiagram
    payments ||--o{ payment_transitions : "state history"
    payments ||--o{ refunds : has
    payments ||--o{ ledger_transactions : posts
    refunds ||--o{ ledger_transactions : posts
    ledger_transactions ||--|{ ledger_entries : "balanced lines"
    ledger_accounts ||--o{ ledger_entries : "debited or credited"
    ledger_transactions |o--o| ledger_transactions : reverses

    payments {
        uuid id PK
        uuid reservation_id "logical, one live payment each"
        uuid event_id
        uuid organization_id
        uuid user_id
        bigint amount_minor
        bigint refunded_minor "<= amount_minor"
        char3 currency
        payment_status status "created, pending, succeeded, failed, cancelled, expired, partially_refunded, refunded"
        text provider
        text provider_payment_ref UK "with provider"
        text provider_checkout_url
        text idempotency_key UK
        text failure_code
        timestamptz expires_at
        timestamptz verified_at "required for succeeded"
        timestamptz succeeded_at
        int version
    }
    payment_transitions {
        uuid id PK
        timestamptz occurred_at PK "monthly partitions"
        uuid payment_id FK
        payment_status from_status
        payment_status to_status
        transition_source source "api, redirect, webhook, reconciliation, admin"
        text provider_event_id
        jsonb details "redacted"
    }
    gateway_webhooks {
        uuid id PK
        text provider UK
        text provider_event_id UK "replay protection"
        bool signature_valid
        jsonb payload "redacted"
        webhook_status status
        int attempts
        timestamptz received_at
        timestamptz processed_at
    }
    refunds {
        uuid id PK
        uuid payment_id FK
        bigint amount_minor
        char3 currency
        refund_reason reason
        refund_status status
        text provider_refund_ref
        text idempotency_key UK
        uuid requested_by
        timestamptz completed_at
    }
    ledger_accounts {
        uuid id PK
        ledger_account_kind kind "gateway_clearing, platform_revenue, organizer_payable, refunds_payable, gateway_fees"
        uuid organization_id "only for organizer_payable"
        char3 currency
    }
    ledger_transactions {
        uuid id PK
        ledger_txn_kind kind "capture, refund, platform_fee, gateway_fee, payout, adjustment"
        uuid payment_id FK
        uuid refund_id FK
        uuid reverses_id FK
        text description
        timestamptz occurred_at
    }
    ledger_entries {
        uuid id PK
        uuid transaction_id FK "debits = credits at COMMIT"
        uuid account_id FK
        entry_direction direction "debit, credit"
        bigint amount_minor
        char3 currency
    }
```

### 4.6 notification-service (`notification_db`)

```mermaid
erDiagram
    templates ||..o{ notifications : "rendered from (key, revision)"
    preferences }o..|| notifications : "gates"
    devices }o..o{ notifications : "push target"

    templates {
        uuid id PK
        text key UK "e.g. ticket.issued"
        channel channel UK "email, sms, push, in_app"
        category category "security, transactional, event_update, marketing"
        text locale UK
        int revision UK
        text subject
        text body_html
        text body_text
        bool is_active "one active per key, channel, locale"
    }
    preferences {
        uuid user_id PK
        category category PK "security and transactional cannot be disabled"
        channel channel PK
        bool enabled
    }
    devices {
        uuid id PK
        uuid user_id
        text platform "ios, android, web"
        bytea token_ciphertext
        bytea token_hash UK
        timestamptz revoked_at
    }
    notifications {
        uuid id PK
        timestamptz created_at PK "monthly partitions"
        uuid user_id
        bytea recipient_ciphertext
        channel channel
        category category
        text template_key
        int template_revision
        jsonb variables "never secrets"
        text correlation_id "source event id"
        delivery_status status "queued, sending, sent, delivered, opened, bounced, failed, suppressed"
        text provider_message_id
        smallint attempts
        timestamptz next_attempt_at "exponential backoff"
    }
    inbox_items {
        uuid id PK
        uuid user_id
        text title
        text body
        text link_path "relative only"
        timestamptz read_at
    }
    suppressions {
        channel channel PK
        bytea recipient_hash PK
        text reason "hard_bounce, complaint, unsubscribed, manual"
    }
```

### 4.7 Shared `infra` tables (in every service database)

```mermaid
erDiagram
    outbox_events {
        uuid id PK "Nats-Msg-Id"
        text aggregate_type
        uuid aggregate_id
        text event_type "e.g. ticketing.reservation.confirmed.v1"
        text subject
        jsonb payload
        jsonb headers "traceparent, org id"
        timestamptz occurred_at
        timestamptz published_at
    }
    inbox_messages {
        text consumer PK
        text message_id PK
        timestamptz received_at
    }
    idempotency_keys {
        text scope PK
        uuid principal_id PK
        text key PK
        bytea request_hash "reject same key with different body"
        smallint status_code
        jsonb response_body
        timestamptz expires_at
    }
```

`outbox_events`, `inbox_messages` and `idempotency_keys` exist in **every** service database (schema `infra`, from each service's `migrations/0001_common.sql`).

Audit: security‑relevant actions (exports of personal data, refunds, role changes) are published as `audit.*` events through the outbox. A dedicated audit store is outside the proposal's scope and is left as future work.

---

## 5. Checkout saga (reservation → payment → ticket)

```mermaid
sequenceDiagram
    autonumber
    actor A as Attendee
    participant T as Ticketing
    participant P as Payment
    participant G as Gateway
    participant N as NATS
    A->>T: POST /reservations (Idempotency-Key)
    Note over T: one transaction: guarded UPDATE ticket_types and event_inventory,<br/>INSERT reservation (pending_payment, expires_at = now + 10 min), outbox
    T-->>A: 201 reservation
    A->>P: POST /payments {reservation_id}
    P->>G: create payment (idempotency key)
    P-->>A: redirect URL
    A->>G: pays on hosted page
    G-->>P: webhook / redirect callback
    P->>G: server-side verify
    Note over P: payment succeeded + ledger capture + outbox (one transaction)
    P->>N: payment.payment.succeeded.v1
    N->>T: deliver (inbox de-dup)
    Note over T: reserved→sold, reservation confirmed,<br/>registration + tickets, outbox
    T->>N: ticketing.ticket.issued.v1
    N->>A: email with QR (Notification)
    alt hold expired before payment succeeded
        T->>N: ticketing.reservation.expired.v1
        N->>P: auto refund (refund_reason = late_payment) or re-reserve if stock remains
    end
```

Free tickets skip the payment leg: the reservation is confirmed in the same transaction.

---

## 6. Requirement → mechanism (verified)

Every row below is exercised by the services' integration tests against PostgreSQL 18.

| Requirement | Mechanism |
|---|---|
| No ticket overselling | Guarded `UPDATE … WHERE sold+reserved+n <= total` (0 rows = sold out) + `CHECK` on `ticket_types` and `event_inventory` |
| No duplicate registration | Partial unique `(event_id, user_id) WHERE status='confirmed'`; one open checkout per user/event; `(user_id, idempotency_key)` unique |
| No duplicate check‑in | Atomic `UPDATE tickets SET status='checked_in' WHERE status='valid'` + partial unique admitted row per ticket + append‑only scan log |
| No double charge | One live payment per reservation (partial unique); gateway reference unique; webhook `(provider, event_id)` unique |
| Paid only when verified | `CHECK` requires `verified_at` for `succeeded`; reservation can't be `confirmed` with a non‑zero total and no `payment_id` |
| Money always balances | Deferred constraint trigger: debits = credits per transaction at `COMMIT`; ledger is append‑only |
| Tenant isolation | Composite FKs (`venue`, `ticket_type` can't cross organisations); RLS on ticketing PII tables via `SET LOCAL app.org_id / app.user_id` |
| Least privilege | `*_app` roles: no DDL, no `DELETE`, no RLS bypass |
| Custom role abuse | Trigger: a custom role can only be granted in its own organisation; no self‑granted platform role |
| History can't be rewritten | `forbid_mutation` triggers on ledger, transitions, consents, attendance, status history |

---

## 7. Scalability and high availability

**Per database cluster (each service)**
- PostgreSQL 18 on Kubernetes with the CloudNativePG operator (or a managed service): 1 primary + 2 replicas spread across 3 availability zones, automatic failover.
- **Synchronous quorum replication** (`synchronous_standby_names = 'ANY 1 (...)'`) for `ticketing_db` and `payment_db`, so a committed sale or payment survives losing the primary. Asynchronous for the rest.
- PgBouncer (transaction pooling) in front of each cluster; services use a separate read‑only DSN to the replicas for dashboards, lists and exports.
- Continuous WAL archiving and base backups to object storage (pgBackRest / Barman) for point‑in‑time recovery; restores are rehearsed on a schedule, plus a cross‑region standby for disaster recovery.
- Zero‑downtime migrations: expand → backfill → contract, `CREATE INDEX CONCURRENTLY`, no long locks; versioned with golang‑migrate / Atlas in CI.

**Scaling the data**
- **Read scaling**: Elasticsearch for discovery and suggestions; Redis for event pages, availability counts and permission sets; CDN for media.
- **Write scaling**: the shard key is `event_id` for ticketing (every hot table carries it), so the cluster can move to Citus or application sharding without remodelling. Payments shard by `organization_id`.
- **Partitioning**: `payment_transitions` and `notifications` are range‑partitioned by month (pg_partman). Old partitions are detached and archived, not `DELETE`d.
- **Flash sales on one hot event**: put a virtual waiting room at the edge and an atomic Redis counter (Lua) as an admission gate in front of the guarded Postgres `UPDATE`. Postgres stays the source of truth; Redis only sheds load. If one row's lock contention becomes the limit, split a ticket type's stock into N inventory buckets and pick one at random.
- **Hold expiry**: a sweeper using `FOR UPDATE SKIP LOCKED` on `reservations_expiry_idx`, safe to run on many replicas.

**Messaging**
- JetStream streams replicated across 3 nodes; consumers use explicit acks, `Nats-Msg-Id` de‑dup plus the `inbox_messages` table, a dead‑letter stream and versioned subjects (`*.v1`).

---

## 8. Security and privacy

- **Identity**: Keycloak (HA, its own database) handles login, MFA/TOTP, OTP, email verification and password reset. Services validate JWTs (short‑lived access tokens, rotating refresh tokens). CAPTCHA and rate limiting run at the gateway, keyed in Redis.
- **Encryption**: TLS everywhere, including to Postgres (`sslmode=verify-full`); disk encryption at rest; application‑level envelope encryption (Vault Transit or a cloud KMS) for phone numbers, holder emails, push tokens and online join links; per‑user data keys allow crypto‑shredding on erasure.
- **No secrets at rest**: invitation, access‑code and reset tokens are stored only as hashes; payment card data is never received; webhook payloads are redacted before they are stored.
- **Access**: one database role per service; humans use break‑glass, time‑boxed, audited access; `pgaudit` on production clusters.
- **Privacy**: soft delete then erasure through `privacy_requests`; IP addresses stored only as keyed hashes; exports expire and are audited; consent is an append‑only ledger.
- **Input safety**: `CHECK` constraints on slugs, codes, URLs (https only), MIME types and sizes; markdown sanitised on render; relative‑only links in in‑app notifications (no open redirects); uploaded media is malware‑scanned before it is served.

---

## 9. Running it locally

```bash
docker compose up -d        # PostgreSQL 18; creates the six service databases on first start

# apply one service's migrations (repeat per service with its own database)
cd ticketing-service
DATABASE_URL='postgres://postgres:pw@localhost:55432/ticketing_db?sslmode=disable' go run ./cmd/migrate

# run that service's database integration tests (uses a throw-away eh_test_* database)
EVENTHUB_TEST_PG='postgres://postgres:pw@localhost:55432/postgres?sslmode=disable' go test ./tests -v
```

| Service | Database | Migrations |
|---|---|---|
| auth-service | `identity_db` | `auth-service/migrations/` |
| authz-service | `org_db` | `authz-service/migrations/` |
| event-service | `event_db` | `event-service/migrations/` |
| ticketing-service | `ticketing_db` | `ticketing-service/migrations/` |
| payment-service | `payment_db` | `payment-service/migrations/` |
| notification-service | `notification_db` | `notification-service/migrations/` |
