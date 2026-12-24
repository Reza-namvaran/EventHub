package tests

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Reza-namvaran/EventHub/auth-service/internal/adapters/outbound"
	port "github.com/Reza-namvaran/EventHub/auth-service/internal/application/ports/outbound"
	"github.com/Reza-namvaran/EventHub/auth-service/internal/application/usecases"
	"github.com/Reza-namvaran/EventHub/auth-service/internal/domain/valueobjects"
)

func TestValidateToken(t *testing.T) {
	ctx := context.Background()
	idp := outbound.NewMockIdentityProvider(nil)
	auth := usecases.NewAuthenticateUser(idp)
	validate := usecases.NewValidateToken(idp)

	tokens, err := auth.Execute(ctx, usecases.AuthenticateUserInput{
		Email: "bob@example.com", Password: "password123",
	})
	if err != nil {
		t.Fatalf("setup login failed: %v", err)
	}

	tests := []struct {
		name    string
		token   string
		wantErr error
	}{
		{"valid token", tokens.AccessToken, nil},
		{"unknown token", "garbage", port.ErrInvalidToken},
		{"empty token", "", usecases.ErrInvalidInput},
		{"whitespace token", "   ", usecases.ErrInvalidInput},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claims, err := validate.Execute(ctx, tt.token)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				return
			}
			if claims.Email.String() != "bob@example.com" {
				t.Errorf("email = %q, want bob@example.com", claims.Email.String())
			}
			hasOrganizer := false
			for _, r := range claims.Roles {
				if r == valueobjects.RoleOrganizer {
					hasOrganizer = true
				}
			}
			if !hasOrganizer {
				t.Error("expected organizer role in claims")
			}
		})
	}
}

func TestValidateToken_Expired(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	idp := outbound.NewMockIdentityProvider(func() time.Time { return now })

	tokens, err := usecases.NewAuthenticateUser(idp).Execute(ctx, usecases.AuthenticateUserInput{
		Email: "alice@example.com", Password: "password123",
	})
	if err != nil {
		t.Fatalf("setup login failed: %v", err)
	}
	validate := usecases.NewValidateToken(idp)

	if _, err := validate.Execute(ctx, tokens.AccessToken); err != nil {
		t.Fatalf("token should be valid right after login: %v", err)
	}

	now = now.Add(time.Hour)

	if _, err := validate.Execute(ctx, tokens.AccessToken); !errors.Is(err, port.ErrInvalidToken) {
		t.Fatalf("error = %v, want ErrInvalidToken", err)
	}
}
