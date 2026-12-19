// Package managedworkspace freezes task workspace plans and coordinates their
// lifecycle between the Manager operation store and the Node's receipts.
//
//persona:layer application
package managedworkspace

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

type Host interface {
	platform.Base
	ManagerIdentity() string
	NamingSettings(context.Context) (rules workspacenaming.Rules, timezone string, ok bool)
	TaskTitle(context.Context, string) (string, error)
	TaskRepositories(ctx context.Context, id string, importLegacy bool) (repositorywire.TaskSet, error)
	RepositoryCatalog(context.Context) (repositorywire.Catalog, error)
	PrepareWithMirrors(context.Context, taskworkspace.Request, bool, func(context.Context, taskworkspace.Request) (taskworkspace.Record, error)) (taskworkspace.Record, error)
	TaskStartOnWay(string) bool
}

// Component is stateless between calls. Plans and operations live in the
// store, and the Node attests physical ownership and records Git progress.
type Component struct{ host Host }

func New(host Host) Component { return Component{host: host} }
