package outbound

import (
	"context"
	"errors"

	"github.com/Reza-Namvaran/EventHub/auth-service/internal/domain/entities"
	"github.com/Reza-Namvaran/EventHub/auth-service/internal/domain/valueobjects"
)

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrInvalidToken       = errors.New("invalid or expired token")
)

type IdentityProvider interface {
	Authenticate(ctx context.Context, email valueobjects.Email, password string) (entities.TokenPair, error)
	Validate(ctx context.Context, accessToken string) (entities.TokenClaims, error)
}
