package entities

// Role represents a user role with a set of permissions
type Role struct {
    ID          string
    Name        string
    Description string
    Permissions []Permission
}