package outbound

import "github.com/Reza-namvaran/EventHub/authz-service/authz-service/internal/domain/entities"

type AuthorizationRepo interface {
	HasPermission(userID string, permission entities.Permission) (bool, error)
}