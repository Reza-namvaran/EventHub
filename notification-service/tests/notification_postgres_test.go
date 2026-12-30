package tests

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"notification-service/internal/adapters/outbound/postgres"
	"notification-service/internal/application/ports/outbound"
	"notification-service/internal/domain/entities"
)

func TestNotificationRepository(t *testing.T) {
	pool, _ := setupDB(t)
	ctx := context.Background()
	repo := postgres.NewNotificationRepository(pool)
	user := uuid.New()

	if _, err := pool.Exec(ctx, `
		INSERT INTO notification.templates (key, channel, category, locale, revision, subject, body_text, is_active, created_by)
		VALUES ('ticket.issued', 'email', 'transactional', 'en', 1, 'Your tickets', 'Hi {{name}}', true, $1)`, user); err != nil {
		t.Fatal(err)
	}
	out := entities.Outgoing{UserID: &user, RecipientCiphertext: []byte("enc"), RecipientHash: []byte("h1"),
		Channel: entities.ChannelEmail, Category: entities.CategoryTransactional, TemplateKey: "ticket.issued",
		Locale: "en", Variables: map[string]any{"name": "Owner"}, CorrelationID: "corr-1"}
	if !must(repo.Enqueue(ctx, "m-1", out)) {
		t.Fatal("not queued")
	}
	if must(repo.Enqueue(ctx, "m-1", out)) {
		t.Fatal("the same message was queued twice")
	}
	batch := must(repo.ClaimDue(ctx, 10))
	if len(batch) != 1 || len(must(repo.ClaimDue(ctx, 10))) != 0 {
		t.Fatal("each message must be handed to exactly one worker")
	}
	if err := repo.MarkFailed(ctx, batch[0], "smtp 451", false); err != nil {
		t.Fatal(err)
	}
	if len(must(repo.ClaimDue(ctx, 10))) != 0 {
		t.Fatal("retry must wait for its backoff")
	}

	if err := repo.MarkBounced(ctx, "x", "y", entities.ChannelEmail, []byte("h2"), true); err != nil {
		t.Fatal(err)
	}
	out.RecipientHash = []byte("h2")
	if must(repo.Enqueue(ctx, "m-2", out)) {
		t.Fatal("a hard-bounced address was queued")
	}

	wantErr(t, repo.SetPreference(ctx, user, entities.CategorySecurity, entities.ChannelEmail, false), outbound.ErrInvariant)
	if err := repo.SetPreference(ctx, user, entities.CategoryMarketing, entities.ChannelEmail, false); err != nil {
		t.Fatal(err)
	}

	link := "/events/golang-meetup"
	if err := repo.AddInboxItem(ctx, user, "Ticket issued", "See you there", &link); err != nil {
		t.Fatal(err)
	}
	evil := "https://evil.example"
	if err := repo.AddInboxItem(ctx, user, "x", "y", &evil); err == nil {
		t.Fatal("absolute links must be rejected (open redirect)")
	}
	items := must(repo.ListInbox(ctx, user, true, 10))
	if len(items) != 1 {
		t.Fatalf("inbox = %+v", items)
	}
	if n := must(repo.MarkInboxRead(ctx, uuid.New(), []uuid.UUID{items[0].ID})); n != 0 {
		t.Fatal("a user marked someone else's inbox item")
	}
	if n := must(repo.MarkInboxRead(ctx, user, []uuid.UUID{items[0].ID})); n != 1 {
		t.Fatal("mark read failed")
	}
}
