package externalsources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/externalbinding/externalbindingadapt"
	"github.com/nwverse/persona/server/internal/assistant/externalsourcestore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// The external_sources_write tool's durable approval (#21461): what an approved change carries across a restart, and
// how the prepared approval's executor applies it.

type externalSourcesDurableMeta struct {
	BeforePolicy  *assistantwire.ExternalScopedPolicy `json:"before_policy,omitempty"`
	BeforeBinding *assistantwire.ExternalBinding      `json:"before_binding,omitempty"`
}

func buildExternalSourcesDurable(
	call assistantwire.ToolCall,
	in *externalSourcesWriteInput,
	before any,
	card proto.Interaction,
	denied string,
) *approvalops.Durable {
	rawArgs, err := json.Marshal(in)
	if err != nil {
		return nil
	}
	var meta externalSourcesDurableMeta
	switch b := before.(type) {
	case assistantwire.ExternalScopedPolicy:
		meta.BeforePolicy = &b
	case *assistantwire.ExternalBinding:
		meta.BeforeBinding = b
	}
	d, err := approvalops.NewDurable(approvalops.FamilyExternalSources, WriteTool, rawArgs)
	if err != nil {
		return nil
	}
	d, err = d.WithMeta(meta)
	if err != nil {
		return nil
	}
	d = d.WithOrigin(call.MachineID, call.SessionID).
		WithPolicy(card.DecisionClass, card.Private, false).
		WithOccurrence(card.ID, card.CreatedAt, card.ExpiresAt).
		WithOutcomeText("", denied, "")
	return &d
}

// ExecuteDurable applies an approved external_sources_write change that waited across a restart: the prepared
// approval's executor for its family.
func (c *Component) ExecuteDurable(ctx context.Context, d approvalops.Durable, r proto.Resolution) (string, error) {
	if !r.UserAllowed() || (d.Private() && r.Remembered) {
		return "", fmt.Errorf("%w: owner confirmation is required", approvalops.ErrNotApplied)
	}
	if !c.ToolCaller(ctx, d.MachineID(), d.SessionID()) {
		return "", approvalops.ErrStale
	}
	store, ok := c.host.Store().(externalSourceChangeStore)
	if !ok {
		return "", fmt.Errorf("%w: external source routing is unavailable", approvalops.ErrNotApplied)
	}
	var in externalSourcesWriteInput
	if err := json.Unmarshal(d.CanonicalArgs(), &in); err != nil {
		return "", fmt.Errorf("%w: invalid external source arguments: %v", approvalops.ErrNotApplied, err)
	}
	var meta externalSourcesDurableMeta
	if err := json.Unmarshal(d.Meta(), &meta); err != nil {
		return "", fmt.Errorf("%w: invalid external source metadata: %v", approvalops.ErrNotApplied, err)
	}
	if in.TargetID != "" {
		if err := c.checkExternalTarget(ctx, in.TargetKind, in.TargetID); err != nil {
			return "", fmt.Errorf("%w: %v", approvalops.ErrNotApplied, err)
		}
	}
	var (
		saved  any
		before any
		err    error
	)
	switch in.Action {
	case "set_policy":
		if in.Ref == nil || in.Policy == nil || meta.BeforePolicy == nil {
			return "", fmt.Errorf("%w: incomplete external policy proposal", approvalops.ErrNotApplied)
		}
		path, pErr := externalbindingadapt.Path(*in.Ref)
		if pErr != nil {
			return "", fmt.Errorf("%w: %v", approvalops.ErrNotApplied, pErr)
		}
		pol, pErr := externalbindingadapt.Policy(*in.Policy)
		if pErr != nil {
			return "", fmt.Errorf("%w: %v", approvalops.ErrNotApplied, pErr)
		}
		row := assistantwire.ExternalScopedPolicy{ExternalRef: path[0], Policy: pol}
		before = *meta.BeforePolicy
		saved, err = row, store.ChangeExternalSourcePolicy(ctx, row, meta.BeforePolicy.Policy)
	case "create_binding":
		if in.Ref == nil {
			return "", fmt.Errorf("%w: incomplete external binding proposal", approvalops.ErrNotApplied)
		}
		binding := assistantwire.ExternalBindingInput{ExternalRef: *in.Ref, TargetKind: in.TargetKind, TargetID: in.TargetID}
		if in.Policy != nil {
			binding.Policy = *in.Policy
		}
		normalized, nErr := externalbindingadapt.Binding(binding)
		if nErr != nil {
			return "", fmt.Errorf("%w: %v", approvalops.ErrNotApplied, nErr)
		}
		saved, err = store.CreateExternalBinding(ctx, normalized)
	case "update_binding":
		if in.Ref == nil || in.ID == "" || meta.BeforeBinding == nil {
			return "", fmt.Errorf("%w: incomplete external binding update proposal", approvalops.ErrNotApplied)
		}
		binding := assistantwire.ExternalBindingInput{ExternalRef: *in.Ref, TargetKind: in.TargetKind, TargetID: in.TargetID}
		if in.Policy != nil {
			binding.Policy = *in.Policy
		}
		normalized, nErr := externalbindingadapt.Binding(binding)
		if nErr != nil {
			return "", fmt.Errorf("%w: %v", approvalops.ErrNotApplied, nErr)
		}
		before = meta.BeforeBinding
		saved, err = assistantwire.ExternalBinding{ID: in.ID, ExternalBindingInput: normalized},
			store.ChangeExternalBinding(ctx, *meta.BeforeBinding, &normalized)
	case "delete_binding":
		if in.ID == "" || meta.BeforeBinding == nil {
			return "", fmt.Errorf("%w: incomplete external binding delete proposal", approvalops.ErrNotApplied)
		}
		before = meta.BeforeBinding
		saved, err = nil, store.ChangeExternalBinding(ctx, *meta.BeforeBinding, nil)
	default:
		return "", fmt.Errorf("%w: unknown external source action %q", approvalops.ErrNotApplied, in.Action)
	}
	switch {
	case errors.Is(err, externalsourcestore.ErrChangeStale):
		return "", approvalops.ErrStale
	case errors.Is(err, externalsourcestore.ErrBindingExists), errors.Is(err, db.ErrTodoNotFound):
		return "", fmt.Errorf("%w: %v", approvalops.ErrNotApplied, err)
	case err != nil:
		return "", err
	}
	text, err := json.Marshal(map[string]any{"saved": saved, "previous": before})
	return string(text), err
}
