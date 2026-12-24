package entities

import "github.com/Reza-namvaran/EventHub/auth-service/internal/domain/valueobjects"

type User struct {
	ID            string
	Email         valueobjects.Email
	Name          string
	EmailVerified bool
	Roles         []valueobjects.Role
}

func (u User) HasRole(role valueobjects.Role) bool {
	for _, r := range u.Roles {
		if r == role {
			return true
		}
	}
	return false
}
