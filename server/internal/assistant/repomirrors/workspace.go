package repomirrors

import (
	"context"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

// PrepareWorkspace negotiates how to refresh mirrors. Older Nodes receive only
// hints for mirrors already ensured within their separate RPC budget.
func (c *Component) PrepareWorkspace(ctx context.Context, req taskworkspace.Request, inlineMirrorSupported bool, prepare func(context.Context, taskworkspace.Request) (taskworkspace.Record, error)) (taskworkspace.Record, error) {
	st, err := c.repoMirrorStore()
	if err != nil {
		return prepare(ctx, req)
	}
	machineID := req.Plan.Source.MachineID
	refreshing := make(map[repositorywire.RepositoryID]repositorywire.RepoMirrorRecord)
	for _, prep := range req.Plan.Source.Repositories.Repositories {
		if err := ctx.Err(); err != nil {
			return taskworkspace.Record{}, taskworkspace.FailureReason("operation_unknown", "prepare", req.OperationID, "", req.Plan.RootPath, err)
		}
		if prep.Local != nil || !repositorywire.ValidateMirrorRepoID(prep.RepoID) {
			continue
		}
		release := c.activity.begin(machineID, prep.RepoID, false)
		if release == nil {
			return taskworkspace.Record{}, taskworkspace.Failure("operation_busy", "prepare", req.OperationID, prep.RepoID, req.Plan.RootPath)
		}
		rec, err := st.RepoMirror(ctx, machineID, prep.RepoID)
		if err != nil {
			release()
			return taskworkspace.Record{}, taskworkspace.Failure("store_unavailable", "prepare", req.OperationID, prep.RepoID, req.Plan.RootPath)
		}
		// Link-only sources have no catalog revision in the frozen plan.
		if rec == nil && prep.SourceSnapshot.CatalogRevision > 0 {
			rec, err = c.enroll(ctx, st, machineID, prep.RepoID)
			if err != nil {
				c.host.Logf("repository mirror: enrolling for workspace: %v", err)
			}
		}
		if rec == nil || !rec.Enabled {
			release()
			continue
		}
		defer release()
		if rec.ManualOnly && !rec.AutoSync {
			if !inlineMirrorSupported {
				problem := taskworkspace.Failure("unsupported", "source", req.OperationID, prep.RepoID, "")
				problem.Reason = i18n.T(c.host.Lang(ctx), "repo-mirrors.workspace_manual_unsupported")
				return taskworkspace.Record{}, problem
			}
			req.MirrorCacheOnlyRepos = append(req.MirrorCacheOnlyRepos, prep.RepoID)
			continue
		}
		req.MirrorRepos = append(req.MirrorRepos, prep.RepoID)
		refreshing[rec.RepoID] = *rec
	}
	req.InlineMirrorRefresh = inlineMirrorSupported && len(req.MirrorRepos) > 0
	if !inlineMirrorSupported {
		req.MirrorRepos = c.ensureLegacyWorkspaceMirrors(ctx, st, req, refreshing)
	}
	result, err := prepare(ctx, req)
	if req.InlineMirrorRefresh && len(result.MirrorSyncResults) > 0 {
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		for _, info := range result.MirrorSyncResults {
			if rec, ok := refreshing[info.RepoID]; ok {
				var syncErr error
				if info.Error != "" {
					syncErr = errors.New(info.Error)
				}
				c.recordSync(saveCtx, st, rec, info, syncErr, false)
			}
		}
	}
	result.MirrorSyncResults = nil
	if result.Error != nil && result.Error.Code == taskworkspace.MirrorSyncRequired {
		result.Error.Reason = i18n.T(c.host.Lang(ctx), "repo-mirrors.workspace_sync_required")
	}
	return result, err
}

func (c *Component) ensureLegacyWorkspaceMirrors(ctx context.Context, st repoMirrorStore, req taskworkspace.Request, mirrors map[repositorywire.RepositoryID]repositorywire.RepoMirrorRecord) []string {
	var ready []string
	for _, prep := range req.Plan.Source.Repositories.Repositories {
		if ctx.Err() != nil {
			break
		}
		rec, ok := mirrors[repositorywire.RepositoryID(prep.RepoID)]
		if !ok {
			continue
		}
		src := prep.SourceSnapshot
		info, err := c.callAndRecordRepoMirrorEnsure(ctx, st, rec, src.Identity, src.CloneURL, req.MirrorTTLSeconds, false, false)
		if errors.Is(err, repoMirrorProblem{code: "unsupported"}) {
			return nil
		}
		if err == nil && info.Exists {
			ready = append(ready, prep.RepoID)
		}
	}
	return ready
}
