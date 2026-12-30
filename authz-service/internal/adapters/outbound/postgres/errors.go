package postgres

import (
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Reza-namvaran/EventHub/authz-service/internal/application/ports/outbound"
)

// Translate maps a pgx/PostgreSQL error to a port-level error, keeping the
// constraint name so callers can tell, for example, "sold out" from "duplicate".
func Translate(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return outbound.ErrNotFound
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}
	switch pgErr.Code {
	case "23505":
		return &ConstraintError{Kind: outbound.ErrConflict, Constraint: pgErr.ConstraintName, cause: err}
	case "23514":
		return &ConstraintError{Kind: outbound.ErrInvariant, Constraint: pgErr.ConstraintName, cause: err}
	case "23503":
		return &ConstraintError{Kind: outbound.ErrInvalidReference, Constraint: pgErr.ConstraintName, cause: err}
	case "42501":
		return &ConstraintError{Kind: outbound.ErrForbidden, cause: err}
	}
	return err
}

// ConstraintError carries the violated constraint; errors.Is(err, outbound.ErrConflict) works.
type ConstraintError struct {
	Kind       error
	Constraint string
	cause      error
}

func (e *ConstraintError) Error() string {
	return fmt.Sprintf("%v (%s): %v", e.Kind, e.Constraint, e.cause)
}
func (e *ConstraintError) Is(target error) bool { return target == e.Kind }
func (e *ConstraintError) Unwrap() error        { return e.cause }

// IsConstraint reports whether err was raised by the named constraint or index.
func IsConstraint(err error, name string) bool {
	var ce *ConstraintError
	return errors.As(err, &ce) && ce.Constraint == name
}
