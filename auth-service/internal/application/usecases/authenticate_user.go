package usecases

import (
	"context"
	"errors"
	"fmt"
	"strings"

	port "github.com/Reza-namvaran/EventHub/auth-service/internal/application/ports/outbound"
	"github.com/Reza-namvaran/EventHub/auth-service/internal/domain/entities"
	"github.com/Reza-namvaran/EventHub/auth-service/internal/domain/valueobjects"
)

type AuthenticateUserInput struct {
	Email    string
	Password string
}

type AuthenticateUser struct {
	idp port.IdentityProvider
}

func NewAuthenticateUser(idp port.IdentityProvider) *AuthenticateUser {
	return &AuthenticateUser{idp: idp}
}

func (uc *AuthenticateUser) Execute(ctx context.Context, in AuthenticateUserInput) (entities.TokenPair, error) {
	email, err := valueobjects.NewEmail(in.Email)
	if err != nil {
		return entities.TokenPair{}, fmt.Errorf("%w: email", ErrInvalidInput)
	}
	if strings.TrimSpace(in.Password) == "" {
		return entities.TokenPair{}, fmt.Errorf("%w: password is required", ErrInvalidInput)
	}

	tokens, err := uc.idp.Authenticate(ctx, email, in.Password)
	if err != nil {
		if errors.Is(err, port.ErrInvalidCredentials) {
			return entities.TokenPair{}, err
		}
		return entities.TokenPair{}, fmt.Errorf("authenticate user: %w", err)
	}
	return tokens, nil
}
