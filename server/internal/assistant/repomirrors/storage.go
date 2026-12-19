package repomirrors

import (
	"context"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

type storageMirrorExpectation struct {
	target    repositorywire.StorageTarget
	updatedAt time.Time
}

// StorageInventory joins on-disk evidence to a bounded slice of the mirror
// ledger. An offline cache's last recorded size is never live disk usage.
func (c *Component) StorageInventory(ctx context.Context, report *proto.MachineGitStorageReport) {
	st, ok := c.host.Store().(interface {
		ListStorageRepoMirrors(context.Context, string, int) ([]repositorywire.RepoMirrorRecord, error)
	})
	if !ok {
		markMirrorInventoryUnavailable(report, "store_unavailable")
		return
	}
	rows, err := st.ListStorageRepoMirrors(ctx, report.MachineID.String(), proto.StorageInventoryLimit+1)
	if err != nil {
		markMirrorInventoryUnavailable(report, "store_unavailable")
		return
	}
	byRepo := make(map[repositorywire.RepositoryID]int, len(report.RepoMirrors))
	for i := range report.RepoMirrors {
		byRepo[report.RepoMirrors[i].RepoID] = i
	}
	for _, row := range rows {
		if i, exists := byRepo[row.RepoID]; exists {
			report.RepoMirrors[i].MirrorConfig = new(row)
			continue
		}
		if len(report.RepoMirrors) >= proto.StorageInventoryLimit {
			report.Partial = true
			continue
		}
		item := repositorywire.StorageResource{
			StorageTarget: repositorywire.StorageTarget{
				Kind: repositorywire.StorageRepoMirror, RepoID: row.RepoID,
				ResourceID: repositorywire.StorageResourceID(taskworkspace.Hash([]string{string(repositorywire.StorageRepoMirror), string(row.RepoID)})),
			},
			MirrorConfig: new(row), SkipReason: "not_on_disk",
		}
		if report.Unavailable != "" {
			item.SkipReason = report.Unavailable
		} else if report.Partial {
			item.SkipReason = "scan_budget"
		} else {
			item.MirrorPresence = repositorywire.StorageAbsent
		}
		report.RepoMirrors = append(report.RepoMirrors, item)
	}
	if len(rows) > proto.StorageInventoryLimit {
		markMirrorInventoryUnavailable(report, "scan_budget")
	}
}

func markMirrorInventoryUnavailable(report *proto.MachineGitStorageReport, reason string) {
	report.Partial = true
	for i := range report.RepoMirrors {
		item := &report.RepoMirrors[i]
		if item.SkipReason == "" && item.MirrorConfig == nil {
			item.SkipReason = reason
		}
	}
}

// RemoveStorageMirror uses the same exclusive removal path as Repositories.
// A new RPC method prevents a previous Node from ignoring the expected identity.
func (c *Component) RemoveStorageMirror(ctx context.Context, machine string, target repositorywire.StorageTarget,
	outcome repositorywire.RepoMirrorRemovalOutcome, updatedAt time.Time) repositorywire.StorageRemoval {
	item := repositorywire.StorageRemoval{ResourceID: target.ResourceID, Kind: target.Kind}
	if outcome != repositorywire.RepoMirrorCacheDeleted && outcome != repositorywire.RepoMirrorDisabled {
		item.SkipReason = "invalid_input"
		return item
	}
	res, err := c.remove(ctx, machine, string(target.RepoID), outcome, storageMirrorExpectation{target, updatedAt})
	item.Removed, item.FreedBytes, item.SkipReason = res.Removed, res.MeasuredFreedBytes, res.SkipReason
	var problem repoMirrorProblem
	if errors.As(err, &problem) {
		item.SkipReason = problem.code
	} else if err != nil {
		item.SkipReason = "operation_unknown"
	}
	if res.Removed && err == nil {
		item.MirrorAction = outcome
	}
	return item
}
