package node

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/proto"
	repository "github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	localws "github.com/nwverse/persona/server/internal/taskworkspace/local"
)

func init() {
	nodeRPC(repository.MethodReclaimSharedStore, localRPC((*localws.Service).ReclaimSharedStorage))
	nodeRPC(taskworkspace.LocalSourceMethod, localRPC((*localws.Service).WorkspaceLocalSource))
	nodeRPC(proto.MethodMachineGitStorage, localRPC((*localws.Service).MachineGitStorage))
	nodeRPC("worktree.reclaim", (*Node).WorktreeReclaimRPC)
	nodeRPC("workspace.naming.resolve", localRPC((*localws.Service).ResolveWorkspaceNaming))
	nodeRPC(proto.MethodWorktreeReadTracked, localRPC((*localws.Service).WorktreeReadTracked))
	nodeRPC(repository.MethodRepoMirrorEnsure, localRPC((*localws.Service).RepoMirrorEnsureRPC))
	nodeRPC(repository.MethodRepoMirrorStatus, localRPC((*localws.Service).RepoMirrorStatusRPC))
	nodeRPC(repository.MethodRepoMirrorRemove, localRPC((*localws.Service).RepoMirrorRemoveRPC))
	nodeRPC(repository.MethodRepoMirrorRemoveConfirmed, localRPC((*localws.Service).RepoMirrorRemoveConfirmedRPC))
}

func localRPC[P, R any](call func(*localws.Service, context.Context, P) (R, error)) func(*Node, context.Context, P) (R, error) {
	return func(n *Node, ctx context.Context, p P) (R, error) { return call(n.localWorkspace(), ctx, p) }
}

var processCwdsIn = localws.ProcessCwdInside

// worktreeReclaimParams is worktree.reclaim's request: the worktree's folder and the branch it must be on.
type worktreeReclaimParams struct {
	Path   string `json:"path"`
	Branch string `json:"branch"`
}

func (n *Node) WorktreeReclaimRPC(ctx context.Context, p worktreeReclaimParams) (proto.WorktreeReclaimed, error) {
	return n.localWorkspace().WorktreeReclaim(ctx, p.Path, p.Branch)
}

func (n *Node) localWorkspace() *localws.Service {
	return localws.New(&n.workspaceState, n.home, n.dir, n.logger, n.sessionScope != nil, localWorkspaceHost{n})
}

type localWorkspaceHost struct{ n *Node }

func (h localWorkspaceHost) RealPath(path string) (string, error) { return h.n.realPath(path) }
func (h localWorkspaceHost) VisiblePath(path string) string       { return h.n.visiblePath(path) }
func (h localWorkspaceHost) OffLimits(path string) error          { return h.n.offLimits(path) }
func (h localWorkspaceHost) OffLimitsResolved(path string) error  { return h.n.offLimitsResolved(path) }
func (h localWorkspaceHost) GuardRepoPath(root, path string) error {
	return h.n.guardRepoPath(root, path)
}

func (h localWorkspaceHost) GitIdentity(ctx context.Context, path string) (proto.RepositoryIdentity, error) {
	return h.n.gitIdentity(ctx, path)
}

func (h localWorkspaceHost) ProcessBusy(ctx context.Context, path string) (bool, error) {
	return processCwdsIn(ctx, path)
}

func (h localWorkspaceHost) AgentRunningIn(path string) (string, string, bool) {
	return h.n.agentRunningIn(path)
}

func (h localWorkspaceHost) WorkspaceTerminalIn(path string) bool {
	return h.n.workspaceTerminalIn(path)
}

func (h localWorkspaceHost) CheckoutOwner(path string) string { return h.n.checkoutOwner(path) }
func (h localWorkspaceHost) Refresh(ctx context.Context) error {
	return h.n.refreshHostInventory(ctx, true)
}

func (h localWorkspaceHost) RuntimeSessions() []proto.Session {
	return h.n.runtimes.appendSessions(nil)
}

func (h localWorkspaceHost) Sessions(ctx context.Context) []proto.Session {
	return h.n.sessionList(ctx, true)
}

func (h localWorkspaceHost) AgentCwd(ctx context.Context, id, pane string) (string, bool) {
	a, live := h.n.agent(id)
	if !live || a.PaneID != pane {
		return "", false
	}
	return h.n.backendAgentCwd(ctx, a, true), true
}

func (localWorkspaceHost) DesktopLauncher(launcher string) bool {
	return isDesktopLauncher(launcher) || isCodexAppLauncher(launcher)
}

func (localWorkspaceHost) StartFailed(err error) bool { return startFailedForSure(err) }
func (h localWorkspaceHost) LaunchStopped(ctx context.Context, root, id string, confirmed bool) bool {
	return h.n.workspaceLaunchStopped(ctx, root, id, confirmed)
}

func (h localWorkspaceHost) GitCall(ctx context.Context, verb string, params json.RawMessage) (any, error) {
	return h.n.handleMethod(ctx, "git."+verb, params)
}

// Keep the complete session.start reply for the caller. Receipt checks need only the session.
func (h localWorkspaceHost) StartSession(ctx context.Context, params json.RawMessage) (*proto.Session, any, error) {
	out, err := h.n.handleMethod(ctx, "session.start", params)
	reply, _ := out.(map[string]any)
	session, _ := reply["session"].(*proto.Session)
	return session, out, err
}

func (h localWorkspaceHost) LocalStatus(ctx context.Context, path string) (proto.WorktreeStatus, error) {
	return h.n.worktreeStatusOn(ctx, "", path, nil, false)
}

func (h localWorkspaceHost) RemoveWorktree(ctx context.Context, path string) (proto.WorktreeRemoved, error) {
	return h.n.worktreeRemove(ctx, "", path, false, false)
}

func (h localWorkspaceHost) WorktreeOpened(ctx context.Context, engine host.Host, c *host.Created) {
	h.n.markWorktreeShell(ctx, engine, c)
	_ = h.n.refreshHosts(ctx, engine)
}

func (localWorkspaceHost) Unsupported(h host.Host) error { return unsupported(h) }
func (localWorkspaceHost) PaneID(pane string) string     { return panePrefix + pane }

func within(path, dir string) bool { return localws.Within(path, dir) }
