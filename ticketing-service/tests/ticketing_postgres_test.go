package tests

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"ticketing-service/internal/adapters/outbound/crypto"
	"ticketing-service/internal/adapters/outbound/postgres"
	"ticketing-service/internal/application/ports/outbound"
	"ticketing-service/internal/domain/entities"
)

func TestTicketingRepository(t *testing.T) {
	superPool, adminURL := setupDB(t)
	pool := loginPool(t, adminURL, "ticketing_app") // least privilege: RLS applies
	ctx := context.Background()
	pub, priv, _ := ed25519.GenerateKey(nil)
	signer := &crypto.Ed25519Signer{CurrentKeyID: "k1", Private: priv, PublicKeys: map[string]ed25519.PublicKey{"k1": pub}}
	repo := postgres.NewTicketingRepository(pool, signer)
	org, owner, staff := uuid.New(), uuid.New(), uuid.New()
	eventID := uuid.New()

	// ---- the event.event.published message, exactly as event-service emits it
	start := time.Now().Add(2 * time.Hour) // doors open 4h before: scanning is allowed
	raw, _ := json.Marshal(map[string]any{"event_id": eventID, "organization_id": org, "title": "Golang Meetup",
		"status": "published", "visibility": "public", "starts_at": start, "ends_at": start.Add(3 * time.Hour),
		"time_zone": "Asia/Tehran", "registration_opens_at": nil, "registration_closes_at": nil, "capacity": 12, "version": 3})
	var snap entities.EventSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	if err := repo.ApplyEventSnapshot(ctx, "msg-1", snap); err != nil {
		t.Fatal(err)
	}
	if err := repo.ApplyEventSnapshot(ctx, "msg-1", snap); err != nil { // redelivery
		t.Fatal(err)
	}
	stale := snap
	stale.Version, stale.Status = 2, "draft"
	if err := repo.ApplyEventSnapshot(ctx, "msg-0-late", stale); err != nil { // older message arriving late
		t.Fatal(err)
	}

	// ---- ticket types
	two, eight := int16(2), 8
	free := must(repo.CreateTicketType(ctx, org, eventID, owner, entities.NewTicketType{Name: "Free", Kind: entities.KindFree, Currency: "USD", MaxPerOrder: 1}))
	vip := must(repo.CreateTicketType(ctx, org, eventID, owner, entities.NewTicketType{Name: "VIP", Kind: entities.KindVIP, PriceMinor: 5000, Currency: "USD", QuantityTotal: &eight, MaxPerUser: &two}))
	_, err := repo.CreateTicketType(ctx, uuid.New(), eventID, owner, entities.NewTicketType{Name: "Hijack", Kind: entities.KindFree, Currency: "USD"})
	wantErr(t, err, outbound.ErrInvalidReference) // cannot attach to another organisation's event
	_, err = repo.CreateTicketType(ctx, org, eventID, owner, entities.NewTicketType{Name: "Bad", Kind: entities.KindVIP, Currency: "USD"})
	wantErr(t, err, outbound.ErrInvariant) // a paid kind priced 0
	for _, id := range []uuid.UUID{free.ID, vip.ID} {
		if err := repo.SetTicketTypeStatus(ctx, org, id, "on_sale"); err != nil {
			t.Fatal(err)
		}
	}
	if av := must(repo.Availability(ctx, eventID)); len(av) != 2 || av[1].Remaining != 8 || !av[1].OnSaleNow {
		t.Fatalf("availability = %+v", av)
	}

	// ---- free registration: confirmed at once, idempotent, no duplicates
	req := entities.ReserveRequest{EventID: eventID, UserID: staff, HolderName: "Door Staff", IdempotencyKey: "free-key-0001",
		Items: []entities.ReserveItem{{TicketTypeID: free.ID, Quantity: 1}}}
	res := must(repo.Reserve(ctx, req))
	if res.Status != "confirmed" || res.Registration == nil || len(res.Registration.Tickets) != 1 {
		t.Fatalf("free order not confirmed: %+v", res)
	}
	freeTicket := res.Registration.Tickets[0]
	if replay := must(repo.Reserve(ctx, req)); replay.ID != res.ID || replay.Registration.Tickets[0].QRToken != freeTicket.QRToken {
		t.Fatal("idempotent replay returned a different result")
	}
	req.IdempotencyKey = "free-key-0002"
	_, err = repo.Reserve(ctx, req)
	wantErr(t, err, entities.ErrAlreadyRegistered)

	// ---- 30 buyers race for 8 VIP seats: exactly 8 may win
	var winners []entities.Reservation
	var mu sync.Mutex
	var wg sync.WaitGroup
	soldOut := 0
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := repo.Reserve(ctx, entities.ReserveRequest{EventID: eventID, UserID: uuid.New(), HolderName: "Buyer",
				IdempotencyKey: uuid.NewString(), Items: []entities.ReserveItem{{TicketTypeID: vip.ID, Quantity: 1}}})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				winners = append(winners, r)
			case errors.Is(err, entities.ErrSoldOut):
				soldOut++
			default:
				t.Errorf("buyer: %v", err)
			}
		}()
	}
	wg.Wait()
	if len(winners) != 8 || soldOut != 22 {
		t.Fatalf("winners=%d soldOut=%d, want 8 and 22", len(winners), soldOut)
	}

	// ---- event-wide capacity (12 = 1 free + 8 VIP + 3 more)
	for range 3 {
		must(repo.Reserve(ctx, entities.ReserveRequest{EventID: eventID, UserID: uuid.New(), HolderName: "Guest",
			IdempotencyKey: uuid.NewString(), Items: []entities.ReserveItem{{TicketTypeID: free.ID, Quantity: 1}}}))
	}
	_, err = repo.Reserve(ctx, entities.ReserveRequest{EventID: eventID, UserID: uuid.New(), HolderName: "Late",
		IdempotencyKey: uuid.NewString(), Items: []entities.ReserveItem{{TicketTypeID: free.ID, Quantity: 1}}})
	wantErr(t, err, entities.ErrSoldOut)

	// ---- unpaid holds expire and give stock back
	if _, err := superPool.Exec(ctx, `UPDATE ticketing.reservations SET expires_at = now() - interval '1 minute' WHERE id = ANY($1)`,
		[]uuid.UUID{winners[6].ID, winners[7].ID}); err != nil {
		t.Fatal(err)
	}
	if n := must(repo.ExpireDue(ctx, 100)); n != 2 {
		t.Fatalf("expired %d, want 2", n)
	}
	if n := must(repo.ExpireDue(ctx, 100)); n != 0 {
		t.Fatal("expiry is not idempotent")
	}
	if av := must(repo.Availability(ctx, eventID)); av[1].Remaining != 2 {
		t.Fatalf("VIP remaining = %d, want 2", av[1].Remaining)
	}

	// ---- per-user cap: one user, 2 allowed, asks for a 3rd
	greedy := uuid.New()
	must(repo.Reserve(ctx, entities.ReserveRequest{EventID: eventID, UserID: greedy, HolderName: "G", IdempotencyKey: uuid.NewString(),
		Items: []entities.ReserveItem{{TicketTypeID: vip.ID, Quantity: 2}}}))
	_, err = repo.Reserve(ctx, entities.ReserveRequest{EventID: eventID, UserID: greedy, HolderName: "G", IdempotencyKey: uuid.NewString(),
		Items: []entities.ReserveItem{{TicketTypeID: vip.ID, Quantity: 1}}})
	if !errors.Is(err, entities.ErrCheckoutInProgress) && !errors.Is(err, entities.ErrSoldOut) {
		t.Fatalf("second open checkout: %v", err)
	}

	// ---- payment.payment.succeeded arrives (from payment-service)
	paymentID := uuid.New()
	reg := must(repo.ConfirmPaid(ctx, "pay-msg-1", winners[0].ID, paymentID))
	if again := must(repo.ConfirmPaid(ctx, "pay-msg-1", winners[0].ID, paymentID)); again.ID != reg.ID || len(reg.Tickets) != 1 {
		t.Fatal("ConfirmPaid is not idempotent")
	}
	_, err = repo.ConfirmPaid(ctx, "pay-msg-late", winners[6].ID, uuid.New()) // that hold already expired
	wantErr(t, err, entities.ErrHoldExpired)
	if err := repo.FailPayment(ctx, "fail-1", winners[1].ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.CancelReservation(ctx, winners[2].UserID, winners[2].ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.CancelReservation(ctx, uuid.New(), winners[3].ID); !errors.Is(err, entities.ErrReservationNotFound) {
		t.Fatalf("a stranger cancelled someone else's reservation: %v", err)
	}

	// ---- check-in
	scan := func(token, code string, org uuid.UUID, clientID uuid.UUID) entities.CheckInOutcome {
		return must(repo.CheckIn(ctx, entities.CheckInRequest{OrganizationID: org, EventID: eventID, QRToken: token, Code: code,
			ScannedBy: staff, ClientScanID: clientID, ClientScannedAt: time.Now()}))
	}
	tok, first := reg.Tickets[0].QRToken, uuid.New()
	if r := scan(tok, "", org, first); r.Result != entities.ScanAdmitted || r.HolderName != "Buyer" || r.TicketTypeName != "VIP" {
		t.Fatalf("first scan = %+v", r)
	}
	if r := scan(tok, "", org, first); r.Result != entities.ScanAdmitted {
		t.Fatal("offline re-sync of the same scan must return the original result")
	}
	if r := scan(tok, "", org, uuid.New()); r.Result != entities.ScanDuplicate || r.CheckedInAt == nil {
		t.Fatalf("second scan = %+v", r)
	}
	if r := scan(tok[:len(tok)-4]+"AAAA", "", org, uuid.New()); r.Result != entities.ScanInvalidSignature {
		t.Fatalf("forged token = %+v", r)
	}
	code := strings.ToLower(freeTicket.Code)
	if r := scan("", code, uuid.New(), uuid.New()); r.Result != entities.ScanUnknownTicket {
		t.Fatalf("RLS: another organisation could see the ticket: %+v", r)
	}
	if r := scan("", code, org, uuid.New()); r.Result != entities.ScanAdmitted {
		t.Fatalf("manual code entry = %+v", r)
	}

	// ---- dashboard, attendee list, CSV export
	d := must(repo.Dashboard(ctx, org, eventID))
	if d.Capacity != 12 || d.Sold != 5 || d.CheckedIn != 2 || d.Registrations != 5 {
		t.Fatalf("dashboard = %+v", d)
	}
	if rows := must(repo.ListAttendees(ctx, org, eventID, nil, 100)); len(rows) != 5 {
		t.Fatalf("attendees = %d, want 5", len(rows))
	}
	if len(must(repo.ListAttendees(ctx, uuid.New(), eventID, nil, 100))) != 0 {
		t.Fatal("RLS: another organisation saw the attendee list")
	}
	if _, err := superPool.Exec(ctx, `UPDATE ticketing.tickets SET holder_name = '=HYPERLINK("x")' WHERE id = $1`, reg.Tickets[0].ID); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	n := must(repo.ExportAttendeesCSV(ctx, org, eventID, &buf))
	if n != 5 || !strings.HasPrefix(buf.String(), "ticket_code,holder_name,ticket_type,status,registered_at,checked_in_at\n") ||
		!strings.Contains(buf.String(), `"'=HYPERLINK(""x"")"`) {
		t.Fatalf("csv (%d rows):\n%s", n, buf.String())
	}
	if mine := must(repo.MyTickets(ctx, staff, 10)); len(mine) != 1 || mine[0].Status != "checked_in" {
		t.Fatalf("MyTickets = %+v", mine)
	}

	// ---- least privilege
	if _, err := pool.Exec(ctx, `DELETE FROM ticketing.tickets`); err == nil {
		t.Fatal("the app role must not be able to DELETE tickets")
	}
	if _, err := superPool.Exec(ctx, `UPDATE ticketing.ticket_types SET quantity_sold = 100 WHERE id = $1`, vip.ID); err == nil {
		t.Fatal("CHECK constraint must stop an oversell even from a superuser")
	}
}
