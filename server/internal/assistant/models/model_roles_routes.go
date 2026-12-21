package models

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/i18n"
)

var errRoleNotFound = i18n.Err("assistant-model_profiles.err_role_not_found")

type modelRoleInput struct {
	ModelTier
	Revision   *int64 `json:"revision"`
	PreviousID string `json:"previous_id,omitempty"`
	Inherit    bool   `json:"inherit,omitempty"`
	Default    *bool  `json:"default,omitempty"`
	// Field presence distinguishes "kept as it was" from a value an older client cannot send: the role editor
	// always sends these, while a client that predates them omits them and must not clear them.
	candidatePolicySent  bool
	delegationModeSent   bool
	readonlySent         bool
	pipelineKindSent     bool
	pipelineWorktreeSent bool
	pipelineContractSent bool
}

// UnmarshalJSON records which optional role-contract fields the body actually sent.
func (in *modelRoleInput) UnmarshalJSON(data []byte) error {
	type plain modelRoleInput
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*in = modelRoleInput(v)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	_, in.candidatePolicySent = fields["candidate_policy"]
	_, in.delegationModeSent = fields["delegation_mode"]
	_, in.readonlySent = fields["readonly"]
	_, in.pipelineKindSent = fields["pipeline_kind"]
	_, in.pipelineWorktreeSent = fields["pipeline_worktree"]
	_, in.pipelineContractSent = fields["pipeline_contract"]
	return nil
}

func (c *Component) modelRoleRoutes() {
	allowed := func(w http.ResponseWriter, r *http.Request) bool {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, i18n.Err("assistant-model_profiles.err_role"))
			return false
		}
		if !c.collaborationRolesEnabled(r.Context()) {
			apierr.Write(w, http.StatusConflict, i18n.Err("assistant-model_profiles.err_roles_disabled"))
			return false
		}
		return true
	}
	writeCatalog := func(w http.ResponseWriter, r *http.Request) {
		ctx := c.host.WithRequestDeviceMemo(r.Context())
		roles, err := c.modelRolesView(ctx)
		if err != nil {
			apierr.Write(w, modelProfileStatus(err), err)
			return
		}
		apierr.WriteJSON(w, roles)
	}
	edit := func(w http.ResponseWriter, r *http.Request) {
		if !allowed(w, r) {
			return
		}
		remove := r.Method == http.MethodDelete
		var input modelRoleInput
		if remove {
			revision, err := modelProfileDeleteRevision(r)
			if err != nil {
				apierr.Write(w, http.StatusBadRequest, err)
				return
			}
			input.Revision = revision
		} else if err := decodeSingleJSONObject(w, r, &input, 64<<10, false, CheckForbiddenProfilePayload); err != nil {
			writeBodyErr(w, err, err)
			return
		}
		if input.Revision == nil || *input.Revision < 0 {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-models.err_revision_required"))
			return
		}
		ctx := r.Context()
		id := strings.TrimSpace(r.PathValue("id"))
		c.models.Mu.Lock()
		catalog, err := c.loadRoleCatalog(ctx)
		if err == nil {
			if catalog.revision() != *input.Revision {
				err = ErrModelProfileConflict
			} else {
				err = c.editRole(ctx, &catalog, id, input, remove, RequestActor(r))
			}
		}
		c.models.Mu.Unlock()
		if err != nil {
			status := modelProfileStatus(err)
			if errors.Is(err, errRoleNotFound) {
				status = http.StatusNotFound
			}
			apierr.Write(w, status, err)
			return
		}
		c.host.ProfileChanged(ctx)
		c.ProfileEvent(ctx, catalog.state.Active)
		writeCatalog(w, r)
	}
	c.host.Handle("GET /api/v1/model-roles", func(w http.ResponseWriter, r *http.Request) {
		if allowed(w, r) {
			writeCatalog(w, r)
		}
	})
	c.host.Handle("PUT /api/v1/model-roles/{id}", edit)
	c.host.Handle("DELETE /api/v1/model-roles/{id}", edit)
}
