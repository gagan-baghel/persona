package assistant

import (
	"context"
	"net/http"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/repomirrors"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

func (s *Service) repoMirrors() *repomirrors.Component {
	if c := s.repomirrorsComponent.Load(); c != nil {
		return c
	}
	s.repomirrorsComponent.CompareAndSwap(nil, repomirrors.New(repoMirrorsHost{s, s}))
	return s.repomirrorsComponent.Load()
}

type repoMirrorsHost struct {
	platform.Base
	s *Service
}

func (h repoMirrorsHost) ManagerIdentity() string { return h.s.managerIdentity() }

func (h repoMirrorsHost) MirrorSource(ctx context.Context, id string) (repositorywire.Identity, string, error) {
	binding, err := h.s.repositoryByID(ctx, id)
	cloneURL := binding.CloneURL
	if cloneURL == "" {
		cloneURL = binding.Identity.CanonicalURL
	}
	return binding.Identity, cloneURL, err
}

func (repoMirrorsHost) WriteRepositoryError(w http.ResponseWriter, err error) {
	repositoryError(w, err)
}
