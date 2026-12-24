package tests

import (
	"context"
	"testing"

	"github.com/Reza-namvaran/EventHub/authz-service/internal/adapters/outbound"
	"github.com/Reza-namvaran/EventHub/authz-service/internal/domain/entities"
)

func TestMemoryAuthorizationRepoHasPermission(t *testing.T) {
	repo := outbound.NewMemoryAuthorizationRepository()

	ctx := context.Background()

	permission := entities.Permission{
		Resource: "event",
		Action:   "create",
	}

	repo.Grant("org-123", "user-123", permission)

	tests := []struct {
		name           string
		userID         string
		organizationID string
		permission     entities.Permission
		want           bool
	}{
		{
			name:           "permission granted",
			userID:         "user-123",
			organizationID: "org-123",
			permission:     permission,
			want:           true,
		},
		{
			name:           "wrong action",
			userID:         "user-123",
			organizationID: "org-123",
			permission: entities.Permission{
				Resource: "event",
				Action:   "delete",
			},
			want: false,
		},
		{
			name:           "wrong resource",
			userID:         "user-123",
			organizationID: "org-123",
			permission: entities.Permission{
				Resource: "user",
				Action:   "create",
			},
			want: false,
		},
		{
			name:           "unknown user",
			userID:         "user-456",
			organizationID: "org-123",
			permission:     permission,
			want:           false,
		},
		{
			name:           "same user in another organization",
			userID:         "user-123",
			organizationID: "org-456",
			permission:     permission,
			want:           false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := repo.HasPermission(
				ctx,
				tt.userID,
				tt.organizationID,
				tt.permission,
			)

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if got != tt.want {
				t.Errorf("HasPermission() = %v, want %v", got, tt.want)
			}
		})
	}
}