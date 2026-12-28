package tests

import (
	"context"
	"testing"
	"time"

	"github.com/Reza-Namvaran/EventHub/auth-service/internal/adapters/outbound/postgres"
	"github.com/Reza-Namvaran/EventHub/auth-service/internal/application/ports/outbound"
	"github.com/Reza-Namvaran/EventHub/auth-service/internal/domain/entities"
)

func TestUserProfileRepository(t *testing.T) {
	pool, _ := setupDB(t)
	ctx := context.Background()
	users := postgres.NewUserProfileRepository(pool)
	b := &bus{}

	nu := entities.NewUserProfile{IdpSubject: "kc-owner", Email: "Owner@Example.org", DisplayName: "Owner", Locale: "en", TimeZone: "UTC", DataKeyID: "dek-1"}
	owner := must(users.UpsertFromIdP(ctx, nu))
	if again := must(users.UpsertFromIdP(ctx, nu)); again.ID != owner.ID {
		t.Fatal("second login created a duplicate user")
	}
	if n := must(postgres.RelayOnce(ctx, pool, b, 100)); n != 1 || len(b.take("identity.user.registered")) != 1 {
		t.Fatalf("want exactly one user.registered event, relayed %d", n)
	}

	_, err := users.UpsertFromIdP(ctx, entities.NewUserProfile{IdpSubject: "kc-x", Email: "OWNER@example.org", DisplayName: "X", Locale: "en", TimeZone: "UTC", DataKeyID: "dek-3"})
	wantErr(t, err, outbound.ErrConflict) // e-mail is unique, case-insensitively

	if err := users.MarkEmailVerified(ctx, owner.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	u := must(users.GetByIdpSubject(ctx, "kc-owner"))
	if u.Status != entities.StatusActive {
		t.Fatalf("status %s, want active", u.Status)
	}

	_, err = users.UpdateProfile(ctx, owner.ID, 1, entities.ProfileUpdate{DisplayName: "Stale", Locale: "en", TimeZone: "UTC"})
	wantErr(t, err, outbound.ErrStaleVersion) // optimistic locking
	must(users.UpdateProfile(ctx, owner.ID, u.Version, entities.ProfileUpdate{DisplayName: "Owner Name", Locale: "fa-IR", TimeZone: "Asia/Tehran"}))

	admin := must(users.UpsertFromIdP(ctx, entities.NewUserProfile{IdpSubject: "kc-admin", Email: "admin@example.org", DisplayName: "Admin", Locale: "en", TimeZone: "UTC", DataKeyID: "dek-2"}))
	wantErr(t, users.GrantPlatformRole(ctx, owner.ID, entities.RolePlatformAdmin, owner.ID, "self", nil), outbound.ErrInvariant) // no self-elevation
	past := time.Now().Add(-time.Hour)
	if err := users.GrantPlatformRole(ctx, owner.ID, entities.RoleSupportAgent, admin.ID, "on call", &past); err == nil {
		t.Fatal("an already-expired grant must be rejected")
	}
	if err := users.GrantPlatformRole(ctx, owner.ID, entities.RolePlatformAdmin, admin.ID, "ops rota", nil); err != nil {
		t.Fatal(err)
	}
	if roles := must(users.PlatformRoles(ctx, owner.ID)); len(roles) != 1 {
		t.Fatalf("roles = %v", roles)
	}
	if err := users.RecordConsent(ctx, owner.ID, "privacy_policy", "2026-12", true); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `UPDATE identity.user_consents SET granted = false`)
	if err == nil {
		t.Fatal("consent ledger must be append-only")
	}
}
