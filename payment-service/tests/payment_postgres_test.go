package tests

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"payment-service/internal/adapters/outbound/postgres"
	"payment-service/internal/application/ports/outbound"
	"payment-service/internal/domain/entities"
)

func TestPaymentRepository(t *testing.T) {
	_, adminURL := setupDB(t)
	pool := loginPool(t, adminURL, "payment_app") // least privilege
	ctx := context.Background()
	repo := postgres.NewPaymentRepository(pool, 250) // 2.5% platform fee (test value)
	org, user := uuid.New(), uuid.New()
	b := &bus{}

	np := entities.NewPayment{ReservationID: uuid.New(), EventID: uuid.New(), OrganizationID: org, UserID: user,
		AmountMinor: 5000, Currency: "USD", Provider: "test-gateway", IdempotencyKey: "pay-key-1", ExpiresAt: time.Now().Add(10 * time.Minute)}
	p := must(repo.Create(ctx, np))
	if again := must(repo.Create(ctx, np)); again.ID != p.ID {
		t.Fatal("Create is not idempotent")
	}
	np.IdempotencyKey = "pay-key-2"
	_, err := repo.Create(ctx, np)
	wantErr(t, err, outbound.ErrConflict) // never two live payments for one reservation

	must(repo.AttachCheckout(ctx, p.ID, "gw-ref-1", "https://gateway.test/pay/gw-ref-1"))
	wh := entities.Webhook{Provider: "test-gateway", ProviderEventID: "evt-1", SignatureValid: true, Payload: json.RawMessage(`{"ref":"gw-ref-1"}`)}
	_, isNew, _ := repo.RecordWebhook(ctx, wh)
	_, replay, _ := repo.RecordWebhook(ctx, wh)
	if !isNew || replay {
		t.Fatal("webhook replay protection failed")
	}

	// Redirect and webhook race to mark the same payment: exactly one capture is booked.
	var wg sync.WaitGroup
	for _, src := range []entities.Source{entities.SourceWebhook, entities.SourceRedirect} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := repo.MarkSucceeded(ctx, p.ID, src, nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if bal := must(repo.Balances(ctx, org)); len(bal) != 1 || bal[0].BalanceMinor != 5000-125 {
		t.Fatalf("organiser balance = %+v, want 4875", bal)
	}
	must(postgres.RelayOnce(ctx, pool, b, 100))
	if n := len(b.take("payment.payment.succeeded")); n != 1 {
		t.Fatalf("payment.succeeded published %d times, want 1", n)
	}
	_, err = repo.MarkFailed(ctx, p.ID, "late", "late failure", entities.SourceWebhook)
	wantErr(t, err, entities.ErrIllegalTransition)

	// Refunds can never exceed what was paid, even across requests.
	must(repo.RequestRefund(ctx, p.ID, 2000, "attendee_request", user, "refund-1"))
	_, err = repo.RequestRefund(ctx, p.ID, 4000, "attendee_request", user, "refund-2")
	wantErr(t, err, entities.ErrRefundTooLarge)
	rf := must(repo.RequestRefund(ctx, p.ID, 3000, "attendee_request", user, "refund-3"))
	if again := must(repo.RequestRefund(ctx, p.ID, 3000, "attendee_request", user, "refund-3")); again.ID != rf.ID {
		t.Fatal("refund request is not idempotent")
	}
	if err := repo.CompleteRefund(ctx, rf.ID, "gw-refund-3"); err != nil {
		t.Fatal(err)
	}
	if err := repo.CompleteRefund(ctx, rf.ID, "gw-refund-3"); err != nil { // duplicate gateway callback
		t.Fatal(err)
	}
	if got := must(repo.GetByID(ctx, p.ID)); got.Status != entities.StatusRefunded || got.RefundedMinor != 5000 {
		t.Fatalf("payment = %+v", got)
	}
	_, err = repo.RequestRefund(ctx, p.ID, 1, "attendee_request", user, "refund-4")
	wantErr(t, err, entities.ErrNotRefundable)
	if bal := must(repo.Balances(ctx, org)); bal[0].BalanceMinor != 4875-3000 {
		t.Fatalf("balance after refund = %+v", bal)
	}

	// The ledger is immutable for the service role.
	_, err = pool.Exec(ctx, `UPDATE payment.ledger_entries SET amount_minor = 1`)
	wantErr(t, postgres.Translate(err), outbound.ErrForbidden)

	// Abandoned checkouts expire.
	stale := must(repo.Create(ctx, entities.NewPayment{ReservationID: uuid.New(), EventID: uuid.New(), OrganizationID: org, UserID: user,
		AmountMinor: 900, Currency: "USD", Provider: "test-gateway", IdempotencyKey: "pay-stale", ExpiresAt: time.Now().Add(-time.Hour)}))
	if n := must(repo.ExpireStale(ctx, 10)); n != 1 {
		t.Fatalf("expired %d, want 1", n)
	}
	if got := must(repo.GetByID(ctx, stale.ID)); got.Status != entities.StatusExpired {
		t.Fatalf("stale payment = %s", got.Status)
	}
}
