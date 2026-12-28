package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Reza-namvaran/EventHub/authz-service/internal/application/ports/outbound"
	"github.com/Reza-namvaran/EventHub/authz-service/internal/domain/entities"
)

type OrganizationRepository struct{ pool *pgxpool.Pool }

func NewOrganizationRepository(pool *pgxpool.Pool) *OrganizationRepository {
	return &OrganizationRepository{pool: pool}
}

var _ outbound.OrganizationRepository = (*OrganizationRepository)(nil)

const orgColumns = `o.id, o.slug, o.kind, o.name, o.description, o.default_currency, o.default_time_zone,
	o.status, o.owner_user_id, o.verified_at, o.created_at, o.version`

func scanOrg(row pgx.Row) (entities.Organization, error) {
	var o entities.Organization
	err := row.Scan(&o.ID, &o.Slug, &o.Kind, &o.Name, &o.Description, &o.DefaultCurrency, &o.DefaultTimeZone,
		&o.Status, &o.OwnerUserID, &o.VerifiedAt, &o.CreatedAt, &o.Version)
	return o, Translate(err)
}

const (
	insertOrgSQL = `
INSERT INTO org.organizations AS o (slug, kind, name, description, default_currency, default_time_zone, owner_user_id)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING ` + orgColumns

	insertMemberSQL = `
INSERT INTO org.organization_members (organization_id, user_id, invited_by)
VALUES ($1, $2, $3)
ON CONFLICT (organization_id, user_id) DO UPDATE
   SET status = 'active', removed_at = NULL`

	// System roles have organization_id NULL; custom roles belong to the org.
	grantRoleByKeySQL = `
INSERT INTO org.member_roles (organization_id, user_id, role_id, granted_by)
SELECT $1, $2, r.id, $4
  FROM org.roles r
 WHERE r.key = $3 AND (r.organization_id IS NULL OR r.organization_id = $1)
ON CONFLICT DO NOTHING`
)

func (r *OrganizationRepository) Create(ctx context.Context, n entities.NewOrganization) (entities.Organization, error) {
	var o entities.Organization
	err := WithTx(ctx, r.pool, Scope{UserID: n.OwnerUserID}, func(tx pgx.Tx) error {
		var err error
		if o, err = scanOrg(tx.QueryRow(ctx, insertOrgSQL, n.Slug, n.Kind, n.Name, n.Description,
			n.DefaultCurrency, n.DefaultTimeZone, n.OwnerUserID)); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, insertMemberSQL, o.ID, n.OwnerUserID, nil); err != nil {
			return Translate(err)
		}
		if _, err = tx.Exec(ctx, grantRoleByKeySQL, o.ID, n.OwnerUserID, "owner", n.OwnerUserID); err != nil {
			return Translate(err)
		}
		return Enqueue(ctx, tx, OutboxEvent{
			AggregateType: "organization", AggregateID: o.ID,
			EventType: "org.organization.created.v1", Subject: "org.organization.created",
			Payload: map[string]any{"organization_id": o.ID, "slug": o.Slug, "name": o.Name, "owner_user_id": o.OwnerUserID},
		})
	})
	return o, err
}

func (r *OrganizationRepository) GetBySlug(ctx context.Context, slug string) (entities.Organization, error) {
	return scanOrg(r.pool.QueryRow(ctx,
		`SELECT `+orgColumns+` FROM org.organizations o WHERE o.slug = $1 AND o.deleted_at IS NULL`, slug))
}

// One query, no N+1: roles are aggregated per organisation.
const listForUserSQL = `
SELECT ` + orgColumns + `,
       coalesce(array_agg(r.key ORDER BY r.key) FILTER (WHERE r.key IS NOT NULL), '{}') AS roles
  FROM org.organization_members m
  JOIN org.organizations o   ON o.id = m.organization_id AND o.deleted_at IS NULL
  LEFT JOIN org.member_roles mr ON mr.organization_id = m.organization_id AND mr.user_id = m.user_id
  LEFT JOIN org.roles r      ON r.id = mr.role_id
 WHERE m.user_id = $1 AND m.status = 'active'
 GROUP BY o.id
 ORDER BY o.name`

func (r *OrganizationRepository) ListForUser(ctx context.Context, userID uuid.UUID) ([]entities.Membership, error) {
	rows, err := r.pool.Query(ctx, listForUserSQL, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (entities.Membership, error) {
		var m entities.Membership
		o := &m.Organization
		err := row.Scan(&o.ID, &o.Slug, &o.Kind, &o.Name, &o.Description, &o.DefaultCurrency, &o.DefaultTimeZone,
			&o.Status, &o.OwnerUserID, &o.VerifiedAt, &o.CreatedAt, &o.Version, &m.Roles)
		return m, err
	})
}

// Keyset pagination on user_id (UUIDv7 is time-ordered), stable under inserts.
const listMembersSQL = `
SELECT m.user_id, m.status, m.joined_at,
       coalesce(array_agg(r.key ORDER BY r.key) FILTER (WHERE r.key IS NOT NULL), '{}')
  FROM org.organization_members m
  LEFT JOIN org.member_roles mr ON mr.organization_id = m.organization_id AND mr.user_id = m.user_id
  LEFT JOIN org.roles r ON r.id = mr.role_id
 WHERE m.organization_id = $1 AND m.status <> 'removed'
   AND ($2::uuid IS NULL OR m.user_id > $2)
 GROUP BY m.organization_id, m.user_id
 ORDER BY m.user_id
 LIMIT $3`

func (r *OrganizationRepository) ListMembers(ctx context.Context, orgID uuid.UUID, limit int, after *uuid.UUID) ([]entities.Member, error) {
	rows, err := r.pool.Query(ctx, listMembersSQL, orgID, after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (entities.Member, error) {
		var m entities.Member
		err := row.Scan(&m.UserID, &m.Status, &m.JoinedAt, &m.Roles)
		return m, err
	})
}

func (r *OrganizationRepository) AddMember(ctx context.Context, orgID, userID, invitedBy uuid.UUID, roleKey string) error {
	return WithTx(ctx, r.pool, Scope{OrgID: orgID, UserID: invitedBy}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, insertMemberSQL, orgID, userID, invitedBy); err != nil {
			return Translate(err)
		}
		tag, err := tx.Exec(ctx, grantRoleByKeySQL, orgID, userID, roleKey, invitedBy)
		if err != nil {
			return Translate(err)
		}
		if tag.RowsAffected() == 0 {
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM org.roles WHERE key = $1 AND (organization_id IS NULL OR organization_id = $2))`, roleKey, orgID).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return outbound.ErrInvalidReference
			}
		}
		return Enqueue(ctx, tx, OutboxEvent{
			AggregateType: "organization", AggregateID: orgID,
			EventType: "org.member.added.v1", Subject: "org.member.added",
			Payload: map[string]any{"organization_id": orgID, "user_id": userID, "role": roleKey},
		})
	})
}

// Removal keeps the membership row for history but drops every role grant,
// so cached permissions are invalidated by the outbox event.
func (r *OrganizationRepository) RemoveMember(ctx context.Context, orgID, userID, removedBy uuid.UUID) error {
	return WithTx(ctx, r.pool, Scope{OrgID: orgID, UserID: removedBy}, func(tx pgx.Tx) error {
		var isOwner bool
		if err := tx.QueryRow(ctx, `SELECT owner_user_id = $2 FROM org.organizations WHERE id = $1`, orgID, userID).Scan(&isOwner); err != nil {
			return Translate(err)
		}
		if isOwner {
			return outbound.ErrInvariant // transfer ownership first
		}
		tag, err := tx.Exec(ctx, `
			UPDATE org.organization_members SET status = 'removed', removed_at = now()
			 WHERE organization_id = $1 AND user_id = $2 AND status <> 'removed'`, orgID, userID)
		if err != nil {
			return Translate(err)
		}
		if tag.RowsAffected() == 0 {
			return outbound.ErrNotFound
		}
		if _, err := tx.Exec(ctx, `DELETE FROM org.member_roles WHERE organization_id = $1 AND user_id = $2`, orgID, userID); err != nil {
			return err
		}
		return Enqueue(ctx, tx, OutboxEvent{
			AggregateType: "organization", AggregateID: orgID,
			EventType: "org.member.removed.v1", Subject: "org.member.removed",
			Payload: map[string]any{"organization_id": orgID, "user_id": userID},
		})
	})
}

const effectivePermissionsSQL = `
SELECT DISTINCT rp.permission_key
  FROM org.organization_members m
  JOIN org.organizations o     ON o.id = m.organization_id AND o.status = 'active' AND o.deleted_at IS NULL
  JOIN org.member_roles mr     ON mr.organization_id = m.organization_id AND mr.user_id = m.user_id
  JOIN org.role_permissions rp ON rp.role_id = mr.role_id
 WHERE m.organization_id = $1 AND m.user_id = $2 AND m.status = 'active'
 ORDER BY 1`

func (r *OrganizationRepository) EffectivePermissions(ctx context.Context, orgID, userID uuid.UUID) ([]string, error) {
	rows, err := r.pool.Query(ctx, effectivePermissionsSQL, orgID, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (r *OrganizationRepository) HasPermission(ctx context.Context, orgID, userID uuid.UUID, permission string) (bool, error) {
	var ok bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
		  SELECT 1
		    FROM org.organization_members m
		    JOIN org.organizations o     ON o.id = m.organization_id AND o.status = 'active' AND o.deleted_at IS NULL
		    JOIN org.member_roles mr     ON mr.organization_id = m.organization_id AND mr.user_id = m.user_id
		    JOIN org.role_permissions rp ON rp.role_id = mr.role_id
		   WHERE m.organization_id = $1 AND m.user_id = $2 AND m.status = 'active'
		     AND rp.permission_key = $3)`, orgID, userID, permission).Scan(&ok)
	return ok, err
}

func (r *OrganizationRepository) CreateInvitation(ctx context.Context, orgID uuid.UUID, email, roleKey string, invitedBy uuid.UUID, tokenHash []byte, ttl time.Duration) (entities.Invitation, error) {
	var inv entities.Invitation
	err := WithTx(ctx, r.pool, Scope{OrgID: orgID, UserID: invitedBy}, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO org.invitations (organization_id, email, role_id, token_hash, invited_by, expires_at)
			SELECT $1, $2, r.id, $4, $5, now() + make_interval(secs => $6)
			  FROM org.roles r
			 WHERE r.key = $3 AND (r.organization_id IS NULL OR r.organization_id = $1)
			RETURNING id, organization_id, email, role_id, expires_at`,
			orgID, email, roleKey, tokenHash, invitedBy, ttl.Seconds()).
			Scan(&inv.ID, &inv.OrganizationID, &inv.Email, &inv.RoleID, &inv.ExpiresAt)
		if err != nil {
			if err == pgx.ErrNoRows {
				return outbound.ErrInvalidReference // unknown role key
			}
			return Translate(err)
		}
		// The raw token goes only into the email; the event carries no secret.
		return Enqueue(ctx, tx, OutboxEvent{
			AggregateType: "invitation", AggregateID: inv.ID,
			EventType: "org.invitation.created.v1", Subject: "org.invitation.created",
			Payload: map[string]any{"invitation_id": inv.ID, "organization_id": orgID, "role": roleKey},
		})
	})
	return inv, err
}

// AcceptInvitation claims the invitation atomically: the guarded UPDATE means
// a token can be used once, and an expired token is rejected in SQL.
func (r *OrganizationRepository) AcceptInvitation(ctx context.Context, tokenHash []byte, userID uuid.UUID) (uuid.UUID, error) {
	var orgID, roleID uuid.UUID
	err := WithTx(ctx, r.pool, Scope{UserID: userID}, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			UPDATE org.invitations
			   SET status = 'accepted', accepted_by = $2, accepted_at = now()
			 WHERE token_hash = $1 AND status = 'pending' AND expires_at > now()
			RETURNING organization_id, role_id`, tokenHash, userID).Scan(&orgID, &roleID)
		if err != nil {
			return Translate(err)
		}
		if _, err := tx.Exec(ctx, insertMemberSQL, orgID, userID, nil); err != nil {
			return Translate(err)
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO org.member_roles (organization_id, user_id, role_id, granted_by)
			VALUES ($1, $2, $3, $2) ON CONFLICT DO NOTHING`, orgID, userID, roleID)
		return Translate(err)
	})
	return orgID, err
}
