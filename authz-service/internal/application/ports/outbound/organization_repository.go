package outbound

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Reza-namvaran/EventHub/authz-service/internal/domain/entities"
)

// OrganizationRepository is the outbound port implemented by adapters/outbound/postgres.
type OrganizationRepository interface {
	// Create inserts the organisation, makes the owner an active member and
	// grants the system "owner" role, all in one transaction.
	Create(ctx context.Context, o entities.NewOrganization) (entities.Organization, error)
	GetBySlug(ctx context.Context, slug string) (entities.Organization, error)
	ListForUser(ctx context.Context, userID uuid.UUID) ([]entities.Membership, error)
	ListMembers(ctx context.Context, orgID uuid.UUID, limit int, after *uuid.UUID) ([]entities.Member, error)
	AddMember(ctx context.Context, orgID, userID, invitedBy uuid.UUID, roleKey string) error
	RemoveMember(ctx context.Context, orgID, userID, removedBy uuid.UUID) error
	// EffectivePermissions answers "what may this user do in this organisation?";
	// the result is cached in Redis and embedded in authorisation decisions.
	EffectivePermissions(ctx context.Context, orgID, userID uuid.UUID) ([]string, error)
	HasPermission(ctx context.Context, orgID, userID uuid.UUID, permission string) (bool, error)
	// CreateInvitation stores only the SHA-256 of the token that is emailed.
	CreateInvitation(ctx context.Context, orgID uuid.UUID, email, roleKey string, invitedBy uuid.UUID, tokenHash []byte, ttl time.Duration) (entities.Invitation, error)
	AcceptInvitation(ctx context.Context, tokenHash []byte, userID uuid.UUID) (uuid.UUID, error)
}
