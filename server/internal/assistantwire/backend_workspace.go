package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
)

// BackendWorkspaceRPCTimeout is the Manager's budget for an ordinary task.workspace RPC.
const BackendWorkspaceRPCTimeout = nodeproto.TaskWorkspaceRPCSeconds * time.Second

// BackendWorkspacePrepareTimeout covers mirror refreshes and direct fallback
// across the whole flow, with time for planning, status writes and the reply.
func BackendWorkspacePrepareTimeout(repositories int) time.Duration {
	mirrorTimeout := time.Duration(repositories) * nodeproto.RepoMirrorEnsureSeconds * time.Second
	return mirrorTimeout + time.Duration(nodeproto.TaskWorkspacePrepareSeconds(repositories))*time.Second + time.Minute
}
