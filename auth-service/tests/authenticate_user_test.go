package tests

import (
	"context"
	"errors"
	"testing"

	"github.com/Reza-namvaran/EventHub/auth-service/internal/adapters/outbound"
	port "github.com/Reza-namvaran/EventHub/auth-service/internal/application/ports/outbound"
	"github.com/Reza-namvaran/EventHub/auth-service/internal/application/usecases"
	"github.com/Reza-namvaran/EventHub/auth-service/internal/domain/entities"
	"github.com/Reza-namvaran/EventHub/auth-service/internal/domain/valueobjects"
)

func TestAuthenticateUser(t *testing.T) {
	uc := usecases.NewAuthenticateUser(outbound.NewMockIdentityProvider(nil))

	tests := []struct {
		name    string
		input   usecases.AuthenticateUserInput
		wantErr error
	}{
		{"valid credentials", usecases.AuthenticateUserInput{Email: "alice@example.com", Password: "password123"}, nil},
		{"email is case-insensitive", usecases.AuthenticateUserInput{Email: "  ALICE@Example.com ", Password: "password123"}, nil},
		{"wrong password", usecases.AuthenticateUserInput{Email: "alice@example.com", Password: "nope"}, port.ErrInvalidCredentials},
		{"unknown user", usecases.AuthenticateUserInput{Email: "ghost@example.com", Password: "password123"}, port.ErrInvalidCredentials},
		{"empty email", usecases.AuthenticateUserInput{Email: "", Password: "password123"}, usecases.ErrInvalidInput},
		{"malformed email", usecases.AuthenticateUserInput{Email: "not-an-email", Password: "password123"}, usecases.ErrInvalidInput},
		{"empty password", usecases.AuthenticateUserInput{Email: "alice@example.com", Password: ""}, usecases.ErrInvalidInput},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := uc.Execute(context.Background(), tt.input)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				if got.AccessToken != "" {
					t.Error("expected no tokens on failure")
				}
				return
			}
			if got.AccessToken == "" || got.RefreshToken == "" {
				t.Error("expected both tokens on success")
			}
		})
	}
}

type failingProvider struct{ err error }

func (f failingProvider) Authenticate(context.Context, valueobjects.Email, string) (entities.TokenPair, error) {
	return entities.TokenPair{}, f.err
}

func (f failingProvider) Validate(context.Context, string) (entities.TokenClaims, error) {
	return entities.TokenClaims{}, f.err
}

func TestAuthenticateUser_ProviderFailure(t *testing.T) {
	boom := errors.New("connection refused")
	uc := usecases.NewAuthenticateUser(failingProvider{err: boom})

	_, err := uc.Execute(context.Background(), usecases.AuthenticateUserInput{
		Email: "alice@example.com", Password: "password123",
	})

	if !errors.Is(err, boom) {
		t.Fatalf("expected wrapped provider error, got %v", err)
	}
	if errors.Is(err, port.ErrInvalidCredentials) {
		t.Fatal("a provider outage must not look like wrong credentials")
	}
}
