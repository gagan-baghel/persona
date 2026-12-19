package assistant

import (
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/update"
)

// deployReceipt identifies the PR's commit in the running build and how the manifest named it.
type deployReceipt struct {
	sha    string
	byHead bool
}

func (s *Service) deployedListFor(hub string) *update.DeploymentHistory {
	paths := s.deploy.listPaths
	if paths == nil {
		paths = update.DeployedCommitPaths(identity.HomeDir())
	}
	return s.deploy.files.For(hub, paths)
}
