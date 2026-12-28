package outbound

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Reza-Namvaran/EventHub/auth-service/internal/domain/entities"
)

// UserProfileRepository is the outbound port implemented by adapters/outbound/postgres.
type UserProfileRepository interface {
	// UpsertFromIdP creates the profile on first login and is safe to call on every login.
	UpsertFromIdP(ctx context.Context, u entities.NewUserProfile) (entities.UserProfile, error)
	GetByID(ctx context.Context, id uuid.UUID) (entities.UserProfile, error)
	GetByIdpSubject(ctx context.Context, sub string) (entities.UserProfile, error)
	MarkEmailVerified(ctx context.Context, id uuid.UUID, at time.Time) error
	UpdateProfile(ctx context.Context, id uuid.UUID, expectedVersion int, p entities.ProfileUpdate) (entities.UserProfile, error)
	GrantPlatformRole(ctx context.Context, userID uuid.UUID, role entities.PlatformRole, grantedBy uuid.UUID, reason string, expiresAt *time.Time) error
	PlatformRoles(ctx context.Context, userID uuid.UUID) ([]entities.PlatformRole, error)
	RecordConsent(ctx context.Context, userID uuid.UUID, purpose, policyVersion string, granted bool) error
}
