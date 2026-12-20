package usecases

import (
	"context"
	"errors"
	"fmt"
	"strings"

	port "github.com/Reza-Namvaran/EventHub/auth-service/internal/application/ports/outbound"
	"github.com/Reza-Namvaran/EventHub/auth-service/internal/domain/entities"
)

type ValidateToken struct {
	idp port.IdentityProvider
}

func NewValidateToken(idp port.IdentityProvider) *ValidateToken {
	return &ValidateToken{idp: idp}
}

func (uc *ValidateToken) Execute(ctx context.Context, accessToken string) (entities.TokenClaims, error) {
	accessToken = strings.TrimSpace(accessToken)
	if accessToken == "" {
		return entities.TokenClaims{}, fmt.Errorf("%w: token is required", ErrInvalidInput)
	}

	claims, err := uc.idp.Validate(ctx, accessToken)
	if err != nil {
		if errors.Is(err, port.ErrInvalidToken) {
			return entities.TokenClaims{}, err
		}
		return entities.TokenClaims{}, fmt.Errorf("validate token: %w", err)
	}
	return claims, nil
}
