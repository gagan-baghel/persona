package platformtest

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
)

// ReposDown is a fake for OverrideRepos whose reads of a task's repository links fail while Down is on, as a database
// gone for a moment, all but the first Spare of them (an outage that begins in the middle of a check); Store, the
// database, answers them otherwise.
type ReposDown struct {
	Store *repositorystore.Store
	Down  atomic.Bool
	Spare atomic.Int32
}

// TodoRepositories is Store's, or an error while Down is on and no Spare read is left.
func (d *ReposDown) TodoRepositories(ctx context.Context, id string) (repository.TaskSet, error) {
	if d.Down.Load() && d.Spare.Add(-1) < 0 {
		return repository.TaskSet{}, errors.New("task repositories unreadable")
	}
	return d.Store.TodoRepositories(ctx, id)
}
