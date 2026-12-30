// Package event is the domain and port of the Event service: the event
// catalogue, venues, categories, publication lifecycle and discovery.
package entities

import (
	"time"

	"github.com/google/uuid"
)

type Format string
type Visibility string
type Status string

const (
	FormatInPerson Format = "in_person"
	FormatOnline   Format = "online"
	FormatHybrid   Format = "hybrid"

	VisibilityPublic   Visibility = "public"
	VisibilityUnlisted Visibility = "unlisted"
	VisibilityPrivate  Visibility = "private"

	StatusDraft       Status = "draft"
	StatusPublished   Status = "published"
	StatusUnpublished Status = "unpublished"
	StatusCancelled   Status = "cancelled"
	StatusCompleted   Status = "completed"
)

type Event struct {
	ID                   uuid.UUID
	OrganizationID       uuid.UUID
	CreatedBy            uuid.UUID
	CategoryID           uuid.UUID
	VenueID              *uuid.UUID
	Slug                 string
	Title                string
	Summary              *string
	DescriptionMD        *string
	Format               Format
	Visibility           Visibility
	Status               Status
	StartsAt             time.Time
	EndsAt               time.Time
	TimeZone             string
	RegistrationOpensAt  *time.Time
	RegistrationClosesAt *time.Time
	Capacity             int
	PriceFromMinor       *int64
	PriceCurrency        *string
	PublishedAt          *time.Time
	CancelledAt          *time.Time
	CreatedAt            time.Time
	UpdatedAt            time.Time
	Version              int
}

// Draft is the editable part of an event.
type Draft struct {
	CategoryID           uuid.UUID
	VenueID              *uuid.UUID
	Slug                 string
	Title                string
	Summary              *string
	DescriptionMD        *string
	Format               Format
	Visibility           Visibility
	StartsAt             time.Time
	EndsAt               time.Time
	TimeZone             string
	RegistrationOpensAt  *time.Time
	RegistrationClosesAt *time.Time
	Capacity             int
}

type Venue struct {
	ID             uuid.UUID
	OrganizationID uuid.UUID
	Name           string
	AddressLine1   string
	City           string
	CountryCode    string
	Latitude       *float64
	Longitude      *float64
	TimeZone       string
	MaxCapacity    *int
}

type Category struct {
	ID       uuid.UUID
	ParentID *uuid.UUID
	Slug     string
	Name     string
}

// Card is the lightweight shape used in search results and listings.
type Card struct {
	ID             uuid.UUID
	OrganizationID uuid.UUID
	Slug           string
	Title          string
	Summary        *string
	Format         Format
	StartsAt       time.Time
	TimeZone       string
	City           *string
	CategorySlug   string
	PriceFromMinor *int64
	PriceCurrency  *string
	Rank           float32
}

// SearchFilter covers the discovery requirements: text, category, date,
// location, price and format. Zero values mean "no filter".
type SearchFilter struct {
	Text          string
	CategorySlug  string
	From, To      *time.Time
	City          string
	CountryCode   string
	MaxPriceMinor *int64
	FreeOnly      bool
	Format        Format
	Limit         int
	// Keyset cursor: the starts_at and id of the last card on the previous page.
	AfterStartsAt *time.Time
	AfterID       *uuid.UUID
}

type Suggestion struct {
	Slug     string
	Title    string
	StartsAt time.Time
}
