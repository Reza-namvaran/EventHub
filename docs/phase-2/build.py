"""Builds the Phase 2 database report: HTML with inline SVG, then PDF via local headless Chrome.

Run from anywhere:  python3 docs/phase-2/build.py
"""
import os
import subprocess
import sys
import tempfile
from html import escape
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import figures as F  # noqa: E402

OUT_HTML = HERE / "eventhub-phase-2-database.html"
OUT_PDF = HERE / "eventhub-phase-2-database.pdf"
CHROME = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"

_fig = [0]


def fig(svg, caption, width=None):
    _fig[0] += 1
    style = f' style="width:{width};margin-left:auto;margin-right:auto"' if width else ""
    return f'<figure{style}>{svg}<figcaption><b>Figure {_fig[0]}.</b> {caption}</figcaption></figure>'


def table(head, rows, cls=""):
    h = "".join(f"<th>{c}</th>" for c in head)
    b = "".join("<tr>" + "".join(f"<td>{c}</td>" for c in r) + "</tr>" for r in rows)
    return f'<table class="{cls}"><thead><tr>{h}</tr></thead><tbody>{b}</tbody></table>'


def code(src, lang=""):
    return f'<pre class="{lang}"><code>{escape(src.strip())}</code></pre>'


def c(s):
    return f"<code>{escape(s)}</code>"


CSS = """
@page { size: A4; margin: 16mm 16mm 18mm 16mm; }
* { box-sizing: border-box; }
html { font-family: "Helvetica Neue", Helvetica, Arial, sans-serif; color: #1b2733; font-size: 10pt; line-height: 1.5; }
body { margin: 0; }
h1, h2, h3 { color: #12324a; line-height: 1.25; }
h2 { font-size: 16pt; margin: 0 0 8pt; padding-bottom: 4pt; border-bottom: 2px solid #1f5f8b; break-after: avoid; }
h3 { font-size: 12pt; margin: 14pt 0 6pt; break-after: avoid; }
p { margin: 0 0 7pt; }
section { break-before: page; }
section.flow { break-before: auto; margin-top: 18pt; }
ul, ol { margin: 0 0 8pt; padding-left: 16pt; }
li { margin-bottom: 2pt; }
code { font-family: Menlo, Consolas, monospace; font-size: 8.6pt; background: #eef2f6; padding: 0 3px; border-radius: 3px; }
pre { font-family: Menlo, Consolas, monospace; font-size: 8pt; line-height: 1.42; background: #f5f7fa; border: 1px solid #d3dbe3;
      border-left: 3px solid #1f5f8b; padding: 7pt 9pt; margin: 4pt 0 10pt; white-space: pre-wrap; tab-size: 4; break-inside: avoid; }
pre code { background: none; padding: 0; font-size: inherit; }
table { width: 100%; border-collapse: collapse; margin: 4pt 0 10pt; font-size: 8.8pt; break-inside: auto; }
thead { display: table-header-group; }
tr { break-inside: avoid; }
th { text-align: left; background: #1f5f8b; color: #fff; font-weight: 600; padding: 4pt 6pt; }
td { padding: 3.5pt 6pt; border-bottom: 1px solid #dde3ea; vertical-align: top; }
tbody tr:nth-child(even) td { background: #f7f9fb; }
td code { font-size: 8pt; }
table.tight td { padding: 2.5pt 6pt; }
figure { margin: 6pt 0 12pt; break-inside: avoid; }
figure svg { width: 100%; height: auto; display: block; }
figcaption { font-size: 8.8pt; color: #5b6b7a; margin-top: 4pt; text-align: center; }
.callout { background: #e8f0f7; border-left: 3px solid #1f5f8b; padding: 7pt 10pt; margin: 6pt 0 10pt; break-inside: avoid; }
.callout p:last-child { margin: 0; }
.cover { height: 255mm; display: flex; flex-direction: column; justify-content: space-between; }
.cover .band { background: #12324a; color: #fff; padding: 26mm 14mm 16mm; border-radius: 4px; }
.cover .band h1 { color: #fff; font-size: 30pt; margin: 0 0 6pt; }
.cover .band .sub { font-size: 14pt; color: #c7d9e8; margin: 0; }
.cover .meta { font-size: 10.5pt; }
a { color: #1f4e79; text-decoration: underline; word-break: break-all; }
.repo { padding: 6pt 10pt; background: #eef3f8; border-left: 3pt solid #2f5f8a; }
.cover .meta td { border: none; padding: 3pt 10pt 3pt 0; background: none !important; }
.cover .meta td:first-child { color: #5b6b7a; width: 34mm; }
.toc { columns: 1; font-size: 10.5pt; }
.toc li { margin-bottom: 4pt; }
.toc ol ol { margin-top: 3pt; font-size: 9.5pt; color: #3d4b58; }
.kpis { display: flex; gap: 8pt; margin: 8pt 0 12pt; }
.kpi { flex: 1; border: 1px solid #d3dbe3; border-radius: 6px; padding: 7pt 9pt; }
.kpi b { display: block; font-size: 17pt; color: #1f5f8b; }
.kpi span { font-size: 8.5pt; color: #5b6b7a; }
.small { font-size: 8.8pt; color: #5b6b7a; }
"""


# ---------------------------------------------------------------------------
def cover():
    return f"""
<div class="cover">
  <div class="band">
    <p class="sub">Internet Engineering · Project Phase 2</p>
    <h1>EventHub<br>Database Design and Implementation</h1>
    <p class="sub">Database-first PostgreSQL design for a microservice, hexagonal event management and ticketing platform</p>
  </div>
  <table class="meta">
    <tr><td>University</td><td>Bu-Ali Sina University</td></tr>
    <tr><td>Team</td><td>Reza Namvaran, Mahdi Sadeghi, Mahdi Koushanmehr</td></tr>
    <tr><td>Interns</td><td>Noora Panahi, Taha Sadeghi, Mohammad Amin Torkaman, Amir Nikan Majidi</td></tr>
    <tr><td>Repository</td><td><a href="https://github.com/Reza-namvaran/EventHub">https://github.com/Reza-namvaran/EventHub</a></td></tr>
    <tr><td>Approach</td><td>Database-first: hand-written SQL migrations, SQL queries run from Go with pgx (no ORM)</td></tr>
    <tr><td>Database</td><td>PostgreSQL 18, one database per microservice</td></tr>
    <tr><td>Date</td><td>30/12/2026</td></tr>
  </table>
</div>"""


def contents():
    return """
<section><h2>Contents</h2>
<ol class="toc">
<li>Summary</li>
<li>Architecture and where the database fits<ol><li>Microservices and database per service</li><li>Hexagonal layout</li></ol></li>
<li>Database selection<ol><li>Why PostgreSQL</li><li>Supporting stores</li><li>Alternatives considered</li><li>Why database-first</li></ol></li>
<li>Database structure<ol><li>Conventions shared by every table</li><li>How the databases stay in step</li>
<li>auth-service: identity_db</li><li>authz-service: org_db</li><li>event-service: event_db</li>
<li>ticketing-service: ticketing_db</li><li>payment-service: payment_db</li><li>notification-service: notification_db</li>
<li>Infrastructure tables in every database</li></ol></li>
<li>Key flows and lifecycles</li>
<li>Queries and the Go code that runs them</li>
<li>Integrity and security</li>
<li>Scalability and high availability</li>
<li>Running and testing</li>
<li>Appendix: repository map</li>
</ol></section>"""


def summary():
    return f"""
<section><h2>1. Summary</h2>
<p>EventHub lets organisations publish events and sell or give away tickets, and lets attendees find events, register, pay and
check in with a QR code. This phase delivers its database layer.</p>
<div class="kpis">
 <div class="kpi"><b>6</b><span>PostgreSQL databases, one per microservice</span></div>
 <div class="kpi"><b>43</b><span>business tables, plus 3 shared infrastructure tables in each database</span></div>
 <div class="kpi"><b>0</b><span>ORMs: every query is hand-written SQL run with pgx</span></div>
 <div class="kpi"><b>0</b><span>foreign keys across services: they share data only through events</span></div>
</div>
<p class="repo">Source code: <a href="https://github.com/Reza-namvaran/EventHub">https://github.com/Reza-namvaran/EventHub</a></p>
<p>We chose the <b>database-first</b> approach. For each service the repository contains:</p>
<ul>
<li><b>SQL scripts</b> that create the tables: {c("<service>/migrations/0001_common.sql")} and {c("0002_<service>.sql")};</li>
<li><b>the queries</b>, written as SQL constants in the PostgreSQL adapter: {c("internal/adapters/outbound/postgres/")};</li>
<li><b>the Go code that runs them</b>: the repository types behind each outbound port, a migration runner
({c("cmd/migrate")}) and integration tests ({c("tests/")}).</li>
</ul>
<div class="callout"><p><b>Design principle.</b> Every rule that would cost money or trust if broken (overselling a seat, admitting one ticket
twice, charging twice, an unbalanced ledger, one organisation reading another's attendees) is enforced by the database itself,
with constraints, guarded updates and row-level security. A bug in application code still cannot break these rules.</p></div>
</section>"""


def architecture():
    rows = [
        ("Authentication", c("auth-service"), c("identity_db"), "User profiles that mirror Keycloak accounts, platform roles, consent, privacy requests"),
        ("Organisation", c("authz-service"), c("org_db"), "Organisations, members, roles, permissions, invitations; answers permission checks"),
        ("Event", c("event-service"), c("event_db"), "Categories, venues, events, tags, media, search"),
        ("Ticketing", c("ticketing-service"), c("ticketing_db"), "Ticket types and stock, reservations, registrations, tickets, check-in, exports"),
        ("Payment", c("payment-service"), c("payment_db"), "Payments, gateway webhooks, refunds, double-entry ledger"),
        ("Notification", c("notification-service"), c("notification_db"), "Templates, preferences, delivery queue, in-app inbox"),
    ]
    return f"""
<section class="flow"><h2>2. Architecture and where the database fits</h2>
<p>The proposal describes EventHub as Go microservices, each built with hexagonal (ports and adapters) architecture, with PostgreSQL
as the primary store, Keycloak for identity and NATS JetStream for events. The database design follows that structure exactly.</p>
<h3>2.1 Microservices and database per service</h3>
<p>Each service owns one database and is the only thing allowed to connect to it. Another service that needs the data either calls the
owner's API or keeps its own copy, updated from the owner's events. This lets each service change its schema, scale and fail on its own.</p>
{fig(F.architecture(), "System architecture. Each service writes to its own database; changes leave through the outbox and NATS JetStream.")}
{table(["Proposal service", "Folder", "Database", "Owns"], rows)}
<h3>2.2 Hexagonal layout</h3>
<p>The database code lives only in the outbound adapter. Use cases and entities depend on port interfaces such as
{c("EventRepository")} or {c("TicketingRepository")}, never on pgx or SQL. The same layout is used in every service and matches
the {c("event-service")} skeleton already merged into {c("main")}.</p>
{fig(F.hexagonal(), "One service in hexagonal form. The PostgreSQL adapter implements the outbound ports; nothing in the core imports a driver.")}
</section>"""


def selection():
    reqs = [
        ("No overselling under heavy concurrent demand", "ACID transactions, row locks, guarded <code>UPDATE … WHERE sold + reserved + n &lt;= total</code>, CHECK constraints"),
        ("No duplicate registrations or double check-in", "Partial unique indexes, e.g. one confirmed registration per (event, user), one admission per ticket"),
        ("Organisations must never see each other's data", "Row-level security policies keyed on <code>app.org_id</code>; composite tenant-safe foreign keys"),
        ("Money must always add up", "Exact <code>bigint</code> minor units, a deferred constraint trigger that rejects an unbalanced ledger transaction"),
        ("Search by name, category, date, location, price", "Built-in full-text search (<code>tsvector</code>, <code>websearch_to_tsquery</code>) and <code>pg_trgm</code> suggestions"),
        ("Event-driven microservices", "Transactional outbox in the same transaction as the business change; JSONB payloads"),
        ("Time-ordered, globally unique keys", "Native <code>uuidv7()</code> in PostgreSQL 18: unique across services, index-friendly"),
        ("CSV and Excel export of attendees", "<code>COPY … TO STDOUT</code> streams large exports without loading them into memory"),
        ("High availability, backups, scaling", "Mature streaming replication, point-in-time recovery, partitioning, Kubernetes operators"),
    ]
    return f"""
<section><h2>3. Database selection</h2>
<h3>3.1 Why PostgreSQL</h3>
<p>We chose <b>PostgreSQL 18</b>, as named in the proposal. Ticketing is a transactional problem first: the hard part is making
sure that a seat is sold once, a ticket is admitted once and every payment is accounted for, even when many people act at the same
moment. PostgreSQL gives us strong guarantees for exactly this, plus features that would otherwise need separate systems.</p>
{table(["Requirement from the proposal", "PostgreSQL feature we rely on"], reqs)}
<h3>3.2 Supporting stores</h3>
<p>PostgreSQL is the <b>source of truth</b> for all six services. The proposal's other stores hold copies or short-lived data only,
so they can be lost and rebuilt without losing business data:</p>
<ul>
<li><b>Redis</b>: cache for event pages, short reservation holds and rate limits.</li>
<li><b>Elasticsearch</b> (optional): search read model fed from {c("event.*")} events; PostgreSQL search remains the fallback.</li>
<li><b>Object storage</b>: event images and generated CSV/Excel files; the database stores only their keys and checksums.</li>
<li><b>Keycloak</b>: passwords, MFA, OTP and reset tokens. None of these is stored in EventHub's databases.</li>
</ul>
<h3>3.3 Alternatives considered</h3>
{table(["Option", "Why not chosen"], [
    ("MySQL / MariaDB", "Viable, but lacks row-level security, partial indexes and deferred constraint triggers, which we use for tenant isolation, duplicate prevention and the ledger."),
    ("MongoDB", "Flexible documents, but the core data (stock, registrations, payments) is relational and needs multi-row transactions and constraints in one place."),
    ("One shared database for all services", "Simpler at first, but couples every service's schema and availability; it breaks the microservice boundaries in the proposal."),
])}
<h3>3.4 Why database-first (no ORM)</h3>
<ul>
<li>The safety rules are written as SQL (guarded updates, partial unique indexes, RLS). An ORM would hide or fight them.</li>
<li>Every query is visible, reviewable and testable, and has a stable plan; there is no generated SQL to tune after the fact.</li>
<li>The hexagonal ports already give the abstraction an ORM would provide, without leaking database types into the core.</li>
</ul>
</section>"""


def conventions():
    rows = [
        ("Primary keys", f"{c('uuid')} generated by {c('uuidv7()')}: time-ordered, unique across all databases, safe to expose in URLs"),
        ("Money", f"{c('bigint')} minor units plus {c('char(3)')} ISO currency; never floating point"),
        ("Time", f"{c('timestamptz')} stored in UTC; each event also keeps its IANA {c('time_zone')} for display"),
        ("Optimistic locking", f"{c('version')} column bumped by the {c('infra.touch_row')} trigger; updates send the version they read"),
        ("Soft delete", f"{c('deleted_at')} on user-facing records; unique indexes ignore deleted rows"),
        ("Enumerations", "PostgreSQL enum types for small fixed sets (statuses, kinds)"),
        ("Cross-service IDs", "Plain uuid columns with no foreign key; kept correct by events (dashed lines in the ERDs)"),
        ("Append-only history", f"{c('infra.forbid_mutation')} trigger blocks UPDATE and DELETE on history and ledger tables"),
        ("Personal data", "Phone numbers, recipient addresses and online-event links stored encrypted, with the key id beside them"),
    ]
    return f"""
<section><h2>4. Database structure</h2>
<p>This section describes each database: an entity-relationship diagram, then every table and its purpose. Each database has its own
PostgreSQL schema named after it ({c("identity")}, {c("org")}, {c("event")}, {c("ticketing")}, {c("payment")}, {c("notification")})
and a shared {c("infra")} schema for the outbox and inbox.</p>
<h3>4.1 Conventions shared by every table</h3>
{table(["Topic", "Convention"], rows)}
<h3>4.2 How the databases stay in step</h3>
<p>Because there are no foreign keys between databases, a service that needs another's data keeps a small local copy, updated from
events. For example, ticketing keeps {c("event_projection")} so it can check whether sales are open without calling event-service
on every purchase. Each copy records the {c("source_version")} it came from, so an old event arriving late cannot overwrite newer data.</p>
{fig(F.dataflow(), "Events that move data between the databases. Highlighted arrows are the checkout path.")}
</section>"""


def svc_section(num, title, intro, svg, caption, rows, extra="", width=None):
    return f"""
<section><h3 style="font-size:14pt;margin-top:0">4.{num} {title}</h3>
<p>{intro}</p>
{fig(svg, caption, width)}
{table(["Table", "Purpose"], rows, "tight")}
{extra}
</section>"""


def structure():
    out = [conventions()]
    out.append(svc_section(3, "auth-service: identity_db",
        "Keycloak holds credentials; identity_db holds the EventHub profile linked to the Keycloak account by its subject id.",
        F.erd_auth(), "auth-service ERD.", [
            (c("users"), "One row per person: Keycloak subject, email (case-insensitive), encrypted phone, display name, status, MFA flag."),
            (c("user_platform_roles"), "Platform-wide roles (platform admin, support agent), with who granted them, why and until when."),
            (c("user_consents"), "Append-only record of consent given or withdrawn, per purpose and policy version."),
            (c("privacy_requests"), "Data export and erasure requests with a due date, so they are handled on time."),
        ]))
    out.append(svc_section(4, "authz-service: org_db",
        "The proposal's Organisation service. Roles bundle permissions such as <code>ticket.scan</code>; system roles have no organisation and are shared by all.",
        F.erd_authz(), "authz-service ERD.", [
            (c("organizations"), "Organisers (company, university, association, individual): slug, default currency, status, owner."),
            (c("organization_members"), "Who belongs to which organisation, and whether they are invited, active or suspended."),
            (c("roles"), "Named sets of permissions: system roles (owner, admin, staff, scanner) and custom roles per organisation."),
            (c("permissions"), "The fixed catalogue of permission keys, e.g. <code>event.publish</code>, <code>ticket.scan</code>, <code>attendee.export</code>."),
            (c("role_permissions"), "Which permissions each role grants."),
            (c("member_roles"), "Which roles each member holds in an organisation. A composite key ties it to a real member of that same organisation."),
            (c("invitations"), "Email invitations with a hashed one-time token, role and expiry."),
        ]))
    out.append(svc_section(5, "event-service: event_db",
        "The public catalogue. <code>search_vector</code> is a generated column over title, summary and description, indexed for full-text search.",
        F.erd_event(), "event-service ERD.", [
            (c("categories"), "Hierarchical categories (conference, workshop, concert, ...)."),
            (c("venues"), "Reusable places owned by an organisation, with address, coordinates, time zone and capacity."),
            (c("events"), "The event itself: organisation, category, venue, format, visibility, status, times, capacity, lowest price, search vector."),
            (c("event_status_history"), "Append-only log of every status change (draft, published, cancelled, ...) and who made it."),
            (c("event_online_access"), "Encrypted join link for online events, revealed only to ticket holders from a set time."),
            (c("event_media"), "Cover and gallery images: storage key, type, checksum, alt text, virus-scan status."),
            (c("tags"), "Free tags used for discovery."),
            (c("event_tags"), "Many-to-many link between events and tags."),
            (c("event_access_codes"), "Hashed codes that unlock private events, with use limits and expiry."),
        ]))
    out.append(svc_section(6, "ticketing-service: ticketing_db",
        "The heart of the system. Stock lives in counters guarded by CHECK constraints; one reservation becomes one registration with one ticket per seat.",
        F.erd_ticketing(), "ticketing-service ERD.", [
            (c("event_projection"), "Local copy of the event fields ticketing needs (status, times), updated from <code>event.*</code> events."),
            (c("event_inventory"), "Event-wide capacity with <code>reserved</code> and <code>sold</code> counters; CHECK keeps their sum within capacity."),
            (c("ticket_types"), "Ticket categories (free, standard, VIP, student) with price, sales window, per-order and per-user limits and stock counters."),
            (c("reservations"), "A held order: user, holder name, total, 10-minute expiry, payment link, idempotency key."),
            (c("reservation_items"), "Quantity and price of each ticket type in a reservation, fixed at the moment of reserving."),
            (c("registrations"), "A confirmed booking. At most one confirmed registration per user per event."),
            (c("tickets"), "One per seat: holder, 10-character code, QR nonce and signing key id, status, check-in time."),
            (c("check_in_devices"), "Registered door scanners and their public keys; revocable."),
            (c("attendance_records"), "Every scan with its result. A partial unique index allows only one <i>admitted</i> record per ticket."),
            (c("export_jobs"), "CSV/Excel attendee exports: status, file location, expiry."),
        ], width="84%"))
    out.append(svc_section(7, "payment-service: payment_db",
        "Card details never reach EventHub: the attendee pays on the gateway's hosted page. Money is recorded twice: on the payment and in a double-entry ledger.",
        F.erd_payment(), "payment-service ERD.", [
            (c("payments"), "One attempt to pay for a reservation: amount, currency, status, gateway reference, refunded amount. Only one live payment per reservation."),
            (c("payment_transitions"), "Append-only history of status changes, partitioned by month."),
            (c("gateway_webhooks"), "Every webhook received, stored before processing; a unique (provider, event id) ignores replays."),
            (c("refunds"), "Full or partial refunds with reason, status and idempotency key; total refunded can never exceed the payment."),
            (c("ledger_accounts"), "Accounts such as gateway clearing, organiser payable, platform fees, per organisation and currency."),
            (c("ledger_transactions"), "A capture or refund posting; a correction is a new transaction that reverses the old one."),
            (c("ledger_entries"), "Debit and credit lines. A deferred trigger rejects any transaction whose debits and credits differ."),
        ]))
    out.append(svc_section(8, "notification-service: notification_db",
        "Turns events from the other services into email, SMS, push and in-app messages, respecting each user's preferences.",
        F.erd_notification(), "notification-service ERD.", [
            (c("templates"), "Versioned message templates per key, channel and language; one active revision at a time."),
            (c("notifications"), "Delivery queue and history: recipient (encrypted), template and variables, status, retries with back-off. Partitioned by month."),
            (c("preferences"), "Opt-in or opt-out per category and channel. Security messages and receipts cannot be switched off."),
            (c("devices"), "Push tokens (stored hashed) per user and platform."),
            (c("suppressions"), "Addresses that bounced or complained; nothing is sent to them."),
            (c("inbox_items"), "Messages shown inside the app, with read time."),
        ]))
    out.append(f"""
<section class="flow"><h3>4.9 Infrastructure tables in every database</h3>
{table(["Table", "Purpose"], [
    (c("infra.outbox_events"), "Events written in the same transaction as the business change. A relay publishes them to NATS JetStream with the row id as <code>Nats-Msg-Id</code>, so a crash can never lose or duplicate an event."),
    (c("infra.inbox_messages"), "Ids of events this service has already processed, so redelivered messages are ignored."),
    (c("infra.idempotency_keys"), "Results of earlier API requests by key, so a retried request returns the original answer instead of acting twice."),
    (c("public.schema_migrations"), "Which migration files have run, with a SHA-256 checksum so an edited migration is detected."),
])}
</section>""")
    return "".join(out)


def flows():
    return f"""
<section><h2>5. Key flows and lifecycles</h2>
<p>The checkout crosses three services and two databases. Each step is one local transaction that also writes its outbox event, so
the flow either completes or can be retried safely from where it stopped.</p>
{fig(F.sequence(), "Checkout sequence from reservation to emailed ticket.")}
</section>
<section><h3 style="margin-top:0">Status lifecycles</h3>
<p>Each main record moves through a small set of statuses. The diagrams show the transitions out of the central status.</p>
{fig(F.states(), "Status lifecycles. Each transition is a guarded UPDATE that only succeeds from the expected current status.")}
<p>Because transitions are written as {c("UPDATE … WHERE status = '<expected>'")}, two workers acting on the same row at the same
moment cannot both succeed: one updates the row, the other finds nothing to update and reports a conflict.</p>
</section>"""


RESERVE_SQL = """
-- Reserves n of one ticket type only if every rule still holds at this instant.
UPDATE ticketing.ticket_types t
   SET quantity_reserved = t.quantity_reserved + $3
 WHERE t.id = $1 AND t.event_id = $2
   AND t.status = 'on_sale' AND t.deleted_at IS NULL
   AND (t.sales_start_at IS NULL OR t.sales_start_at <= now())
   AND (t.sales_end_at   IS NULL OR t.sales_end_at   >  now())
   AND $3 BETWEEN t.min_per_order AND t.max_per_order
   AND (t.quantity_total IS NULL
        OR t.quantity_sold + t.quantity_reserved + $3 <= t.quantity_total)
RETURNING t.price_minor, t.currency, t.max_per_user;

-- Event-wide capacity across all ticket types.
UPDATE ticketing.event_inventory
   SET reserved = reserved + $2
 WHERE event_id = $1 AND reserved + sold + $2 <= capacity;
"""

RESERVE_GO = """
func (r *TicketingRepository) Reserve(ctx context.Context,
	req entities.ReserveRequest) (entities.Reservation, error) {
	// Sorted by id: concurrent orders lock rows in the same order.
	items, err := normaliseItems(req.Items)
	...
	err = WithTx(ctx, r.pool, Scope{UserID: req.UserID}, func(tx pgx.Tx) error {
		// 1. Same Idempotency-Key again: return the original reservation.
		// 2. Is the event selling now? (salesOpenSQL on event_projection)
		// 3. Already registered? Fail fast before touching stock.
		for _, it := range items {
			var price int64
			var cur string
			var maxPerUser *int16
			err := tx.QueryRow(ctx, reserveTicketTypeSQL,
				it.TicketTypeID, req.EventID, it.Quantity).
				Scan(&price, &cur, &maxPerUser)
			if errors.Is(err, pgx.ErrNoRows) {
				// ErrSoldOut, ErrSalesClosed, ...
				return r.whyNotReservable(ctx, tx, req.EventID, it)
			}
			if err != nil {
				return Translate(err)
			}
			...
		}
		// 5. Event capacity, per-user limit, INSERT reservation
		//    and items, outbox event.
		...
	})
	return res, err
}
"""

ADMIT_SQL = """
UPDATE ticketing.tickets
   SET status = 'checked_in', checked_in_at = now()
 WHERE id = $1 AND event_id = $2 AND organization_id = $4 AND status = 'valid'
   AND ($3::bytea IS NULL OR qr_nonce = $3)
RETURNING holder_name, checked_in_at, ticket_type_id;
"""

SEARCH_SQL = """
SELECT e.id, e.organization_id, e.slug, e.title, e.summary, e.format, e.starts_at, e.time_zone,
       v.city, c.slug, e.price_from_minor, e.price_currency,
       CASE WHEN $1 = '' THEN 0
            ELSE ts_rank_cd(e.search_vector, websearch_to_tsquery('simple', $1)) END
  FROM event.events e
  JOIN event.categories c ON c.id = e.category_id
  LEFT JOIN event.venues v ON v.id = e.venue_id
 WHERE e.status = 'published' AND e.visibility = 'public' AND e.deleted_at IS NULL
   AND e.ends_at > now()
   AND ($1 = ''                 OR e.search_vector @@ websearch_to_tsquery('simple', $1))
   AND ($2 = ''                 OR c.slug = $2)
   AND ($3::timestamptz IS NULL OR e.starts_at >= $3)
   AND ($4::timestamptz IS NULL OR e.starts_at <  $4)
   AND ($5 = ''                 OR lower(v.city) = lower($5))
   AND ($7::bigint IS NULL      OR e.price_from_minor <= $7)
   AND ($10::timestamptz IS NULL OR (e.starts_at, e.id) > ($10, $11::uuid))   -- keyset paging
 ORDER BY e.starts_at, e.id
 LIMIT $12;
"""

WITHTX_GO = """
// WithTx runs fn in one transaction with the caller's tenant scope applied,
// and retries on serialization failure or deadlock.
func WithTx(ctx context.Context, pool *pgxpool.Pool, scope Scope, fn func(tx pgx.Tx) error) error {
	const maxAttempts = 3
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			// set_config(..., true) lasts only for this transaction; RLS policies read it.
			if err := applyScope(ctx, tx, scope); err != nil {
				return err
			}
			return fn(tx)
		})
		if !isRetryable(err) { // 40001 serialization_failure, 40P01 deadlock_detected
			return err
		}
		time.Sleep(time.Duration(attempt*attempt) * 10 * time.Millisecond)
	}
	return err
}
"""

ERRORS_GO = """
// Translate maps PostgreSQL errors to the port's errors, so use cases never see SQLSTATE codes.
switch pgErr.Code {
case "23505": return ErrConflict          // unique_violation: duplicate registration, replayed webhook
case "23514": return ErrInvariant         // check_violation: oversell, refund > amount
case "23503": return ErrInvalidReference  // foreign_key_violation
case "42501": return ErrForbidden         // insufficient_privilege / RLS
}
"""


def queries():
    return f"""
<section><h2>6. Queries and the Go code that runs them</h2>
<p>All SQL lives as constants next to the Go code that runs it in each service's {c("internal/adapters/outbound/postgres/")} folder.
Every statement is parameterised ({c("$1")}, {c("$2")}, ...), never built by joining strings, so it cannot be injected. The
examples below are taken from the repository.</p>
<h3>6.1 Reserving tickets without overselling</h3>
<p>The check and the change happen in one statement. If another buyer took the last seat a moment earlier, the {c("WHERE")} no
longer matches, no row is returned and the buyer gets <i>sold out</i>. No lock is held while the user thinks, and the CHECK
constraint on the table is a second line of defence.</p>
{code(RESERVE_SQL)}
<p class="small">File: {c("ticketing-service/internal/adapters/outbound/postgres/ticketing_repository.go")}</p>
{code(RESERVE_GO)}
<h3>6.2 Checking in at the door</h3>
<p>A ticket moves from {c("valid")} to {c("checked_in")} exactly once. The QR nonce must match, so an old screenshot of a reissued
ticket is rejected. A second scan updates nothing and is recorded as <i>already used</i>. The scan runs with the
organisation's scope only, and every lookup filters on {c("organization_id")}, so a scanner can never admit a ticket that belongs
to another organisation, not even one they hold themselves.</p>
{code(ADMIT_SQL)}
<h3>6.3 Searching events</h3>
<p>One static query serves every combination of filters: an empty parameter switches its filter off. Paging uses the last
({c("starts_at")}, {c("id")}) seen rather than {c("OFFSET")}, so page 100 is as fast as page 1.</p>
{code(SEARCH_SQL)}
<p class="small">File: {c("event-service/internal/adapters/outbound/postgres/event_repository.go")} (some filters omitted here for space).</p>
<h3>6.4 Transactions, tenant scope and errors</h3>
{code(WITHTX_GO)}
{code(ERRORS_GO)}
<h3>6.5 Migrations</h3>
<p>Each service embeds its SQL files with {c("//go:embed *.sql")} and applies them at start-up or with {c("go run ./cmd/migrate")}.
The runner takes a PostgreSQL advisory lock so two replicas starting together cannot both migrate, applies each file in its own
transaction, and refuses to start if an applied file has changed since (SHA-256 checksum).</p>
</section>"""


def security():
    rows = [
        ("Overselling", "Guarded UPDATE + CHECK (<code>sold + reserved &lt;= total</code>) on ticket type and event inventory"),
        ("Duplicate registration", "Partial unique index on (event_id, user_id) where status is confirmed; one open checkout per user and event"),
        ("Double check-in", "Guarded UPDATE from <code>valid</code>, plus a partial unique index: one <i>admitted</i> attendance record per ticket"),
        ("Duplicate requests and messages", "Idempotency keys on reservations, payments and refunds; inbox table for events; webhook (provider, event id) unique"),
        ("Charging twice", "Partial unique index: one live payment per reservation; status moves only by guarded transitions"),
        ("Unbalanced money", "Deferred constraint trigger: debits must equal credits in every ledger transaction; ledger rows are append-only"),
        ("Cross-organisation access", "Row-level security on tenant tables using <code>app.org_id</code>; composite foreign keys include organization_id"),
        ("Over-privileged application", "Each service connects as its own <code>*_app</code> role with only the grants it needs; no DDL, no superuser"),
        ("Leaked personal data", "Phone, recipient and online links encrypted; tokens and codes stored only as hashes; credentials only in Keycloak"),
        ("Forged or copied tickets", "QR payload signed with Ed25519; reissuing rotates the nonce so earlier copies stop working"),
        ("SQL and CSV injection", "Parameterised queries only; exported cells starting with = + - @ are neutralised"),
        ("Tampering with history", "UPDATE/DELETE blocked by trigger on status history, consents, transitions and ledger"),
    ]
    return f"""
<section><h2>7. Integrity and security</h2>
<p>The table maps each risk to the database mechanism that prevents it. These hold even if a request skips the application's own checks.</p>
{table(["Risk", "Prevented by"], rows)}
</section>"""


def scaling():
    return f"""
<section class="flow"><h2>8. Scalability and high availability</h2>
<p>The schema is designed so that the deployment can grow without changing it. The design for production:</p>
<ul>
<li><b>Replication and failover.</b> Each database runs as a primary with two replicas in different availability zones, managed by a
Kubernetes operator (CloudNativePG). If the primary fails, a replica is promoted automatically.</li>
<li><b>No lost sales.</b> ticketing_db and payment_db use synchronous replication: a sale or payment is confirmed only after a
second copy has it.</li>
<li><b>Read scaling.</b> Searches and dashboards can read from replicas ({c("NewEventRepository(primary, replica)")} already takes both).</li>
<li><b>Connection pooling.</b> PgBouncer in front of each primary; pgx pools in each service.</li>
<li><b>Backups.</b> Continuous WAL archiving with pgBackRest for point-in-time recovery, tested by regular restores.</li>
<li><b>Large tables.</b> {c("payment_transitions")} and {c("notifications")} are partitioned by month, so old months can be archived or dropped cheaply.</li>
<li><b>Growth beyond one server.</b> Every ticketing table carries {c("event_id")}, so ticketing can later be sharded by event (for example with Citus).</li>
<li><b>Flash sales.</b> For one very popular event, a Redis admission queue limits how many buyers reach the database at once;
the database remains the final judge of stock.</li>
<li><b>Background jobs.</b> Hold expiry, outbox relay and notification sending use {c("FOR UPDATE SKIP LOCKED")}, so several workers can run
without blocking each other or processing a row twice.</li>
</ul>
</section>"""


def running():
    return f"""
<section><h2>9. Running and testing</h2>
<h3>9.1 Start PostgreSQL</h3>
{code('''docker compose up -d        # PostgreSQL 18 on 127.0.0.1:55432, creates the six databases''')}
<h3>9.2 Apply a service's migrations</h3>
{code('''cd ticketing-service
export DATABASE_URL='postgres://postgres:pw@localhost:55432/ticketing_db?sslmode=disable'
go run ./cmd/migrate''')}
<h3>9.3 Run the integration tests</h3>
<p>Each service has tests in {c("tests/")} that create a fresh database, apply the migrations and exercise the repository through its
port. They are skipped unless {c("EVENTHUB_TEST_PG")} is set.</p>
{code('''cd ticketing-service
export EVENTHUB_TEST_PG='postgres://postgres:pw@localhost:55432/postgres?sslmode=disable'
go test ./tests -v''')}
<p>What the tests cover, by service:</p>
{table(["Service", "Behaviour tested"], [
    ("ticketing", "30 concurrent buyers race for 8 VIP seats and exactly 8 win; event-wide capacity; free registration is idempotent with no duplicates; unpaid holds expire and return stock; per-user limit; paid confirmation from a payment event; check-in; dashboard, attendee list and CSV export; least privilege"),
    ("payment", "Redirect and webhook race on one payment and exactly one capture is booked; refunds never exceed the amount paid; the ledger cannot be changed by the service role; abandoned checkouts expire"),
    ("event", "Venues and drafts, optimistic locking, publishing with the fields ticketing needs, search and suggestions, cancellation, no access to another organisation's events"),
    ("authz", "Organisations, members, invitations, roles and permission checks, including the team's existing <code>CheckPermissionUseCase</code> backed by PostgreSQL"),
    ("auth", "Profile created and updated from Keycloak, optimistic locking, email verification, platform roles, consent records"),
    ("notification", "Preferences (security messages cannot be switched off), queue claiming, failures and retries, bounced addresses suppressed, in-app inbox"),
])}
<h3>9.4 Results</h3>
<p>On 30/12/2026 all six suites passed against PostgreSQL 18.7 in Docker, with no tests skipped. The ticketing and payment suites,
which contain the concurrency races, also passed five runs in a row with Go's race detector ({c("go test -count=5 -race")}).</p>
<p>The first run found three defects, which were fixed before this report was finalised:</p>
<ul>
<li><b>Check-in scope:</b> door scans passed the scanner's user ID to row-level security, so staff could find their own ticket while
scanning for another organisation. Check-in now acts for the organisation only and filters every lookup by {c("organization_id")}.</li>
<li><b>Parameter types:</b> two queries used one parameter both as an enum value and in a text comparison, which PostgreSQL rejects.
Explicit casts fixed them.</li>
<li><b>Typo-tolerant suggestions:</b> the query compared the input with the whole title, so a typo such as <i>golng</i> scored too low
to match. It now uses {c("word_similarity")}, which compares with the closest word.</li>
</ul>
</section>"""


def appendix():
    tree = """
EventHub/
├── docker-compose.yml          PostgreSQL 18 for local development
├── deploy/postgres/init/       creates the six databases
├── docs/database/README.md     full ERD document (Mermaid)
├── docs/phase-2/               this report: build.py, diagrams.py, figures.py
├── auth-service/               identity_db
├── authz-service/              org_db
├── event-service/              event_db
├── ticketing-service/          ticketing_db
├── payment-service/            payment_db
└── notification-service/       notification_db

Inside every <name>-service/:
├── migrations/                             0001_common.sql, 0002_<svc>.sql, embed.go
├── cmd/migrate/main.go                     applies the migrations
├── internal/domain/entities/               entities and business errors
├── internal/application/ports/outbound/    repository ports and errors
├── internal/adapters/outbound/postgres/    SQL queries run with pgx
├── internal/infrastructure/database/       migration runner
└── tests/                                  integration tests
"""
    return f"""
<section class="flow"><h2>Appendix: repository map</h2>
<p>Every path below is relative to <a href="https://github.com/Reza-namvaran/EventHub">https://github.com/Reza-namvaran/EventHub</a>.</p>
{code(tree)}
</section>"""


def build():
    body = cover() + contents() + summary() + architecture() + selection() + structure() + flows() + queries() + security() + scaling() + running() + appendix()
    html = f"""<!DOCTYPE html><html lang="en-GB"><head><meta charset="utf-8">
<title>EventHub · Phase 2 · Database Design and Implementation</title><style>{CSS}</style></head><body>{body}</body></html>"""
    OUT_HTML.write_text(html, encoding="utf-8")
    print("wrote", OUT_HTML)
    if not os.path.exists(CHROME):
        print("Google Chrome not found; open the HTML and print to PDF instead.")
        return
    with tempfile.TemporaryDirectory() as prof:
        subprocess.run([CHROME, "--headless=new", "--disable-gpu", "--no-pdf-header-footer", f"--user-data-dir={prof}",
                        f"--print-to-pdf={OUT_PDF}", OUT_HTML.as_uri()], check=True, capture_output=True, timeout=120)
    print("wrote", OUT_PDF)


if __name__ == "__main__":
    build()
