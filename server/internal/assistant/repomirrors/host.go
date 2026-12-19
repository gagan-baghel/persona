package repomirrors

import (
	"context"
	"net/http"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

// Host is the platform and the repository catalog that mirrors are bound to.
type Host interface {
	platform.Base
	ManagerIdentity() string
	MirrorSource(context.Context, string) (repositorywire.Identity, string, error)
	WriteRepositoryError(http.ResponseWriter, error)
}
