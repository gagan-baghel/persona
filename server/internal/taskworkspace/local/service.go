// Package local executes managed task workspaces and Git worktrees on this computer.
//
//persona:layer application
package local

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/localpath"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/taskworkspace/local/managedworkspace"
)

// State belongs to one node. Mirror fetches and workspace preparation must
// share the same admission queue even when invoked through different RPCs.
type State struct {
	mirrors                   mirrorManager
	remoteFetches             remoteFetchCoordinator
	buildCache                atomic.Bool
	worktreeCacheSweepRunning atomic.Bool
}

// Host supplies node policy, live observations and terminal operations.
type Host interface {
	RealPath(string) (string, error)
	VisiblePath(string) string
	OffLimits(string) error
	OffLimitsResolved(string) error
	GuardRepoPath(string, string) error
	GitIdentity(context.Context, string) (proto.RepositoryIdentity, error)
	ProcessBusy(context.Context, string) (bool, error)
	AgentRunningIn(string) (string, string, bool)
	WorkspaceTerminalIn(string) bool
	CheckoutOwner(string) string
	Refresh(context.Context) error
	RuntimeSessions() []proto.Session
	Sessions(context.Context) []proto.Session
	AgentCwd(context.Context, string, string) (string, bool)
	DesktopLauncher(string) bool
	StartFailed(error) bool
	LaunchStopped(context.Context, string, string, bool) bool
	StartSession(context.Context, json.RawMessage) (*proto.Session, any, error)
	GitCall(context.Context, string, json.RawMessage) (any, error)
	LocalStatus(context.Context, string) (proto.WorktreeStatus, error)
	RemoveWorktree(context.Context, string) (proto.WorktreeRemoved, error)
	WorktreeOpened(context.Context, host.Host, *host.Created)
	Unsupported(host.Host) error
	PaneID(string) string
}

type Service struct {
	state         *State
	home, dir     string
	logger        *log.Logger
	sessionScoped bool
	host          Host
}

func New(state *State, home, dir string, logger *log.Logger, sessionScoped bool, host Host) *Service {
	return &Service{state, home, dir, logger, sessionScoped, host}
}

func (s *State) EnableBuildCache(on bool) { s.buildCache.Store(on) }
func (s *State) BuildCacheEnabled() bool  { return s.buildCache.Load() }

// MirrorState provides a clock and fetch hook for integration tests.
func MirrorState(now func() time.Time, before func(context.Context, string) error) State {
	return State{mirrors: mirrorManager{now: now, beforeFetch: before}}
}

func (s *State) SetMirrorFetchTimeout(timeout time.Duration) { s.mirrors.fetchTimeout = timeout }

func (n *Service) logf(format string, args ...any) {
	if n.logger != nil {
		n.logger.Printf(format, args...)
	}
}

func (n *Service) agentRunsIn(dir string) bool { _, _, ok := n.host.AgentRunningIn(dir); return ok }
func realPath(p string) string                 { return localpath.ResolveExisting(p, filepath.EvalSymlinks) }
func writeFileAtomic(path string, data []byte) error {
	return localpath.WriteAtomic(path, bytes.NewReader(data))
}

func branchCheckedOutAt(ctx context.Context, dir, branch string) (string, error) {
	return managedworkspace.BranchCheckedOutAt(ctx, dir, branch, Git)
}

type refusalData struct {
	Delivered string  `json:"delivered"`
	Branch    *string `json:"branch,omitempty"`
	Want      string  `json:"want,omitempty"`
	Removed   bool    `json:"removed,omitempty"`
	Error     string  `json:"error,omitempty"`
}

func worktreeRefusal(code, message string, data refusalData) error {
	data.Delivered = "none"
	b, _ := json.Marshal(data)
	return &rpc.Error{Code: code, Message: message, Data: b}
}
