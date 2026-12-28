package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Reza-Namvaran/EventHub/auth-service/internal/application/ports/outbound"
	"github.com/Reza-Namvaran/EventHub/auth-service/internal/domain/entities"
)

type UserProfileRepository struct{ pool *pgxpool.Pool }

func NewUserProfileRepository(pool *pgxpool.Pool) *UserProfileRepository {
	return &UserProfileRepository{pool: pool}
}

var _ outbound.UserProfileRepository = (*UserProfileRepository)(nil)

const userColumns = `id, idp_subject, email, email_verified_at, display_name, given_name, family_name,
	locale, time_zone, status, mfa_enrolled, data_key_id, last_login_at, created_at, updated_at, version`

func scanUser(row pgx.Row) (entities.UserProfile, error) {
	var u entities.UserProfile
	err := row.Scan(&u.ID, &u.IdpSubject, &u.Email, &u.EmailVerifiedAt, &u.DisplayName, &u.GivenName, &u.FamilyName,
		&u.Locale, &u.TimeZone, &u.Status, &u.MFAEnrolled, &u.DataKeyID, &u.LastLoginAt, &u.CreatedAt, &u.UpdatedAt, &u.Version)
	return u, Translate(err)
}

// The ON CONFLICT target is the Keycloak subject: a repeated login updates
// last_login_at instead of failing, so the call is idempotent.
const upsertUserSQL = `
INSERT INTO identity.users (idp_subject, email, display_name, locale, time_zone, data_key_id, last_login_at)
VALUES ($1, $2, $3, $4, $5, $6, now())
ON CONFLICT (idp_subject) DO UPDATE
   SET last_login_at = now()
RETURNING ` + userColumns + `, (xmax = 0) AS inserted` // xmax = 0 only on a fresh insert

func (r *UserProfileRepository) UpsertFromIdP(ctx context.Context, u entities.NewUserProfile) (entities.UserProfile, error) {
	var out entities.UserProfile
	err := WithTx(ctx, r.pool, SystemScope, func(tx pgx.Tx) error {
		var inserted bool
		err := tx.QueryRow(ctx, upsertUserSQL, u.IdpSubject, u.Email, u.DisplayName, u.Locale, u.TimeZone, u.DataKeyID).Scan(
			&out.ID, &out.IdpSubject, &out.Email, &out.EmailVerifiedAt, &out.DisplayName, &out.GivenName, &out.FamilyName,
			&out.Locale, &out.TimeZone, &out.Status, &out.MFAEnrolled, &out.DataKeyID, &out.LastLoginAt,
			&out.CreatedAt, &out.UpdatedAt, &out.Version, &inserted)
		if err != nil {
			return Translate(err)
		}
		if inserted {
			return Enqueue(ctx, tx, OutboxEvent{
				AggregateType: "user", AggregateID: out.ID,
				EventType: "identity.user.registered.v1", Subject: "identity.user.registered",
				Payload: map[string]any{"user_id": out.ID, "display_name": out.DisplayName, "locale": out.Locale},
			})
		}
		return nil
	})
	return out, err
}

func (r *UserProfileRepository) GetByID(ctx context.Context, id uuid.UUID) (entities.UserProfile, error) {
	return scanUser(r.pool.QueryRow(ctx,
		`SELECT `+userColumns+` FROM identity.users WHERE id = $1 AND deleted_at IS NULL`, id))
}

func (r *UserProfileRepository) GetByIdpSubject(ctx context.Context, sub string) (entities.UserProfile, error) {
	return scanUser(r.pool.QueryRow(ctx,
		`SELECT `+userColumns+` FROM identity.users WHERE idp_subject = $1 AND deleted_at IS NULL`, sub))
}

// Verifying the email also activates a pending account (CHECK requires both together).
func (r *UserProfileRepository) MarkEmailVerified(ctx context.Context, id uuid.UUID, at time.Time) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE identity.users
		   SET email_verified_at = $2,
		       status = CASE WHEN status = 'pending_verification' THEN 'active'::identity.user_status ELSE status END
		 WHERE id = $1 AND deleted_at IS NULL`, id, at)
	if err != nil {
		return Translate(err)
	}
	if tag.RowsAffected() == 0 {
		return outbound.ErrNotFound
	}
	return nil
}

// Optimistic locking: the update only applies if nobody changed the row since
// the client read it. The trigger bumps version.
func (r *UserProfileRepository) UpdateProfile(ctx context.Context, id uuid.UUID, expectedVersion int, p entities.ProfileUpdate) (entities.UserProfile, error) {
	u, err := scanUser(r.pool.QueryRow(ctx, `
		UPDATE identity.users
		   SET display_name = $3, given_name = $4, family_name = $5, locale = $6, time_zone = $7
		 WHERE id = $1 AND version = $2 AND deleted_at IS NULL
		RETURNING `+userColumns, id, expectedVersion, p.DisplayName, p.GivenName, p.FamilyName, p.Locale, p.TimeZone))
	if err == outbound.ErrNotFound {
		if _, getErr := r.GetByID(ctx, id); getErr == nil {
			return entities.UserProfile{}, outbound.ErrStaleVersion
		}
	}
	return u, err
}

func (r *UserProfileRepository) GrantPlatformRole(ctx context.Context, userID uuid.UUID, role entities.PlatformRole, grantedBy uuid.UUID, reason string, expiresAt *time.Time) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO identity.user_platform_roles (user_id, role, granted_by, reason, expires_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (user_id, role) DO UPDATE
		   SET granted_by = EXCLUDED.granted_by, reason = EXCLUDED.reason,
		       expires_at = EXCLUDED.expires_at, granted_at = now()`,
		userID, role, grantedBy, reason, expiresAt)
	return Translate(err)
}

// Expired grants are ignored at read time, so revocation needs no cron job.
func (r *UserProfileRepository) PlatformRoles(ctx context.Context, userID uuid.UUID) ([]entities.PlatformRole, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT role FROM identity.user_platform_roles
		 WHERE user_id = $1 AND (expires_at IS NULL OR expires_at > now())
		 ORDER BY role`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[entities.PlatformRole])
}

func (r *UserProfileRepository) RecordConsent(ctx context.Context, userID uuid.UUID, purpose, policyVersion string, granted bool) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO identity.user_consents (user_id, purpose, policy_version, granted)
		VALUES ($1, $2, $3, $4)`, userID, purpose, policyVersion, granted)
	return Translate(err)
}
