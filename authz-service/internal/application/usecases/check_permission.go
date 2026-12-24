package usecases

import (
	"context"

	"github.com/Reza-namvaran/EventHub/authz-service/internal/application/ports/outbound"
	"github.com/Reza-namvaran/EventHub/authz-service/internal/domain/entities"
)

type CheckPermissionUseCase struct {
	repo outbound.AuthorizationRepo
}

func NewCheckPermissionUseCase(repo outbound.AuthorizationRepo) *CheckPermissionUseCase {
	return &CheckPermissionUseCase{repo: repo}
}

func (uc *CheckPermissionUseCase) Execute(ctx context.Context, userID, OrganizationID string, permission entities.Permission) (bool, error) {
	return uc.repo.HasPermission(ctx, userID, OrganizationID, permission)
}
