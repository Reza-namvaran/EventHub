"""The report's figures, drawn as inline SVG."""
from diagrams import (ACCENT, INK, LINE, QUIET, Table, arrow, box, cylinder, legend, rel, svg, t)

W = 900


# ---------------------------------------------------------------------------
def architecture():
    b = []
    b.append(box(300, 16, 300, 46, "Web client", ["React + TypeScript + Tailwind CSS"]))
    b.append(box(250, 92, 400, 50, "API gateway", ["REST entry point · JWT validation · rate limits · CAPTCHA"]))
    b.append(box(700, 92, 180, 50, "Keycloak", ["login, MFA / OTP, tokens"]))
    b.append(arrow([(450, 62), (450, 92)]))
    b.append(arrow([(650, 117), (700, 117)], dashed=True))
    services = [("auth-service", "user profiles"), ("authz-service", "orgs, roles"), ("event-service", "catalogue, search"),
                ("ticketing-service", "stock, tickets"), ("payment-service", "payments, ledger"), ("notification-service", "email, inbox")]
    dbs = ["identity_db", "org_db", "event_db", "ticketing_db", "payment_db", "notification_db"]
    b.append(f'<path d="M450 142 V160 M96 160 H804" fill="none" stroke="{LINE}" stroke-width="1.3"/>')
    b.append(t(462, 156, "REST / gRPC", 9.5, 400, QUIET))
    for i, (name, sub) in enumerate(services):
        x = 24 + i * 144
        cx = x + 66
        b.append(arrow([(cx, 160), (cx, 182)]))
        b.append(box(x, 182, 132, 54, name, [sub], title_size=11.5, line_size=10))
        b.append(f'<path d="M{cx - 14} 236 V262" stroke="{LINE}" stroke-width="1.3"/>')
        b.append(cylinder(cx - 14, 262, 118, 56, dbs[i], accent=(i == 3)))
        b.append(arrow([(cx - 14, 318), (cx - 14, 356)]))
        b.append(arrow([(cx + 56, 356), (cx + 56, 236)], dashed=True))
    b.append(box(24, 356, 852, 44, "NATS JetStream", ["domain events  identity.*  org.*  event.*  ticketing.*  payment.*"], accent=True, title_size=12))
    b.append(t(24, 418, "Solid down: each database's outbox is relayed to NATS.  Dashed up: services consume the events they need.", 9.5, 400, QUIET))
    b.append(t(24, 446, "Supporting and external systems", 11, 600, INK))
    ext = [("Redis", "cache, holds, rate limits"), ("Elasticsearch", "search read model, optional"), ("Object storage", "event images, CSV exports"),
           ("Payment gateway", "hosted checkout, webhooks"), ("Email / SMS provider", "used by notification-service")]
    for i, (n, s) in enumerate(ext):
        b.append(box(24 + i * 172, 456, 160, 48, n, [s], title_size=11.5, line_size=9.5))
    return svg(W, 520, "".join(b), "EventHub architecture: six services, six databases, one event bus")


# ---------------------------------------------------------------------------
def hexagonal():
    b = []
    b.append(f'<rect x="20" y="20" width="200" height="250" rx="10" fill="none" stroke="{LINE}" stroke-dasharray="4 4"/>')
    b.append(t(120, 42, "Inbound adapters", 12, 600, INK, "middle"))
    b.append(box(36, 60, 168, 70, "HTTP handlers", ["adapters/inbound/http"], line_size=9.5))
    b.append(box(36, 150, 168, 70, "Event consumers", ["NATS subscriptions"], line_size=9.5))
    b.append(f'<rect x="250" y="20" width="400" height="250" rx="10" fill="#f8fafc" stroke="{ACCENT}" stroke-width="1.5"/>')
    b.append(t(450, 42, "Application core (no database code)", 12, 600, INK, "middle"))
    b.append(box(270, 60, 170, 70, "Use cases", ["application/usecases"], line_size=9.5))
    b.append(box(270, 150, 170, 70, "Entities", ["domain/entities"], line_size=9.5))
    b.append(box(462, 60, 170, 160, "Outbound ports", ["application/ports/outbound", "", "EventRepository", "TicketingRepository", "TicketSigner", "errors: ErrNotFound, ..."], accent=True, line_size=9.5))
    b.append(f'<rect x="680" y="20" width="200" height="250" rx="10" fill="none" stroke="{LINE}" stroke-dasharray="4 4"/>')
    b.append(t(780, 42, "Outbound adapters", 12, 600, INK, "middle"))
    b.append(box(696, 60, 168, 70, "PostgreSQL", ["adapters/outbound/postgres", "SQL + pgx"], accent=True, line_size=9.5))
    b.append(box(696, 150, 168, 70, "Ed25519 signer", ["adapters/outbound/crypto"], line_size=9.5))
    b.append(arrow([(204, 95), (270, 95)]))
    b.append(arrow([(204, 185), (230, 185), (230, 110), (270, 110)]))
    b.append(arrow([(355, 130), (355, 150)]))
    b.append(arrow([(440, 95), (462, 95)]))
    b.append(arrow([(696, 95), (632, 95)], dashed=True))
    b.append(arrow([(696, 185), (632, 185)], dashed=True))
    b.append(t(656, 84, "implements", 8.5, 400, QUIET, "middle"))
    b.append(f'<path d="M780 270 V292" stroke="{LINE}" stroke-width="1.3"/>')
    b.append(cylinder(780, 292, 150, 56, "<service>_db", "PostgreSQL 18", accent=True))
    b.append(t(20, 320, "Dependencies point inward: the core imports no driver.", 11, 600, INK))
    b.append(t(20, 338, "Swapping PostgreSQL for a fake in tests means swapping one adapter.", 10, 400, QUIET))
    return svg(W, 360, "".join(b), "Hexagonal layout of one service and where the database code lives")


# ---------------------------------------------------------------------------
def dataflow():
    b = []
    cyl = {"identity": (130, 40), "org": (450, 40), "event": (770, 40), "notification": (130, 250), "payment": (450, 250), "ticketing": (770, 250)}
    svc = {"identity": "auth-service", "org": "authz-service", "event": "event-service", "notification": "notification-service",
           "payment": "payment-service", "ticketing": "ticketing-service"}
    for k, (cx, y) in cyl.items():
        b.append(cylinder(cx, y, 170, 64, f"{k}_db", svc[k], accent=k in ("ticketing", "payment")))
    b.append(arrow([(215, 72), (365, 72)], "identity.user.registered", 290, 64))
    b.append(arrow([(535, 72), (685, 72)], "org.organization.*", 610, 64))
    b.append(arrow([(750, 104), (750, 250)], "event.event.*", 742, 180, anchor="end"))
    b.append(arrow([(790, 250), (790, 104)], "ticketing.price.*", 798, 180, anchor="start"))
    b.append(arrow([(685, 274), (535, 274)], "ticketing.reservation.*", 610, 266, accent=True))
    b.append(arrow([(535, 298), (685, 298)], "payment.payment.*", 610, 314, accent=True))
    b.append(arrow([(365, 282), (215, 282)], "payment.refund.*", 290, 274))
    b.append(arrow([(700, 102), (510, 250)], "event.event.cancelled", 624, 150, anchor="end"))
    b.append(arrow([(390, 102), (200, 250)], "org.invitation.created", 314, 150, anchor="end"))
    b.append(arrow([(770, 314), (770, 372), (130, 372), (130, 316)], "ticketing.registration.confirmed", 450, 364))
    return svg(W, 392, "".join(b), "Services share data only through events on NATS JetStream")


# ---------------------------------------------------------------------------
def erd_auth():
    users = Table("users", 40, 50, 260, [("PK", "id", "uuid v7"), ("UK", "idp_subject", "text"), ("UK", "email", "citext"),
                                         ("", "email_verified_at", "timestamptz"), ("", "phone_ciphertext", "bytea"),
                                         ("", "display_name", "text"), ("", "status", "user_status"), ("", "mfa_enrolled", "bool"),
                                         ("", "data_key_id", "text"), ("", "version", "int")])
    roles = Table("user_platform_roles", 580, 30, 280, [("PK,FK", "user_id", "uuid"), ("PK", "role", "platform_role"),
                                                         ("FK", "granted_by", "uuid"), ("", "reason", "text"), ("", "expires_at", "timestamptz")])
    consents = Table("user_consents", 580, 165, 280, [("PK", "id", "uuid"), ("FK", "user_id", "uuid"), ("", "purpose", "consent_purpose"),
                                                      ("", "policy_version", "text"), ("", "granted", "bool"), ("", "recorded_at", "timestamptz")])
    privacy = Table("privacy_requests", 580, 316, 280, [("PK", "id", "uuid"), ("FK", "user_id", "uuid"), ("", "kind", "export | erasure"),
                                                        ("", "status", "request_status"), ("", "due_at", "timestamptz"), ("", "completed_at", "timestamptz")])
    b = [rel(users, roles, "r", "l", "1", "N", fa=0.25, mid=410), rel(users, consents, "r", "l", "1", "N", fa=0.5, mid=470),
         rel(users, privacy, "r", "l", "1", "N", fa=0.75, mid=440)]
    b += [x.draw() for x in (users, roles, consents, privacy)]
    b.append(legend(40, 474))
    return svg(W, 490, "".join(b), "auth-service ERD")


def erd_authz():
    org = Table("organizations", 30, 40, 250, [("PK", "id", "uuid"), ("UK", "slug", "citext"), ("", "kind", "org_kind"), ("", "name", "text"),
                                                ("", "default_currency", "char(3)"), ("", "status", "org_status"), ("", "owner_user_id", "uuid"),
                                                ("", "verified_at", "timestamptz"), ("", "version", "int")])
    mem = Table("organization_members", 330, 40, 250, [("PK,FK", "organization_id", "uuid"), ("PK", "user_id", "uuid"),
                                                        ("", "status", "member_status"), ("", "invited_by", "uuid"), ("", "joined_at", "timestamptz")])
    mr = Table("member_roles", 630, 40, 250, [("PK,FK", "organization_id", "uuid"), ("PK,FK", "user_id", "uuid"),
                                              ("PK,FK", "role_id", "uuid"), ("", "granted_by", "uuid"), ("", "granted_at", "timestamptz")])
    inv = Table("invitations", 30, 290, 250, [("PK", "id", "uuid"), ("FK", "organization_id", "uuid"), ("", "email", "citext"),
                                              ("FK", "role_id", "uuid"), ("UK", "token_hash", "bytea"), ("", "status", "inv_status"),
                                              ("", "expires_at", "timestamptz")])
    roles = Table("roles", 330, 290, 250, [("PK", "id", "uuid"), ("FK", "organization_id", "NULL = system"), ("UK", "key", "text"),
                                           ("", "name", "text"), ("", "is_system", "bool")])
    rp = Table("role_permissions", 630, 290, 250, [("PK,FK", "role_id", "uuid"), ("PK,FK", "permission_key", "text")])
    perm = Table("permissions", 630, 420, 250, [("PK", "key", "e.g. ticket.scan"), ("", "description", "text")])
    b = [rel(org, mem, "r", "l", "1", "N", fa=0.2, fb=0.3),
         rel(mem, mr, "r", "l", "1", "N", fa=0.5, fb=0.5),
         rel(roles, mr, "t", "b", "1", "N", fa=0.5, fb=0.5, mid=250),
         rel(org, inv, "b", "t", "1", "N", fa=0.5, fb=0.5),
         rel(org, roles, "r", "l", "1", "N", fa=0.85, fb=0.25, mid=305, label=None),
         rel(roles, inv, "l", "r", "1", "N", fa=0.75, fb=0.5, mid=305),
         rel(roles, rp, "r", "l", "1", "N", fa=0.3, fb=0.5),
         rel(rp, perm, "b", "t", "N", "1", fa=0.5, fb=0.5)]
    b += [x.draw() for x in (org, mem, mr, inv, roles, rp, perm)]
    b.append(legend(30, 512))
    return svg(W, 528, "".join(b), "authz-service ERD")


def erd_event():
    cat = Table("categories", 30, 40, 250, [("PK", "id", "uuid"), ("FK", "parent_id", "uuid"), ("UK", "slug", "citext"),
                                            ("", "name", "text"), ("", "sort_order", "int"), ("", "is_active", "bool")])
    ven = Table("venues", 30, 205, 250, [("PK", "id", "uuid"), ("UK", "organization_id", "with id"), ("", "name", "text"),
                                         ("", "city", "text"), ("", "country_code", "char(2)"), ("", "latitude, longitude", "numeric"),
                                         ("", "time_zone", "text"), ("", "max_capacity", "int")])
    tags = Table("tags", 30, 420, 250, [("PK", "id", "uuid"), ("UK", "slug", "citext"), ("", "name", "text")])
    ev = Table("events", 325, 40, 255, [("PK", "id", "uuid"), ("", "organization_id", "tenant key"), ("FK", "category_id", "uuid"),
                                        ("FK", "venue_id", "uuid"), ("UK", "slug", "per org"), ("", "title", "text"),
                                        ("", "format", "in_person | online"), ("", "visibility", "public | ..."),
                                        ("", "status", "draft | published"), ("", "starts_at", "timestamptz"), ("", "ends_at", "timestamptz"),
                                        ("", "time_zone", "IANA name"), ("", "registration_closes_at", "timestamptz"),
                                        ("", "capacity", "int"), ("", "price_from_minor", "bigint"), ("", "search_vector", "tsvector"),
                                        ("", "version", "int")])
    et = Table("event_tags", 325, 420, 255, [("PK,FK", "event_id", "uuid"), ("PK,FK", "tag_id", "uuid")])
    oa = Table("event_online_access", 625, 40, 250, [("PK,FK", "event_id", "uuid"), ("", "provider", "text"),
                                                     ("", "join_url_ciphertext", "bytea"), ("", "key_id", "KMS key"), ("", "reveal_from", "timestamptz")])
    media = Table("event_media", 625, 175, 250, [("PK", "id", "uuid"), ("FK", "event_id", "uuid"), ("", "kind", "cover | gallery"),
                                                 ("UK", "storage_key", "text"), ("", "content_type", "image/*"), ("", "sha256", "bytea"),
                                                 ("", "alt_text", "text"), ("", "scan_status", "text")])
    codes = Table("event_access_codes", 625, 360, 250, [("PK", "id", "uuid"), ("FK", "event_id", "uuid"), ("UK", "code_hash", "bytea"),
                                                        ("", "max_uses", "int"), ("", "used_count", "int"), ("", "expires_at", "timestamptz")])
    hist = Table("event_status_history", 625, 516, 250, [("PK", "id", "uuid"), ("FK", "event_id", "uuid"), ("", "from_status", "status"),
                                                         ("", "to_status", "status"), ("", "changed_by", "uuid"), ("", "changed_at", "timestamptz")])
    b = [rel(cat, ev, "r", "l", "1", "N", fa=0.5, fb=0.15),
         rel(ven, ev, "r", "l", "0..1", "N", fa=0.3, fb=0.6),
         rel(ev, et, "b", "t", "1", "N"),
         rel(tags, et, "r", "l", "1", "N"),
         rel(ev, oa, "r", "l", "1", "0..1", fa=0.1, fb=0.5, mid=602),
         rel(ev, media, "r", "l", "1", "N", fa=0.4, fb=0.4, mid=602),
         rel(ev, codes, "r", "l", "1", "N", fa=0.7, fb=0.4, mid=612),
         rel(ev, hist, "r", "l", "1", "N", fa=0.96, fb=0.4, mid=594)]
    b += [x.draw() for x in (cat, ven, tags, ev, et, oa, media, codes, hist)]
    b.append(legend(30, 672))
    return svg(W, 688, "".join(b), "event-service ERD")


def erd_ticketing():
    proj = Table("event_projection", 320, 40, 260, [("PK", "event_id", "from event-service"), ("UK", "organization_id", "uuid"),
                                                    ("", "status", "text"), ("", "starts_at", "timestamptz"), ("", "ends_at", "timestamptz"),
                                                    ("", "registration_closes_at", "timestamptz"), ("", "source_version", "int")])
    inv = Table("event_inventory", 20, 40, 260, [("PK,FK", "event_id", "uuid"), ("", "capacity", "int"), ("", "reserved", "int"),
                                                 ("", "sold", "int"), ("CK", "reserved + sold", "<= capacity")])
    exp = Table("export_jobs", 620, 40, 260, [("PK", "id", "uuid"), ("FK", "event_id", "uuid"), ("", "kind", "csv | xlsx"),
                                              ("", "status", "export_status"), ("", "storage_key", "text"), ("", "expires_at", "timestamptz")])
    tt = Table("ticket_types", 20, 230, 260, [("PK", "id", "uuid"), ("FK", "event_id", "uuid"), ("FK", "organization_id", "uuid"),
                                              ("", "name", "text"), ("", "kind", "free | vip | ..."), ("", "status", "on_sale | ..."),
                                              ("", "price_minor", "bigint"), ("", "currency", "char(3)"), ("", "quantity_total", "int"),
                                              ("", "quantity_reserved", "int"), ("", "quantity_sold", "int"), ("", "max_per_user", "smallint"),
                                              ("", "sales_start_at", "timestamptz"), ("", "sales_end_at", "timestamptz"),
                                              ("CK", "reserved + sold", "<= total")])
    res = Table("reservations", 320, 230, 260, [("PK", "id", "uuid"), ("FK", "event_id", "uuid"), ("", "user_id", "uuid"),
                                                ("", "holder_name", "text"), ("", "status", "pending | ..."), ("", "total_minor", "bigint"),
                                                ("", "payment_id", "uuid"), ("UK", "idempotency_key", "per user"), ("", "expires_at", "timestamptz")])
    reg = Table("registrations", 620, 230, 260, [("PK", "id", "uuid"), ("UK,FK", "reservation_id", "uuid"), ("FK", "event_id", "uuid"),
                                                 ("", "user_id", "uuid"), ("", "status", "confirmed | ..."),
                                                 ("UK", "(event_id, user_id)", "if confirmed")])
    items = Table("reservation_items", 320, 450, 260, [("PK,FK", "reservation_id", "uuid"), ("PK,FK", "ticket_type_id", "uuid"),
                                                       ("FK", "event_id", "same event"), ("", "quantity", "smallint"), ("", "unit_price_minor", "bigint")])
    tk = Table("tickets", 620, 400, 260, [("PK", "id", "uuid"), ("FK", "registration_id", "uuid"), ("FK", "ticket_type_id", "uuid"),
                                          ("FK", "event_id", "uuid"), ("", "holder_name", "text"), ("UK", "code", "10 chars"),
                                          ("", "qr_nonce", "bytea"), ("", "qr_key_id", "text"), ("", "status", "valid | checked_in"),
                                          ("", "checked_in_at", "timestamptz")])
    dev = Table("check_in_devices", 320, 650, 260, [("PK", "id", "uuid"), ("FK", "event_id", "uuid"), ("", "name", "text"),
                                                    ("", "device_public_key", "bytea"), ("", "revoked_at", "timestamptz")])
    att = Table("attendance_records", 620, 650, 260, [("PK", "id", "uuid"), ("FK", "ticket_id", "uuid"), ("FK", "device_id", "uuid"),
                                                      ("", "scanned_by", "uuid"), ("", "result", "admitted | ..."),
                                                      ("UK", "client_scan_id", "per scanner"), ("", "client_scanned_at", "timestamptz"),
                                                      ("UK", "ticket_id", "if admitted")])
    b = [rel(proj, inv, "l", "r", "1", "1", fa=0.3, fb=0.4),
         rel(proj, exp, "r", "l", "1", "N", fa=0.3, fb=0.3),
         rel(proj, res, "b", "t", "1", "N"),
         rel(proj, tt, "l", "t", "1", "N", fa=0.93, fb=0.5),
         rel(res, reg, "r", "l", "1", "0..1", fa=0.3, fb=0.3),
         rel(res, items, "b", "t", "1", "N"),
         rel(tt, items, "r", "l", "1", "N", fa=0.9, fb=0.4),
         rel(reg, tk, "b", "t", "1", "N", fa=0.5, fb=0.5),
         rel(tt, tk, "b", "b", "1", "N", fa=0.5, fb=0.25, mid=620),
         rel(tk, att, "b", "t", "1", "N", fa=0.5, fb=0.5),
         rel(dev, att, "r", "l", "1", "N")]
    b += [x.draw() for x in (proj, inv, exp, tt, res, reg, items, tk, dev, att)]
    b.append(legend(20, 836))
    b.append(t(20, 856, "CK = CHECK constraint enforced by PostgreSQL on every write", 9.5, 400, QUIET))
    return svg(W, 870, "".join(b), "ticketing-service ERD")


def erd_payment():
    pay = Table("payments", 20, 40, 260, [("PK", "id", "uuid"), ("", "reservation_id", "1 live payment"), ("", "event_id", "uuid"),
                                          ("", "organization_id", "uuid"), ("", "amount_minor", "bigint"), ("", "refunded_minor", "bigint"),
                                          ("", "currency", "char(3)"), ("", "status", "payment_status"), ("", "provider", "text"),
                                          ("UK", "provider_payment_ref", "with provider"), ("UK", "idempotency_key", "text"),
                                          ("", "verified_at", "timestamptz"), ("CK", "refunded", "<= amount")])
    tr = Table("payment_transitions", 320, 40, 260, [("PK", "id", "uuid"), ("PK", "occurred_at", "partition key"),
                                                     ("FK", "payment_id", "uuid"), ("", "from_status", "status"), ("", "to_status", "status"),
                                                     ("", "provider_event_id", "text")])
    wh = Table("gateway_webhooks", 620, 40, 260, [("PK", "id", "uuid"), ("UK", "provider", "text"), ("UK", "provider_event_id", "replay guard"),
                                                  ("", "signature_valid", "bool"), ("", "status", "webhook_status"), ("", "received_at", "timestamptz")])
    rf = Table("refunds", 320, 200, 260, [("PK", "id", "uuid"), ("FK", "payment_id", "uuid"), ("", "amount_minor", "bigint"),
                                          ("", "reason", "refund_reason"), ("", "status", "refund_status"), ("UK", "idempotency_key", "text"),
                                          ("", "provider_refund_ref", "text")])
    lt = Table("ledger_transactions", 620, 220, 260, [("PK", "id", "uuid"), ("", "kind", "capture | refund"), ("FK", "payment_id", "uuid"),
                                                      ("FK", "refund_id", "uuid"), ("FK", "reverses_id", "uuid"), ("", "occurred_at", "timestamptz")])
    le = Table("ledger_entries", 620, 400, 260, [("PK", "id", "uuid"), ("FK", "transaction_id", "uuid"), ("FK", "account_id", "uuid"),
                                                 ("", "direction", "debit | credit"), ("", "amount_minor", "bigint"), ("", "currency", "char(3)"),
                                                 ("CK", "sum debits", "= sum credits")])
    la = Table("ledger_accounts", 320, 420, 260, [("PK", "id", "uuid"), ("", "kind", "account_kind"), ("", "organization_id", "uuid"),
                                                  ("", "currency", "char(3)"), ("UK", "(kind, org, currency)", "")])
    b = [rel(pay, tr, "r", "l", "1", "N", fa=0.15, fb=0.5, mid=300),
         rel(pay, rf, "r", "l", "1", "N", fa=0.66, fb=0.4, mid=300),
         rel(rf, lt, "r", "l", "1", "N", fa=0.5, fb=0.5, mid=600),
         rel(lt, le, "b", "t", "1", "N"),
         rel(la, le, "r", "l", "1", "N", fa=0.5, fb=0.5, mid=600),
         rel(wh, tr, "l", "r", "", "", dashed=True)]
    x1, y1 = pay.side("b")
    x2, y2 = lt.side("l", 0.88)
    b.append(f'<path d="M{x1} {y1} V384 H600 V{y2} H{x2}" fill="none" stroke="{LINE}" stroke-width="1.2"/>')
    b.append(t(x1 + 6, y1 + 14, "1", 9.5, 700, ACCENT))
    b.append(t(x2 + 6, y2 - 4, "N", 9.5, 700, ACCENT))
    b += [x.draw() for x in (pay, tr, wh, rf, lt, le, la)]
    b.append(legend(20, 574))
    return svg(W, 590, "".join(b), "payment-service ERD")


def erd_notification():
    tpl = Table("templates", 20, 40, 260, [("PK", "id", "uuid"), ("UK", "key", "ticket.issued"), ("UK", "channel", "email | sms | ..."),
                                           ("UK", "locale", "text"), ("UK", "revision", "int"), ("", "category", "category"),
                                           ("", "subject", "text"), ("", "body_text", "text"), ("", "is_active", "one per key")])
    nt = Table("notifications", 320, 40, 260, [("PK", "id", "uuid"), ("PK", "created_at", "partition key"), ("", "user_id", "uuid"),
                                               ("", "recipient_ciphertext", "bytea"), ("", "channel", "channel"), ("", "category", "category"),
                                               ("", "template_key", "text"), ("", "template_revision", "int"), ("", "variables", "jsonb"),
                                               ("", "correlation_id", "source event"), ("", "status", "queued | sent"), ("", "attempts", "smallint"),
                                               ("", "next_attempt_at", "backoff"), ("", "provider_message_id", "text")])
    pref = Table("preferences", 620, 40, 260, [("PK", "user_id", "uuid"), ("PK", "category", "category"), ("PK", "channel", "channel"),
                                               ("", "enabled", "bool"), ("CK", "security, receipts", "always on")])
    dev = Table("devices", 620, 190, 260, [("PK", "id", "uuid"), ("", "user_id", "uuid"), ("", "platform", "ios | android | web"),
                                           ("UK", "token_hash", "bytea"), ("", "revoked_at", "timestamptz")])
    sup = Table("suppressions", 320, 340, 260, [("PK", "channel", "channel"), ("PK", "recipient_hash", "HMAC"), ("", "reason", "hard_bounce | ...")])
    inbox = Table("inbox_items", 20, 250, 260, [("PK", "id", "uuid"), ("", "user_id", "uuid"), ("", "title", "text"),
                                                ("", "link_path", "relative only"), ("", "read_at", "timestamptz")])
    b = [rel(tpl, nt, "r", "l", "1", "N", fa=0.3, fb=0.3, dashed=True),
         rel(pref, nt, "l", "r", "", "", fa=0.5, fb=0.25, dashed=True, label="gates"),
         rel(dev, nt, "l", "r", "", "", fa=0.5, fb=0.6, dashed=True, label="push to"),
         rel(sup, nt, "t", "b", "", "", dashed=True)]
    b.append(t(460, 330, "blocks bounced addresses", 9, 400, QUIET, "start", italic=True))
    b += [x.draw() for x in (tpl, nt, pref, dev, sup, inbox)]
    b.append(legend(20, 448))
    return svg(W, 464, "".join(b), "notification-service ERD")


# ---------------------------------------------------------------------------
def sequence():
    parts = [("Attendee", 70), ("ticketing-service", 220), ("payment-service", 380), ("Payment gateway", 530), ("NATS JetStream", 680), ("notification-service", 818)]
    x = dict(parts)
    b = []
    H = 720
    for name, cx in parts:
        b.append(box(cx - 66, 16, 132, 36, name, [], accent=name in ("ticketing-service", "payment-service"), title_size=11.5))
        b.append(f'<path d="M{cx} 52 V{H - 16}" stroke="{LINE}" stroke-dasharray="3 4"/>')

    def msg(a, c, y, label, reply=False):
        x1, x2 = x[a], x[c]
        d = -1 if x2 < x1 else 1
        return (arrow([(x1, y), (x2 - 2 * d, y)], dashed=reply) +
                t((x1 + x2) / 2, y - 6, label, 10, 400, INK, "middle").replace("<text ", '<text stroke="#fff" stroke-width="4" paint-order="stroke" ', 1))

    def note(x0, w, y, lines):
        out = f'<rect x="{x0}" y="{y}" width="{w}" height="{16 + 14 * len(lines)}" rx="5" fill="#fff8e6" stroke="#d6b25e"/>'
        for i, ln in enumerate(lines):
            out += t(x0 + 10, y + 18 + 14 * i, ln, 10, 400, INK)
        return out

    A, T, P, G, N, M = "Attendee", "ticketing-service", "payment-service", "Payment gateway", "NATS JetStream", "notification-service"
    b.append(msg(A, T, 88, "1  POST /reservations  (Idempotency-Key)"))
    b.append(note(234, 300, 98, ["one transaction: guarded UPDATE of stock,", "INSERT reservation (10-minute hold), outbox row"]))
    b.append(msg(T, A, 166, "2  201 Created: reservation", True))
    b.append(msg(A, P, 200, "3  POST /payments"))
    b.append(msg(P, G, 234, "4  create payment (idempotency key)"))
    b.append(msg(P, A, 268, "5  redirect to hosted page", True))
    b.append(msg(A, G, 302, "6  pays on the gateway's page (no card data at EventHub)"))
    b.append(msg(G, P, 336, "7  webhook (stored first, replays ignored)"))
    b.append(msg(P, G, 370, "8  server-side verification"))
    b.append(note(394, 280, 382, ["one transaction: status succeeded,", "double-entry ledger capture, outbox row"]))
    b.append(msg(P, N, 452, "9  payment.payment.succeeded"))
    b.append(msg(N, T, 486, "10  deliver (inbox de-duplicates)"))
    b.append(note(234, 300, 498, ["one transaction: reserved becomes sold,", "registration + one ticket per seat, outbox row"]))
    b.append(msg(T, N, 566, "11  ticketing.registration.confirmed"))
    b.append(msg(N, M, 600, "12  deliver"))
    b.append(msg(M, A, 634, "13  email with the QR ticket", True))
    b.append(note(24, 852, 652, ["If the hold expired before step 10, ticketing-service answers ticketing.reservation.late_payment and payment-service refunds.",
                                 "Free tickets skip steps 3 to 10: the reservation is confirmed inside step 1's transaction."]))
    return svg(W, H, "".join(b), "Checkout: reservation, payment and ticket issue")


# ---------------------------------------------------------------------------
def states():
    b = []

    def panel(x0, y0, title, src, targets, foot, ph=280):
        out = [f'<rect x="{x0}" y="{y0}" width="430" height="{ph}" rx="10" fill="none" stroke="#d3dbe3"/>',
               t(x0 + 16, y0 + 26, title, 12.5, 600, INK)]
        n = len(targets)
        ty0 = y0 + 46
        span = n * 40 + (n - 1) * 10
        sy = ty0 + span / 2 - 20
        out.append(box(x0 + 16, sy, 130, 40, src, [], accent=True, title_size=11))
        for i, (name, why) in enumerate(targets):
            ty = ty0 + i * 50
            out.append(box(x0 + 236, ty, 178, 40, name, [why], title_size=11, line_size=9.5))
            out.append(arrow([(x0 + 146, sy + 20), (x0 + 190, sy + 20), (x0 + 190, ty + 20), (x0 + 236, ty + 20)]))
        out.append(t(x0 + 16, y0 + ph - 14, foot, 9.5, 400, QUIET))
        return "".join(out)

    b.append(panel(10, 10, "Reservation", "pending_payment",
                   [("confirmed", "payment succeeded, or free"), ("payment_failed", "payment.failed received"),
                    ("expired", "hold elapsed (sweeper job)"), ("cancelled", "attendee cancelled")],
                   "Leaving pending_payment always releases or sells the held stock."))
    b.append(panel(460, 10, "Ticket", "valid",
                   [("checked_in", "first valid scan only"), ("void", "reissued: old QR stops working"), ("refunded", "payment refunded")],
                   "One guarded UPDATE decides check-in: a second scan finds no 'valid' row."))
    b.append(panel(10, 300, "Payment", "pending",
                   [("succeeded", "verified with the gateway"), ("failed", "declined by the gateway"), ("expired", "checkout abandoned")],
                   "created → pending when the checkout opens; succeeded → partially_refunded → refunded."))
    b.append(panel(460, 300, "Event", "published",
                   [("unpublished", "hidden; can be republished"), ("cancelled", "needs a reason; refunds follow"), ("completed", "after the end time")],
                   "draft → published on publish; every change is written to event_status_history."))
    return svg(W, 590, "".join(b), "Lifecycles that the database and repositories enforce")
