package outbound

import (
	"context"

	"github.com/Reza-namvaran/EventHub/authz-service/internal/domain/entities"
)

type MemoryAuthorizationRepo struct {
	permissions map[string]map[string][]entities.Permission
}

func NewMemoryAuthorizationRepository() *MemoryAuthorizationRepo {
	return &MemoryAuthorizationRepo{
		permissions: make(map[string]map[string][]entities.Permission),
	}
}

func (r *MemoryAuthorizationRepo) Grant(organizationID, userID string, permission entities.Permission) {
	if _, exists := r.permissions[organizationID]; !exists {
		r.permissions[organizationID] = make(map[string][]entities.Permission)
	}

	r.permissions[organizationID][userID] = append(
		r.permissions[organizationID][userID],
		permission,
	)
}

func (r *MemoryAuthorizationRepo) HasPermission(ctx context.Context, userID, organizationID string, permission entities.Permission) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	orgPermissions, exists := r.permissions[organizationID]
	if !exists {
		return false, nil
	}

	userPermissions, exists := orgPermissions[userID]
	if !exists {
		return false, nil
	}

	for _, p := range userPermissions {
		if p.Resource == permission.Resource && p.Action == permission.Action {
			return true, nil
		}
	}

	return false, nil
}
