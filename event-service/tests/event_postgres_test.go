package tests

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"event-service/internal/adapters/outbound/postgres"
	"event-service/internal/application/ports/outbound"
	"event-service/internal/domain/entities"
)

func TestEventRepository(t *testing.T) {
	pool, _ := setupDB(t)
	ctx := context.Background()
	events := postgres.NewEventRepository(pool, pool) // primary and "replica"
	org, owner := uuid.New(), uuid.New()
	b := &bus{}

	var catID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO event.categories (slug, name) VALUES ('tech', 'Technology') RETURNING id`).Scan(&catID); err != nil {
		t.Fatal(err)
	}
	capacity := 500
	venue := must(events.CreateVenue(ctx, entities.Venue{OrganizationID: org, Name: "Main Hall", AddressLine1: "Mahdieh St", City: "Hamedan", CountryCode: "IR", TimeZone: "Asia/Tehran", MaxCapacity: &capacity}))

	summary := "Concurrency patterns in Go"
	start := time.Now().Add(48 * time.Hour)
	draft := entities.Draft{CategoryID: catID, VenueID: &venue.ID, Slug: "golang-meetup", Title: "Golang Hamedan Meetup", Summary: &summary,
		Format: entities.FormatInPerson, Visibility: entities.VisibilityPublic, StartsAt: start, EndsAt: start.Add(3 * time.Hour), TimeZone: "Asia/Tehran", Capacity: 120}
	ev := must(events.CreateDraft(ctx, org, owner, draft))

	bad := draft
	bad.Slug = "steal-venue"
	_, err := events.CreateDraft(ctx, uuid.New(), owner, bad)
	wantErr(t, err, outbound.ErrInvalidReference) // venue of another organisation

	bad = draft
	bad.Slug, bad.EndsAt = "bad-dates", start.Add(-time.Hour)
	_, err = events.CreateDraft(ctx, org, owner, bad)
	wantErr(t, err, outbound.ErrInvariant) // ends before it starts

	_, err = events.UpdateDraft(ctx, org, ev.ID, ev.Version+5, owner, draft)
	wantErr(t, err, outbound.ErrStaleVersion)
	if len(must(events.Search(ctx, entities.SearchFilter{Text: "golang"}))) != 0 {
		t.Fatal("a draft must not be discoverable")
	}

	ev = must(events.Publish(ctx, org, ev.ID, owner))
	_, err = events.Publish(ctx, org, ev.ID, owner)
	wantErr(t, err, outbound.ErrInvariant) // published -> published is not a transition

	cards := must(events.Search(ctx, entities.SearchFilter{Text: "concurrency", City: "hamedan", CategorySlug: "tech"}))
	if len(cards) != 1 || cards[0].ID != ev.ID {
		t.Fatalf("search = %+v", cards)
	}
	if len(must(events.Search(ctx, entities.SearchFilter{City: "Tehran"}))) != 0 {
		t.Fatal("city filter leaked")
	}
	from := start.Add(24 * time.Hour)
	if len(must(events.Search(ctx, entities.SearchFilter{From: &from}))) != 0 {
		t.Fatal("date filter leaked")
	}
	if err := events.SetPriceFrom(ctx, ev.ID, ptr(int64(0)), ptr("USD")); err != nil {
		t.Fatal(err)
	}
	if len(must(events.Search(ctx, entities.SearchFilter{FreeOnly: true}))) != 1 {
		t.Fatal("free filter")
	}
	if s := must(events.Suggest(ctx, "golng")); len(s) != 1 {
		t.Fatalf("typo-tolerant suggestion failed: %+v", s)
	}
	if len(must(events.Suggest(ctx, "100%"))) != 0 {
		t.Fatal("LIKE wildcard was not escaped")
	}
	must(events.GetPublicBySlug(ctx, org, "golang-meetup"))

	// Contract with Ticketing: the published event carries its projection fields.
	must(postgres.RelayOnce(ctx, pool, b, 100))
	msgs := b.take("event.event.published")
	if len(msgs) != 1 {
		t.Fatalf("published events relayed = %d", len(msgs))
	}
	var payload map[string]any
	if err := json.Unmarshal(msgs[0].payload, &payload); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"event_id", "organization_id", "status", "starts_at", "ends_at", "capacity", "version"} {
		if _, ok := payload[k]; !ok {
			t.Fatalf("event.published payload lacks %q", k)
		}
	}

	ev = must(events.Cancel(ctx, org, ev.ID, owner, "venue flooded"))
	if ev.CancelledAt == nil {
		t.Fatal("cancelled_at not set")
	}
	var history int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM event.event_status_history WHERE event_id = $1`, ev.ID).Scan(&history)
	if history != 3 {
		t.Fatalf("status history rows = %d, want 3 (draft, published, cancelled)", history)
	}
}

func ptr[T any](v T) *T { return &v }
