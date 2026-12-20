package outbound

import (
	"github.com/Reza-namvaran/EventHub/authz-service/authz-service/internal/domain/entities"
)

type MemoryAuthorizationRepo struct {
	permissions map[string][]entities.Permission
}

func NewMemoryAuthorizationRepository() *MemoryAuthorizationRepo {
	return &MemoryAuthorizationRepo{
		permissions: make(map[string][]entities.Permission),
	}
}

func (r *MemoryAuthorizationRepo) HasPermission(userID string, permission entities.Permission) (bool, error) {
	userpermissions, exists := r.permissions[userID]

	if !exists {
		return false, nil
	}

	for _, p := range userpermissions {
		if p.Resource == permission.Resource && p.Action == permission.Action {
			return true, nil
		}
	}

	return false, nil
}