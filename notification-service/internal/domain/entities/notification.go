// Package notification is the domain and port of the Notification service.
package entities

import (
	"time"

	"github.com/google/uuid"
)

type Channel string
type Category string

const (
	ChannelEmail Channel = "email"
	ChannelSMS   Channel = "sms"
	ChannelPush  Channel = "push"
	ChannelInApp Channel = "in_app"

	CategorySecurity      Category = "security"
	CategoryTransactional Category = "transactional"
	CategoryEventUpdate   Category = "event_update"
	CategoryMarketing     Category = "marketing"
)

// Outgoing is one message to deliver. Variables must never contain secrets:
// reset links and OTPs are injected by the sender at render time.
type Outgoing struct {
	UserID              *uuid.UUID
	RecipientCiphertext []byte
	RecipientHash       []byte // HMAC of the normalised address, for the suppression list
	Channel             Channel
	Category            Category
	TemplateKey         string
	Locale              string
	Variables           map[string]any
	CorrelationID       string // id of the domain event that caused it
}

type Delivery struct {
	ID                  uuid.UUID
	CreatedAt           time.Time
	RecipientCiphertext []byte
	Channel             Channel
	TemplateKey         string
	TemplateRevision    int
	Locale              string
	Variables           map[string]any
	Attempts            int16
}

type Template struct {
	Key      string
	Revision int
	Subject  *string
	BodyHTML *string
	BodyText string
}

type InboxItem struct {
	ID        uuid.UUID
	Title     string
	Body      string
	LinkPath  *string
	ReadAt    *time.Time
	CreatedAt time.Time
}
