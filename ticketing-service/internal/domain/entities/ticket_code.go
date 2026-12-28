package entities

import (
	"crypto/rand"
	"crypto/subtle"
)

// crockford is Crockford's base32 alphabet: no I, L, O or U, so codes read
// aloud or typed at the door are unambiguous.
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// NewTicketCode returns a 10-character human-readable ticket code (50 random bits).
func NewTicketCode() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = crockford[b[i]&31]
	}
	return string(b)
}

// NewQRNonce returns the 16 random bytes stored in tickets.qr_nonce;
// replacing it revokes every earlier copy of the ticket's QR code.
func NewQRNonce() []byte {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return b
}

// NonceMatches compares in constant time.
func NonceMatches(a, b []byte) bool { return subtle.ConstantTimeCompare(a, b) == 1 }
