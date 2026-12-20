package entities

import (
	"time"

	"github.com/Reza-Namvaran/EventHub/auth-service/internal/domain/valueobjects"
)

type TokenPair struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    time.Time
}

func (t TokenPair) IsExpired(now time.Time) bool {
	return !now.Before(t.ExpiresAt)
}

type TokenClaims struct {
	UserID    string
	Email     valueobjects.Email
	Roles     []valueobjects.Role
	ExpiresAt time.Time
}
