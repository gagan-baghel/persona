package anchorwire

import (
	"context"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// Space is one registered space's effective profile and privacy policy. RawProjects preserves the registry config for
// fail-closed cross-space checks even when effective-project parsing rejected the profile.
type Space struct {
	Slug         string
	Title        string
	Projects     []string
	RawProjects  []string
	ContextMode  string
	Archived     bool
	Builtin      bool
	DenyMainRead bool
}

// DeriveOptions are the space facts the root package resolves without exposing Service types to the derivation.
type DeriveOptions struct {
	SpaceSlug string
	Title     string
	Projects  []string
	// Caller carries relation visibility for this turn. Its SpaceDenyMainRead callback must fail closed for unknown
	// spaces, as the assistant root's track policy does.
	Caller kbwire.RelationCaller
	// TodoSpace resolves a memory record's TodoID to its space. known=false means missing, ambiguous or unknown;
	// space=="" is the unscoped/main case.
	TodoSpace func(ctx context.Context, todoID string) (space string, known bool)
	// DeniedElsewhere reports whether another space that denies main-read binds this project. A nil function fails
	// closed.
	DeniedElsewhere func(ctx context.Context, project string) bool
	// CurrentDenyMainRead keeps unscoped/main todos out of a denying space.
	CurrentDenyMainRead bool
}

// ContextRequest is one turn's resolved space identity and catalog. Store, Engines and Knowledge are opaque here so
// this contract package imports no KB implementation; the application package asserts their local interfaces.
type ContextRequest struct {
	Slug         string
	ContextSpace string
	Spaces       []Space
	Store        any
	Engines      any
	Knowledge    any
	TodoSpace    func(ctx context.Context, todoID string) (space string, known bool)
	Logf         func(format string, args ...any)
}
