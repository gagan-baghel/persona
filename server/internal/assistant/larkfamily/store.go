package larkfamily

import "context"

// SessionStore is the assistant_always subset the two-scope decision needs.
type SessionStore interface {
	AlwaysAllowed(ctx context.Context, session string, keys []string) (bool, error)
	AllowAlways(ctx context.Context, session, tool string, keys []string) error
}

// FamilyStore is the global assistant_command_families subset.
type FamilyStore interface {
	CommandFamiliesAllowed(ctx context.Context, families []string) (bool, error)
	AllowCommandFamilies(ctx context.Context, tool string, families []string) error
}

// FamilyStoreOf returns the optional command-family capability. Stores without it, including nil, yield no family scope.
// Store errors pass through; programmer defects belong to the caller's request boundary.
func FamilyStoreOf(store any) FamilyStore {
	fs, _ := store.(FamilyStore)
	return fs
}
