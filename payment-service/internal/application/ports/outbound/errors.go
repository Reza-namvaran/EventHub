package outbound

import "errors"

// Errors every outbound repository may return. Adapters translate driver
// errors into these, so use cases never depend on PostgreSQL error codes.
var (
	ErrNotFound         = errors.New("not found")
	ErrConflict         = errors.New("conflict")           // unique violation: already exists
	ErrStaleVersion     = errors.New("stale version")      // optimistic lock lost: re-read and retry
	ErrInvariant        = errors.New("invariant violated") // CHECK / trigger / state machine rejected it
	ErrInvalidReference = errors.New("invalid reference")  // FK to nothing or to another tenant
	ErrForbidden        = errors.New("forbidden")          // privilege or append-only rule
)
