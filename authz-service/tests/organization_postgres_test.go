package tests

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Reza-namvaran/EventHub/authz-service/internal/adapters/outbound/postgres"
	"github.com/Reza-namvaran/EventHub/authz-service/internal/application/ports/outbound"
	"github.com/Reza-namvaran/EventHub/authz-service/internal/application/usecases"
	"github.com/Reza-namvaran/EventHub/authz-service/internal/domain/entities"
)

func TestOrganizationRepository(t *testing.T) {
	pool, _ := setupDB(t)
	ctx := context.Background()
	orgs := postgres.NewOrganizationRepository(pool)
	owner, staff := uuid.New(), uuid.New()

	org := must(orgs.Create(ctx, entities.NewOrganization{Slug: "basu-ce", Kind: entities.KindEducation, Name: "BASU Computer Engineering", DefaultCurrency: "USD", DefaultTimeZone: "Asia/Tehran", OwnerUserID: owner}))
	_, err := orgs.Create(ctx, entities.NewOrganization{Slug: "BASU-CE", Kind: entities.KindTeam, Name: "Dup", DefaultCurrency: "USD", DefaultTimeZone: "UTC", OwnerUserID: staff})
	wantErr(t, err, outbound.ErrConflict) // slug unique, case-insensitively

	mine := must(orgs.ListForUser(ctx, owner))
	if len(mine) != 1 || len(mine[0].Roles) != 1 || mine[0].Roles[0] != "owner" {
		t.Fatalf("ListForUser = %+v", mine)
	}
	if err := orgs.AddMember(ctx, org.ID, staff, owner, "check_in_staff"); err != nil {
		t.Fatal(err)
	}
	wantErr(t, orgs.AddMember(ctx, org.ID, uuid.New(), owner, "no_such_role"), outbound.ErrInvalidReference)
	if !must(orgs.HasPermission(ctx, org.ID, staff, entities.PermTicketScan)) {
		t.Fatal("check-in staff should be able to scan tickets")
	}
	if must(orgs.HasPermission(ctx, org.ID, staff, entities.PermPaymentRefund)) {
		t.Fatal("check-in staff must not issue refunds")
	}
	if must(orgs.HasPermission(ctx, uuid.New(), staff, entities.PermTicketScan)) {
		t.Fatal("permission leaked into another organisation")
	}
	if n := len(must(orgs.EffectivePermissions(ctx, org.ID, owner))); n != 11 {
		t.Fatalf("owner has %d permissions, want all 11", n)
	}
	wantErr(t, orgs.RemoveMember(ctx, org.ID, owner, owner), outbound.ErrInvariant) // owner cannot be removed

	hash := []byte("0123456789abcdef0123456789abcdef")
	must(orgs.CreateInvitation(ctx, org.ID, "new@example.org", "organizer", owner, hash, time.Hour))
	if got := must(orgs.AcceptInvitation(ctx, hash, uuid.New())); got != org.ID {
		t.Fatal("accepted into the wrong organisation")
	}
	_, err = orgs.AcceptInvitation(ctx, hash, uuid.New())
	wantErr(t, err, outbound.ErrNotFound) // invitation tokens are single use
	if n := len(must(orgs.ListMembers(ctx, org.ID, 10, nil))); n != 3 {
		t.Fatalf("members = %d, want 3", n)
	}
	if err := orgs.RemoveMember(ctx, org.ID, staff, owner); err != nil {
		t.Fatal(err)
	}
	if must(orgs.HasPermission(ctx, org.ID, staff, entities.PermTicketScan)) {
		t.Fatal("a removed member kept their permissions")
	}

	// The team's existing use case, now backed by PostgreSQL instead of memory.
	check := usecases.NewCheckPermissionUseCase(postgres.NewAuthorizationRepository(pool))
	publish := entities.Permission{Resource: "event", Action: "publish"}
	if ok := must(check.Execute(ctx, owner.String(), org.ID.String(), publish)); !ok {
		t.Fatal("owner should be allowed to publish events")
	}
	if ok := must(check.Execute(ctx, uuid.NewString(), org.ID.String(), publish)); ok {
		t.Fatal("a stranger must not be allowed")
	}
	if ok := must(check.Execute(ctx, owner.String(), uuid.NewString(), publish)); ok {
		t.Fatal("a permission in one organisation must not apply in another")
	}
}
