// Package organization is the domain and port of the Organisation service:
// organisations, membership and role-based access control.
package entities

import (
	"time"

	"github.com/google/uuid"
)

type Kind string

const (
	KindPersonal  Kind = "personal"
	KindTeam      Kind = "team"
	KindEducation Kind = "education"
	KindBusiness  Kind = "business"
	KindNonProfit Kind = "non_profit"
)

type Organization struct {
	ID              uuid.UUID
	Slug            string
	Kind            Kind
	Name            string
	Description     *string
	DefaultCurrency string
	DefaultTimeZone string
	Status          string
	OwnerUserID     uuid.UUID
	VerifiedAt      *time.Time
	CreatedAt       time.Time
	Version         int
}

type NewOrganization struct {
	Slug            string
	Kind            Kind
	Name            string
	Description     *string
	DefaultCurrency string
	DefaultTimeZone string
	OwnerUserID     uuid.UUID
}

// Membership is one organisation as seen by one user (the "my organisations" list).
type Membership struct {
	Organization Organization
	Roles        []string
}

type Member struct {
	UserID   uuid.UUID
	Status   string
	Roles    []string
	JoinedAt time.Time
}

type Invitation struct {
	ID             uuid.UUID
	OrganizationID uuid.UUID
	Email          string
	RoleID         uuid.UUID
	ExpiresAt      time.Time
}

// Well-known permission keys (seeded in 02_organization.sql).
const (
	PermEventCreate        = "event.create"
	PermEventPublish       = "event.publish"
	PermTicketTypeManage   = "ticket_type.manage"
	PermRegistrationExport = "registration.export"
	PermTicketScan         = "ticket.scan"
	PermPaymentRefund      = "payment.refund"
	PermMemberManage       = "member.manage"
)
