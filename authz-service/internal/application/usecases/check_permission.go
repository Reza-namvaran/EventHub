package usecases

import (
	"github.com/Reza-namvaran/EventHub/authz-service/authz-service/internal/application/ports/outbound"
	"github.com/Reza-namvaran/EventHub/authz-service/authz-service/internal/domain/entities"
)

type CheckPermissionUseCase struct {
	repo outbound.AuthorizationRepo
}

func NewCheckPermissionUseCase (repo outbound.AuthorizationRepo) *CheckPermissionUseCase {
	return &CheckPermissionUseCase{repo: repo}
}

func (uc *CheckPermissionUseCase) Execute (userID string, permission entities.Permission) (bool, error) {
	return uc.repo.HasPermission(userID, permission)
}
