package tests

import (
	"context"
	"errors"
	"testing"

	"github.com/Reza-namvaran/EventHub/authz-service/internal/application/usecases"
	"github.com/Reza-namvaran/EventHub/authz-service/internal/domain/entities"
)

type MockAuthorizationRepo struct {
	HasPermissionResult bool
	Err                 error
}

func (m *MockAuthorizationRepo) HasPermission(ctx context.Context,
	userID, organizationID string,
	permission entities.Permission,
) (bool, error) {
	return m.HasPermissionResult, m.Err
}

func TestCheckPermissionUseCase(t *testing.T) {
	repoError := errors.New("repository error")

	tests := []struct {
		name    string
		repo    *MockAuthorizationRepo
		want    bool
		wantErr bool
	}{
		{
			name: "permission granted",
			repo: &MockAuthorizationRepo{
				HasPermissionResult: true,
			},
			want: true,
		},
		{
			name: "permission denied",
			repo: &MockAuthorizationRepo{
				HasPermissionResult: false,
			},
			want: false,
		},
		{
			name: "repository error",
			repo: &MockAuthorizationRepo{
				Err: repoError,
			},
			want:    false,
			wantErr: true,
		},
	}
	ctx := context.Background()

	permission := entities.Permission{
		Resource: "event",
		Action:   "create",
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useCase := usecases.NewCheckPermissionUseCase(tt.repo)

			got, err := useCase.Execute(ctx, "user-123", "org-123", permission)

			if (err != nil) != tt.wantErr {
				t.Errorf("Execute() error = %v, wantErr %v", err, tt.wantErr)
			}

			if got != tt.want {
				t.Errorf("Execute() = %v, want %v", got, tt.want)
			}
		})
	}
}
