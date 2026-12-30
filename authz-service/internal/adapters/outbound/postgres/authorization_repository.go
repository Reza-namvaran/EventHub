package postgres

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Reza-namvaran/EventHub/authz-service/internal/application/ports/outbound"
	"github.com/Reza-namvaran/EventHub/authz-service/internal/domain/entities"
)

// AuthorizationRepository implements the team's outbound.AuthorizationRepo
// port on top of org_db, so CheckPermissionUseCase runs against PostgreSQL
// instead of the in-memory repository without any change.
type AuthorizationRepository struct {
	pool *pgxpool.Pool
}

func NewAuthorizationRepository(pool *pgxpool.Pool) *AuthorizationRepository {
	return &AuthorizationRepository{pool: pool}
}

var _ outbound.AuthorizationRepo = (*AuthorizationRepository)(nil)

// The permission key in org.permissions is "<resource>.<action>", e.g. "event.publish".
// Every condition sits in the joins, so suspending the organisation or removing
// the member takes effect on the very next check.
const hasPermissionSQL = `
SELECT EXISTS (
  SELECT 1
    FROM org.organization_members m
    JOIN org.organizations o     ON o.id = m.organization_id AND o.status = 'active' AND o.deleted_at IS NULL
    JOIN org.member_roles mr     ON mr.organization_id = m.organization_id AND mr.user_id = m.user_id
    JOIN org.role_permissions rp ON rp.role_id = mr.role_id
   WHERE m.organization_id = $1 AND m.user_id = $2 AND m.status = 'active'
     AND rp.permission_key = $3)`

// HasPermission answers "may this user do this, in this organisation?".
// IDs that are not UUIDs cannot belong to anyone, so they are denied, not errors.
func (r *AuthorizationRepository) HasPermission(ctx context.Context, userID, organizationID string, permission entities.Permission) (bool, error) {
	uid, err := uuid.Parse(userID)
	if err != nil {
		return false, nil
	}
	oid, err := uuid.Parse(organizationID)
	if err != nil {
		return false, nil
	}
	var ok bool
	err = r.pool.QueryRow(ctx, hasPermissionSQL, oid, uid, permission.Resource+"."+permission.Action).Scan(&ok)
	return ok, Translate(err)
}
