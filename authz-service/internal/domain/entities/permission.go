package entities

// Permission represents an allowed action on a specific resource
type Permission struct {
	Resource string
	Action   string
}
