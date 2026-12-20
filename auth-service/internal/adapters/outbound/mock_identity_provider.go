package outbound

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	port "github.com/Reza-Namvaran/EventHub/auth-service/internal/application/ports/outbound"
	"github.com/Reza-Namvaran/EventHub/auth-service/internal/domain/entities"
	"github.com/Reza-Namvaran/EventHub/auth-service/internal/domain/valueobjects"
)

var _ port.IdentityProvider = (*MockIdentityProvider)(nil)

type mockUser struct {
	password string
	user     entities.User
}

type MockIdentityProvider struct {
	mu       sync.RWMutex
	users    map[string]mockUser
	tokens   map[string]entities.TokenClaims
	now      func() time.Time
	tokenTTL time.Duration
}

func NewMockIdentityProvider(now func() time.Time) *MockIdentityProvider {
	if now == nil {
		now = time.Now
	}
	m := &MockIdentityProvider{
		users:    make(map[string]mockUser),
		tokens:   make(map[string]entities.TokenClaims),
		now:      now,
		tokenTTL: 15 * time.Minute,
	}
	m.addUser("user-1", "alice@example.com", "password123", "Alice", valueobjects.RoleAttendee)
	m.addUser("user-2", "bob@example.com", "password123", "Bob", valueobjects.RoleAttendee, valueobjects.RoleOrganizer)
	m.addUser("user-3", "admin@example.com", "admin12345", "Admin", valueobjects.RolePlatformAdmin)
	return m
}

func (m *MockIdentityProvider) addUser(id, rawEmail, password, name string, roles ...valueobjects.Role) {
	email, err := valueobjects.NewEmail(rawEmail)
	if err != nil {
		panic(fmt.Sprintf("mock seed data has invalid email %q: %v", rawEmail, err))
	}
	m.users[email.String()] = mockUser{
		password: password,
		user: entities.User{
			ID:            id,
			Email:         email,
			Name:          name,
			EmailVerified: true,
			Roles:         roles,
		},
	}
}

func (m *MockIdentityProvider) Authenticate(ctx context.Context, email valueobjects.Email, password string) (entities.TokenPair, error) {
	if err := ctx.Err(); err != nil {
		return entities.TokenPair{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	u, ok := m.users[email.String()]
	if !ok || subtle.ConstantTimeCompare([]byte(u.password), []byte(password)) != 1 {
		return entities.TokenPair{}, port.ErrInvalidCredentials
	}

	access, err := randomToken()
	if err != nil {
		return entities.TokenPair{}, fmt.Errorf("mock idp: generate access token: %w", err)
	}
	refresh, err := randomToken()
	if err != nil {
		return entities.TokenPair{}, fmt.Errorf("mock idp: generate refresh token: %w", err)
	}

	expiresAt := m.now().Add(m.tokenTTL)
	m.tokens[access] = entities.TokenClaims{
		UserID:    u.user.ID,
		Email:     u.user.Email,
		Roles:     append([]valueobjects.Role(nil), u.user.Roles...), // کپی
		ExpiresAt: expiresAt,
	}

	return entities.TokenPair{
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresAt:    expiresAt,
	}, nil
}

func (m *MockIdentityProvider) Validate(ctx context.Context, accessToken string) (entities.TokenClaims, error) {
	if err := ctx.Err(); err != nil {
		return entities.TokenClaims{}, err
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	claims, ok := m.tokens[accessToken]
	if !ok {
		return entities.TokenClaims{}, port.ErrInvalidToken
	}
	if !m.now().Before(claims.ExpiresAt) {
		return entities.TokenClaims{}, port.ErrInvalidToken
	}
	return claims, nil
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
