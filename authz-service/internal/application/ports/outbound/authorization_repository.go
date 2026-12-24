package outbound

import (
	"context"

	"github.com/Reza-namvaran/EventHub/authz-service/internal/domain/entities"
)

type AuthorizationRepo interface {
	HasPermission(ctx context.Context, userID, organizationID string, permission entities.Permission) (bool, error)
}
