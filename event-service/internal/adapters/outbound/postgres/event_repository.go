package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"event-service/internal/application/ports/outbound"
	"event-service/internal/domain/entities"
)

type EventRepository struct {
	pool *pgxpool.Pool // primary: all writes and read-your-own-writes
	read *pgxpool.Pool // replica: public discovery; may equal pool
}

// NewEventRepository takes the primary pool and a read-replica pool (pass the
// primary twice when there is no replica, as in development).
func NewEventRepository(primary, replica *pgxpool.Pool) *EventRepository {
	return &EventRepository{pool: primary, read: replica}
}

var _ outbound.EventRepository = (*EventRepository)(nil)

// -----------------------------------------------------------------------------
// Venues and categories
// -----------------------------------------------------------------------------

func (r *EventRepository) CreateVenue(ctx context.Context, v entities.Venue) (entities.Venue, error) {
	err := r.pool.QueryRow(ctx, `
		INSERT INTO event.venues (organization_id, name, address_line1, city, country_code, latitude, longitude, time_zone, max_capacity)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id`,
		v.OrganizationID, v.Name, v.AddressLine1, v.City, v.CountryCode, v.Latitude, v.Longitude, v.TimeZone, v.MaxCapacity).
		Scan(&v.ID)
	return v, Translate(err)
}

func (r *EventRepository) ListCategories(ctx context.Context) ([]entities.Category, error) {
	rows, err := r.read.Query(ctx, `
		SELECT id, parent_id, slug, name FROM event.categories
		 WHERE is_active ORDER BY sort_order, name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (entities.Category, error) {
		var c entities.Category
		err := row.Scan(&c.ID, &c.ParentID, &c.Slug, &c.Name)
		return c, err
	})
}

// -----------------------------------------------------------------------------
// Lifecycle
// -----------------------------------------------------------------------------

const eventColumns = `id, organization_id, created_by, category_id, venue_id, slug, title, summary, description_md,
	format, visibility, status, starts_at, ends_at, time_zone, registration_opens_at, registration_closes_at,
	capacity, price_from_minor, price_currency, published_at, cancelled_at, created_at, updated_at, version`

func scanEvent(row pgx.Row) (entities.Event, error) {
	var e entities.Event
	err := row.Scan(&e.ID, &e.OrganizationID, &e.CreatedBy, &e.CategoryID, &e.VenueID, &e.Slug, &e.Title, &e.Summary,
		&e.DescriptionMD, &e.Format, &e.Visibility, &e.Status, &e.StartsAt, &e.EndsAt, &e.TimeZone,
		&e.RegistrationOpensAt, &e.RegistrationClosesAt, &e.Capacity, &e.PriceFromMinor, &e.PriceCurrency,
		&e.PublishedAt, &e.CancelledAt, &e.CreatedAt, &e.UpdatedAt, &e.Version)
	return e, Translate(err)
}

const insertEventSQL = `
INSERT INTO event.events (organization_id, created_by, category_id, venue_id, slug, title, summary, description_md,
                          format, visibility, starts_at, ends_at, time_zone, registration_opens_at,
                          registration_closes_at, capacity)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
RETURNING ` + eventColumns

func (r *EventRepository) CreateDraft(ctx context.Context, orgID, createdBy uuid.UUID, d entities.Draft) (entities.Event, error) {
	var e entities.Event
	err := WithTx(ctx, r.pool, Scope{OrgID: orgID, UserID: createdBy}, func(tx pgx.Tx) error {
		var err error
		e, err = scanEvent(tx.QueryRow(ctx, insertEventSQL, orgID, createdBy, d.CategoryID, d.VenueID, d.Slug, d.Title,
			d.Summary, d.DescriptionMD, d.Format, d.Visibility, d.StartsAt, d.EndsAt, d.TimeZone,
			d.RegistrationOpensAt, d.RegistrationClosesAt, d.Capacity))
		if err != nil {
			return err
		}
		if err := insertHistory(ctx, tx, e.ID, nil, entities.StatusDraft, createdBy, nil); err != nil {
			return err
		}
		return enqueueChanged(ctx, tx, e, "event.event.created.v1")
	})
	return e, err
}

// Edits are allowed until the event is cancelled or over. Optimistic locking
// stops two organisers silently overwriting each other.
const updateEventSQL = `
UPDATE event.events
   SET category_id = $4, venue_id = $5, slug = $6, title = $7, summary = $8, description_md = $9,
       format = $10, visibility = $11, starts_at = $12, ends_at = $13, time_zone = $14,
       registration_opens_at = $15, registration_closes_at = $16, capacity = $17
 WHERE id = $1 AND organization_id = $2 AND version = $3
   AND status NOT IN ('cancelled', 'completed', 'archived') AND deleted_at IS NULL
RETURNING ` + eventColumns

func (r *EventRepository) UpdateDraft(ctx context.Context, orgID, id uuid.UUID, expectedVersion int, by uuid.UUID, d entities.Draft) (entities.Event, error) {
	var e entities.Event
	err := WithTx(ctx, r.pool, Scope{OrgID: orgID, UserID: by}, func(tx pgx.Tx) error {
		var err error
		e, err = scanEvent(tx.QueryRow(ctx, updateEventSQL, id, orgID, expectedVersion, d.CategoryID, d.VenueID,
			d.Slug, d.Title, d.Summary, d.DescriptionMD, d.Format, d.Visibility, d.StartsAt, d.EndsAt, d.TimeZone,
			d.RegistrationOpensAt, d.RegistrationClosesAt, d.Capacity))
		if err == outbound.ErrNotFound {
			return r.explainMiss(ctx, tx, orgID, id)
		}
		if err != nil {
			return err
		}
		return enqueueChanged(ctx, tx, e, "event.event.updated.v1")
	})
	return e, err
}

// Allowed status transitions: the state machine lives in code, the history in SQL.
var transitions = map[entities.Status][]entities.Status{
	entities.StatusPublished:   {entities.StatusDraft, entities.StatusUnpublished},
	entities.StatusUnpublished: {entities.StatusPublished},
	entities.StatusCancelled:   {entities.StatusDraft, entities.StatusPublished, entities.StatusUnpublished},
}

func (r *EventRepository) Publish(ctx context.Context, orgID, id, by uuid.UUID) (entities.Event, error) {
	return r.transition(ctx, orgID, id, by, entities.StatusPublished, nil)
}

func (r *EventRepository) Unpublish(ctx context.Context, orgID, id, by uuid.UUID, reason string) (entities.Event, error) {
	return r.transition(ctx, orgID, id, by, entities.StatusUnpublished, &reason)
}

func (r *EventRepository) Cancel(ctx context.Context, orgID, id, by uuid.UUID, reason string) (entities.Event, error) {
	return r.transition(ctx, orgID, id, by, entities.StatusCancelled, &reason)
}

func (r *EventRepository) transition(ctx context.Context, orgID, id, by uuid.UUID, to entities.Status, reason *string) (entities.Event, error) {
	var e entities.Event
	err := WithTx(ctx, r.pool, Scope{OrgID: orgID, UserID: by}, func(tx pgx.Tx) error {
		// Lock the row so two concurrent transitions are serialised.
		var from entities.Status
		err := tx.QueryRow(ctx, `
			SELECT status FROM event.events
			 WHERE id = $1 AND organization_id = $2 AND deleted_at IS NULL
			 FOR UPDATE`, id, orgID).Scan(&from)
		if err != nil {
			return Translate(err)
		}
		allowed := false
		for _, s := range transitions[to] {
			allowed = allowed || s == from
		}
		if !allowed {
			return fmt.Errorf("%w: cannot move event from %s to %s", outbound.ErrInvariant, from, to)
		}

		e, err = scanEvent(tx.QueryRow(ctx, `
			UPDATE event.events
			   SET status       = $3::event.event_status,
			       published_at = CASE WHEN $3::event.event_status = 'published' THEN coalesce(published_at, now()) ELSE published_at END,
			       cancelled_at = CASE WHEN $3::event.event_status = 'cancelled' THEN now() ELSE cancelled_at END,
			       cancellation_reason = CASE WHEN $3::event.event_status = 'cancelled' THEN $4 ELSE cancellation_reason END
			 WHERE id = $1 AND organization_id = $2
			RETURNING `+eventColumns, id, orgID, string(to), reason))
		if err != nil {
			return err
		}
		if err := insertHistory(ctx, tx, id, &from, to, by, reason); err != nil {
			return err
		}
		// Ticketing stops sales, Payment refunds on cancel, Notification emails holders.
		return enqueueChanged(ctx, tx, e, "event.event."+string(to)+".v1")
	})
	return e, err
}

func insertHistory(ctx context.Context, tx pgx.Tx, eventID uuid.UUID, from *entities.Status, to entities.Status, by uuid.UUID, reason *string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO event.event_status_history (event_id, from_status, to_status, changed_by, reason)
		VALUES ($1, $2, $3, $4, $5)`, eventID, from, to, by, reason)
	return Translate(err)
}

// The payload is everything Ticketing needs for its event_projection.
func enqueueChanged(ctx context.Context, tx pgx.Tx, e entities.Event, eventType string) error {
	return Enqueue(ctx, tx, OutboxEvent{
		AggregateType: "event", AggregateID: e.ID, EventType: eventType,
		Subject: strings.TrimSuffix(eventType, ".v1"),
		Payload: map[string]any{
			"event_id": e.ID, "organization_id": e.OrganizationID, "title": e.Title,
			"status": e.Status, "visibility": e.Visibility, "starts_at": e.StartsAt, "ends_at": e.EndsAt,
			"time_zone": e.TimeZone, "registration_opens_at": e.RegistrationOpensAt,
			"registration_closes_at": e.RegistrationClosesAt, "capacity": e.Capacity, "version": e.Version,
		},
		Headers: map[string]string{"organization_id": e.OrganizationID.String()},
	})
}

// explainMiss turns "0 rows updated" into the precise reason.
func (r *EventRepository) explainMiss(ctx context.Context, tx pgx.Tx, orgID, id uuid.UUID) error {
	var status entities.Status
	err := tx.QueryRow(ctx, `SELECT status FROM event.events WHERE id = $1 AND organization_id = $2 AND deleted_at IS NULL`, id, orgID).Scan(&status)
	if err != nil {
		return Translate(err) // not found (or belongs to another organisation)
	}
	if status == entities.StatusCancelled || status == entities.StatusCompleted {
		return fmt.Errorf("%w: event is %s", outbound.ErrInvariant, status)
	}
	return outbound.ErrStaleVersion
}

// -----------------------------------------------------------------------------
// Reads
// -----------------------------------------------------------------------------

func (r *EventRepository) GetForOrganizer(ctx context.Context, orgID, id uuid.UUID) (entities.Event, error) {
	return scanEvent(r.pool.QueryRow(ctx,
		`SELECT `+eventColumns+` FROM event.events WHERE id = $1 AND organization_id = $2 AND deleted_at IS NULL`, id, orgID))
}

// Public pages show published events, including unlisted ones reached by link.
func (r *EventRepository) GetPublicBySlug(ctx context.Context, orgID uuid.UUID, slug string) (entities.Event, error) {
	return scanEvent(r.read.QueryRow(ctx, `
		SELECT `+eventColumns+` FROM event.events
		 WHERE organization_id = $1 AND slug = $2 AND deleted_at IS NULL
		   AND status IN ('published', 'cancelled') AND visibility IN ('public', 'unlisted')`, orgID, slug))
}

func (r *EventRepository) ListByOrganization(ctx context.Context, orgID uuid.UUID, status *entities.Status, limit int) ([]entities.Event, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+eventColumns+` FROM event.events
		 WHERE organization_id = $1 AND deleted_at IS NULL AND ($2::text IS NULL OR status::text = $2)
		 ORDER BY starts_at DESC
		 LIMIT $3`, orgID, status, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (entities.Event, error) { return scanEvent(row) })
}

// Search is the PostgreSQL discovery path (Elasticsearch serves it at scale;
// this query is the fallback and the source for tests). One static,
// fully parameterised statement: no string-built SQL, so no injection, and
// the plan is cached. Empty parameters switch a filter off. Keyset paging on
// (starts_at, id) stays fast on page 1000, unlike OFFSET.
const searchSQL = `
SELECT e.id, e.organization_id, e.slug, e.title, e.summary, e.format, e.starts_at, e.time_zone,
       v.city, c.slug, e.price_from_minor, e.price_currency,
       CASE WHEN $1 = '' THEN 0 ELSE ts_rank_cd(e.search_vector, websearch_to_tsquery('simple', $1)) END
  FROM event.events e
  JOIN event.categories c ON c.id = e.category_id
  LEFT JOIN event.venues v ON v.id = e.venue_id
 WHERE e.status = 'published' AND e.visibility = 'public' AND e.deleted_at IS NULL
   AND e.ends_at > now()
   AND ($1 = ''                  OR e.search_vector @@ websearch_to_tsquery('simple', $1))
   AND ($2 = ''                  OR c.slug = $2)
   AND ($3::timestamptz IS NULL  OR e.starts_at >= $3)
   AND ($4::timestamptz IS NULL  OR e.starts_at <  $4)
   AND ($5 = ''                  OR lower(v.city) = lower($5))
   AND ($6 = ''                  OR v.country_code = $6)
   AND ($7::bigint IS NULL       OR e.price_from_minor <= $7)
   AND (NOT $8::boolean          OR e.price_from_minor = 0)
   AND ($9 = ''                  OR e.format::text = $9)
   AND ($10::timestamptz IS NULL OR (e.starts_at, e.id) > ($10, $11::uuid))
 ORDER BY e.starts_at, e.id
 LIMIT $12`

func (r *EventRepository) Search(ctx context.Context, f entities.SearchFilter) ([]entities.Card, error) {
	limit := f.Limit
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := r.read.Query(ctx, searchSQL, strings.TrimSpace(f.Text), f.CategorySlug, f.From, f.To, f.City,
		strings.ToUpper(f.CountryCode), f.MaxPriceMinor, f.FreeOnly, string(f.Format), f.AfterStartsAt, f.AfterID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (entities.Card, error) {
		var c entities.Card
		err := row.Scan(&c.ID, &c.OrganizationID, &c.Slug, &c.Title, &c.Summary, &c.Format, &c.StartsAt, &c.TimeZone,
			&c.City, &c.CategorySlug, &c.PriceFromMinor, &c.PriceCurrency, &c.Rank)
		return c, err
	})
}

// Suggest powers type-ahead: up to 3 upcoming public events. Substring match
// and trigram similarity both use the GIN trigram index, and similarity also
// forgives typos ("golng" finds "Golang").
// word_similarity compares the input with the closest word in the title, so a
// typo such as "golng" matches "Golang Hamedan Meetup" (0.5) while unrelated
// words score 0. Plain similarity (%) compares with the whole title and misses it.
const suggestSQL = `
SELECT slug, title, starts_at
  FROM event.events
 WHERE status = 'published' AND visibility = 'public' AND deleted_at IS NULL AND ends_at > now()
   AND (title ILIKE ('%' || $1 || '%') OR word_similarity($2, title) >= 0.4)
 ORDER BY (title ILIKE ($1 || '%')) DESC, word_similarity($2, title) DESC, starts_at
 LIMIT 3`

func (r *EventRepository) Suggest(ctx context.Context, prefix string) ([]entities.Suggestion, error) {
	prefix = strings.TrimSpace(prefix)
	if len([]rune(prefix)) < 2 {
		return nil, nil
	}
	rows, err := r.read.Query(ctx, suggestSQL, escapeLike(prefix), prefix)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (entities.Suggestion, error) {
		var s entities.Suggestion
		err := row.Scan(&s.Slug, &s.Title, &s.StartsAt)
		return s, err
	})
}

// escapeLike stops user input such as "100%" acting as a wildcard.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (r *EventRepository) SetPriceFrom(ctx context.Context, eventID uuid.UUID, minPriceMinor *int64, currency *string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE event.events SET price_from_minor = $2, price_currency = $3 WHERE id = $1`,
		eventID, minPriceMinor, currency)
	return Translate(err)
}
