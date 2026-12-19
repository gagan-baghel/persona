package repomirrors

import (
	"context"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

// This setting has its own row so older Managers can still replace "assistant".
const defaultPolicyKey = "assistant.repo_mirror_defaults"

func (c *Component) defaultPolicy(ctx context.Context) (repositorywire.RepoMirrorDefaultPolicy, error) {
	st := c.host.Store()
	if st == nil {
		return repositorywire.RepoMirrorDefaultPolicy{}, repoMirrorProblem{code: "store"}
	}
	var policy repositorywire.RepoMirrorDefaultPolicy
	ok, err := st.Setting(ctx, defaultPolicyKey, &policy)
	if err != nil {
		return repositorywire.RepoMirrorDefaultPolicy{}, repoMirrorProblem{code: "store"}
	}
	if !ok {
		return repositorywire.DefaultRepoMirrorPolicy(), nil
	}
	policy, err = policy.Normalized()
	if err != nil {
		return repositorywire.RepoMirrorDefaultPolicy{}, repoMirrorProblem{code: "store"}
	}
	return policy, nil
}

func (c *Component) getDefaultPolicy(w http.ResponseWriter, r *http.Request) {
	policy, err := c.defaultPolicy(r.Context())
	if err != nil {
		c.writeError(w, err)
		return
	}
	apierr.WriteJSON(w, map[string]any{"manager": c.host.ManagerIdentity(), "policy": policy})
}

func (c *Component) putDefaultPolicy(w http.ResponseWriter, r *http.Request) {
	var in repositorywire.RepoMirrorDefaultPolicy
	if !c.readConfigBody(w, r, &in) {
		return
	}
	policy, err := in.Normalized()
	if err != nil {
		c.writeError(w, repoMirrorProblem{code: "invalid"})
		return
	}
	st := c.host.Store()
	if st == nil || st.PutSetting(r.Context(), defaultPolicyKey, policy) != nil {
		c.writeError(w, repoMirrorProblem{code: "store"})
		return
	}
	apierr.WriteJSON(w, map[string]any{"manager": c.host.ManagerIdentity(), "policy": policy})
}

func (c *Component) enroll(ctx context.Context, st repoMirrorStore, machineID, repoID string) (*repositorywire.RepoMirrorRecord, error) {
	policy, err := c.defaultPolicy(ctx)
	if err != nil || policy.Mode == repositorywire.RepoMirrorOff {
		return nil, err
	}
	return st.CreateOnDemandRepoMirror(ctx, machineID, repoID, policy, c.clock())
}
