package assistant

import (
	"context"
	"path"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/cardpolicy"
)

func standingDirectoryContains(scope, cwd string) bool {
	return scope == cwd || strings.HasPrefix(cwd, scope+"/")
}

// standingScopeMatches uses the node's local Git metadata, never a card's repository name or path basename.
// Repository subdirectory grants retain that relative boundary in another linked worktree. Independent clones require separate grants.
func (s *Service) standingScopeMatches(ctx context.Context, machine, directory, cwd string) (bool, error) {
	if !validStandingDirectory(directory) || !path.IsAbs(cwd) || strings.Contains(cwd, "\\") {
		return false, nil
	}
	if !strings.Contains(cwd, "/../") && !strings.HasSuffix(cwd, "/..") {
		cwd = path.Clean(cwd)
		if cwd == directory {
			return true, nil
		}
	}
	grant, ok1 := readStandingIdentity(ctx, s, machine, directory)
	task, ok2 := readStandingIdentity(ctx, s, machine, cwd)
	return ok1 && ok2 && cardpolicy.ScopeMatchesIdentity(grant, task), nil
}
