// Package identity is the domain and port of the Identity service.
// Credentials (passwords, MFA, OTP, reset tokens) live in Keycloak; this
// service keeps the application profile keyed by the Keycloak subject.
package entities

import (
	"time"

	"github.com/google/uuid"
)

type UserStatus string

const (
	StatusPendingVerification UserStatus = "pending_verification"
	StatusActive              UserStatus = "active"
	StatusSuspended           UserStatus = "suspended"
	StatusDeactivated         UserStatus = "deactivated"
)

type UserProfile struct {
	ID              uuid.UUID
	IdpSubject      string
	Email           string
	EmailVerifiedAt *time.Time
	DisplayName     string
	GivenName       *string
	FamilyName      *string
	Locale          string
	TimeZone        string
	Status          UserStatus
	MFAEnrolled     bool
	DataKeyID       string
	LastLoginAt     *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Version         int
}

// NewUserProfile is what the Keycloak "user registered" event gives us.
type NewUserProfile struct {
	IdpSubject  string
	Email       string
	DisplayName string
	Locale      string
	TimeZone    string
	DataKeyID   string
}

type ProfileUpdate struct {
	DisplayName string
	GivenName   *string
	FamilyName  *string
	Locale      string
	TimeZone    string
}

type PlatformRole string

const (
	RolePlatformAdmin PlatformRole = "platform_admin"
	RoleSupportAgent  PlatformRole = "support_agent"
)

// Repository is the outbound port; postgres.UserRepository implements it.
