// Package crypto is the outbound adapter that signs ticket QR tokens.
package crypto

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/google/uuid"

	"ticketing-service/internal/application/ports/outbound"
)

type qrClaims struct {
	TicketID uuid.UUID `json:"t"`
	EventID  uuid.UUID `json:"e"`
	Nonce    []byte    `json:"n"`
	KeyID    string    `json:"k"`
}

// Ed25519Signer signs with one current key and verifies with any known key,
// so keys can be rotated without invalidating tickets already issued.
type Ed25519Signer struct {
	CurrentKeyID string
	Private      ed25519.PrivateKey
	PublicKeys   map[string]ed25519.PublicKey
}

var _ outbound.TicketSigner = (*Ed25519Signer)(nil)

func (s *Ed25519Signer) KeyID() string { return s.CurrentKeyID }

// Sign returns base64url(claims) "." base64url(signature). Ed25519 is
// deterministic, so re-signing the same ticket yields the same token.
func (s *Ed25519Signer) Sign(ticketID, eventID uuid.UUID, nonce []byte) (string, error) {
	body, err := json.Marshal(qrClaims{TicketID: ticketID, EventID: eventID, Nonce: nonce, KeyID: s.CurrentKeyID})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(body) + "." + enc.EncodeToString(ed25519.Sign(s.Private, body)), nil
}

func (s *Ed25519Signer) Verify(token string) (uuid.UUID, uuid.UUID, []byte, error) {
	bad := func() (uuid.UUID, uuid.UUID, []byte, error) { return uuid.Nil, uuid.Nil, nil, outbound.ErrBadQRToken }
	enc := base64.RawURLEncoding
	b64Body, b64Sig, ok := strings.Cut(token, ".")
	if !ok {
		return bad()
	}
	body, err1 := enc.DecodeString(b64Body)
	sig, err2 := enc.DecodeString(b64Sig)
	if err1 != nil || err2 != nil {
		return bad()
	}
	var c qrClaims
	if json.Unmarshal(body, &c) != nil {
		return bad()
	}
	pub, ok := s.PublicKeys[c.KeyID]
	if !ok || !ed25519.Verify(pub, body, sig) {
		return bad()
	}
	return c.TicketID, c.EventID, c.Nonce, nil
}
