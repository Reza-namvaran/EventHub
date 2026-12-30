package outbound

import (
	"errors"

	"github.com/google/uuid"
)

var ErrBadQRToken = errors.New("invalid ticket QR token")

// TicketSigner signs and verifies the token printed as a ticket's QR code.
// The production adapter calls a KMS / Vault Transit key; door scanners hold
// only the public key, so they can verify tickets while offline.
type TicketSigner interface {
	KeyID() string
	Sign(ticketID, eventID uuid.UUID, nonce []byte) (string, error)
	Verify(token string) (ticketID, eventID uuid.UUID, nonce []byte, err error)
}
