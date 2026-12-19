package models

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func (c *Component) overrideWriteAllowed(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get(assistantwire.RoleHeader) != "full" {
		apierr.Write(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
		return false
	}
	if strings.TrimSpace(r.Header.Get(assistantwire.ManagerHeader)) == "" {
		apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-profile.manager_required"))
		return false
	}
	return settings.RequireManager(w, r, string(c.overrideManager()), true)
}

func (c *Component) serveOverrideReset(w http.ResponseWriter, r *http.Request) {
	if !c.overrideWriteAllowed(w, r) {
		return
	}
	var body struct {
		assistantwire.ModelOverrideResetRequest
		DryRun *bool `json:"dry_run"` // distinguish false from an omitted or null write decision
	}
	if err := jsonv2.UnmarshalRead(http.MaxBytesReader(w, r.Body, assistantwire.ModelOverrideResetBodyMax), &body, jsonv2.RejectUnknownMembers(true)); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	if body.DryRun == nil || body.ExpectedRevision == "" || !overrideScopeValid(body.Scope) {
		apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-models.err_override_reset_request"))
		return
	}
	in := body.ModelOverrideResetRequest
	in.DryRun = *body.DryRun
	out, err := c.resetOverrides(r.Context(), in)
	if err != nil {
		c.writeOverrideError(w, r, err)
		return
	}
	if len(out.Applied) != 0 {
		c.overrideChanged(r.Context())
	}
	apierr.WriteJSON(w, out)
}

func (c *Component) resetOverrides(ctx context.Context, in assistantwire.ModelOverrideResetRequest) (assistantwire.ModelOverrideResetResult, error) {
	c.models.Mu.Lock()
	defer c.models.Mu.Unlock()
	var out assistantwire.ModelOverrideResetResult
	plan, err := c.newOverridePlan(ctx)
	if err != nil {
		return out, err
	}
	catalog, err := c.projectInheritance(plan.live, plan.inputs, false)
	if err != nil {
		return out, err
	}
	if catalog.OverridesRevision != in.ExpectedRevision {
		return out, ErrModelConflict
	}
	out, err = plan.planReset(catalog, in.Scope)
	if err != nil {
		return out, err
	}
	if in.DryRun || len(plan.changes) == 0 {
		out.Revision = catalog.OverridesRevision
		return out, nil
	}
	receipt, err := c.sealOverrideUndo(plan.undoFor(out.Planned, time.Now()))
	if err != nil {
		return out, err
	}
	if len(receipt)+len(`{"undo_receipt":""}`) > assistantwire.ModelOverrideRestoreBodyMax {
		return out, i18n.Err("assistant-models.err_override_undo_unavailable")
	}
	if err := plan.write(); err != nil {
		return out, err
	}
	out.UndoReceipt = receipt
	for _, planned := range out.Planned {
		out.Applied = append(out.Applied, assistantwire.ModelOverrideApplied{
			ID: planned.ID, AfterRevision: plan.changes[string(planned.ID)].row.record.Revision,
		})
	}
	return out, nil
}

func (c *Component) serveOverrideRestore(w http.ResponseWriter, r *http.Request) {
	if !c.overrideWriteAllowed(w, r) {
		return
	}
	var in assistantwire.ModelOverrideRestoreRequest
	if err := jsonv2.UnmarshalRead(http.MaxBytesReader(w, r.Body, assistantwire.ModelOverrideRestoreBodyMax), &in, jsonv2.RejectUnknownMembers(true)); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	out, err := c.restoreOverrides(r.Context(), in.UndoReceipt)
	if err != nil {
		c.writeOverrideError(w, r, err)
		return
	}
	c.overrideChanged(r.Context())
	apierr.WriteJSON(w, out)
}

func (c *Component) writeOverrideError(w http.ResponseWriter, r *http.Request, err error) {
	if c.writeTriageError(r.Context(), w, err) {
		return
	}
	var incompatible *overrideIncompatible
	switch {
	case errors.Is(err, ErrModelConflict):
		apierr.Write(w, http.StatusConflict, err)
	case errors.Is(err, ErrModelPurposeNotFound):
		apierr.Write(w, http.StatusNotFound, err)
	case errors.Is(err, errOverrideUndoInvalid):
		apierr.WriteCode(w, http.StatusBadRequest, "invalid_undo_receipt", err)
	case errors.Is(err, errOverrideUndoExpired):
		apierr.WriteCode(w, http.StatusGone, "undo_receipt_expired", err)
	case errors.As(err, &incompatible):
		body := apierr.CodeBody(w, http.StatusUnprocessableEntity, string(incompatible.code), incompatible.reason)
		body["id"] = incompatible.id
		apierr.WriteBody(w, http.StatusUnprocessableEntity, body)
	default:
		apierr.Write(w, http.StatusInternalServerError, err)
	}
}

func (c *Component) overrideChanged(ctx context.Context) {
	ctx = context.WithoutCancel(ctx)
	c.host.ProfileChanged(ctx)
	state, _ := c.ReadModelProfileState(ctx)
	c.ProfileEvent(ctx, state.Active)
}
