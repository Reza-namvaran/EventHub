package valueobjects

import "errors"

var ErrInvalidRole = errors.New("invalid role")

type Role string

const (
	RoleAttendee      Role = "attendee"
	RoleOrganizer     Role = "organizer"
	RoleOrgAdmin      Role = "org_admin"
	RolePlatformAdmin Role = "platform_admin"
)

func NewRole(raw string) (Role, error) {
	r := Role(raw)
	switch r {
	case RoleAttendee, RoleOrganizer, RoleOrgAdmin, RolePlatformAdmin:
		return r, nil
	default:
		return "", ErrInvalidRole
	}
}

func (r Role) String() string {
	return string(r)
}
