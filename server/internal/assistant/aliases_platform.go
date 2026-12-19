package assistant

import "github.com/nwverse/persona/server/internal/assistant/platform"

// The types that moved down to package platform keep their names here, so the root package's code and the packages
// that name assistant.Store read as before. This file only shrinks: a name leaves when nothing uses it any more, and
// a type that moves down later is named where it is used, not added here (docs/server/architecture.md "The assistant
// root package").
type (
	Store = platform.Store
)
