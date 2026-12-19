package models

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// PurposePoolPort is the optional execution-pools hook wired when the opt-in execution-pools module is active.
// When nil, core purposes store and resolve no pool references and fall back to their model records unchanged.
type PurposePoolPort interface {
	// LookupNodePool validates that idOrAlias names a saved node execution pool and returns its canonical pool ID.
	LookupNodePool(ctx context.Context, idOrAlias string) (proto.ExecutionPoolID, error)
	// ResolvePurposePool resolves poolID on machine (empty means any eligible computer in the pool).
	ResolvePurposePool(ctx context.Context, poolID, machine string) (proto.ExecutionPoolResolveResult, error)
}

// SetPoolPort wires the optional execution-pools hook (nil when the execution-pools module is off).
func (c *Component) SetPoolPort(p PurposePoolPort) { c.poolPort = p }

// poolPurpose reports whether purpose id may store a node execution pool reference on its model record.
func poolPurpose(id string) bool {
	return id == PurposeMain || id == "agent.new" || id == PurposeSupervise
}

// patchPurposePool validates and parses a model-config patch's pool field for purpose id.
func (c *Component) patchPurposePool(ctx context.Context, id string, raw json.RawMessage) (*proto.ExecutionPoolID, error) {
	if !poolPurpose(id) {
		return nil, i18n.Err("assistant-models.err_field_invalid")
	}
	var v string
	if string(raw) != "null" {
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, i18n.Err("assistant-models.err_field_type")
		}
	}
	v = strings.TrimSpace(v)
	none := proto.ExecutionPoolID("")
	if v == "" {
		return &none, nil
	}
	if c.poolPort == nil {
		return nil, i18n.Err("assistant-execution.err_pool_not_found")
	}
	poolID, err := c.poolPort.LookupNodePool(ctx, v)
	if err != nil {
		return nil, err
	}
	return &poolID, nil
}

// PurposeLaunchPool returns the node execution pool ID that purpose id resolves to, or "" when pools are off or none
// is bound. agent.new and assistant.supervise inherit assistant.main's pool when they have no pool and no explicit
// model binding of their own; inbox.agent and lark.agent inherit agent.new's pool under the same rule.
func (c *Component) PurposeLaunchPool(ctx context.Context, id string) string {
	if c.poolPort == nil {
		return ""
	}
	if poolPurpose(id) {
		r, err := c.ModelRecord(ctx, id)
		if err != nil {
			return ""
		}
		if r.Pool != "" || id == PurposeMain {
			return r.Pool.String()
		}
		if r.Binding != (assistantwire.ModelBinding{}) {
			return ""
		}
		return c.PurposeLaunchPool(ctx, PurposeMain)
	}
	parent := ""
	switch id {
	case PurposeAgent, PurposeLarkAgent:
		parent = "agent.new"
	default:
		return ""
	}
	if r, err := c.ModelRecord(ctx, id); err == nil && r.Binding != (assistantwire.ModelBinding{}) {
		return ""
	}
	return c.PurposeLaunchPool(ctx, parent)
}

func poolWireEffort(res proto.ExecutionPoolResolveResult) string {
	if res.Verdict.WireModel != "" && res.Verdict.WireModel != res.Spec.Model {
		return res.Verdict.WireEffort
	}
	return cmp.Or(res.Verdict.WireEffort, res.Spec.Effort)
}

type poolMachineKey struct{}

// WithPoolMachine attaches a target computer ID to ctx for purpose pool resolution.
func WithPoolMachine(ctx context.Context, machine string) context.Context {
	if strings.TrimSpace(machine) == "" {
		return ctx
	}
	return context.WithValue(ctx, poolMachineKey{}, strings.TrimSpace(machine))
}

func poolMachine(ctx context.Context) string {
	v, _ := ctx.Value(poolMachineKey{}).(string)
	return v
}

// purposePoolBinding resolves purpose p's bound (or inherited) execution pool into a ModelBinding for launch.
// When no pool applies or the pool has no ready candidate for this start, it returns (zero, false) so the caller
// falls back to the purpose's model record.
func (c *Component) purposePoolBinding(ctx context.Context, p ModelPurpose) (assistantwire.ModelBinding, bool) {
	if c.poolPort == nil {
		return assistantwire.ModelBinding{}, false
	}
	poolID := c.PurposeLaunchPool(ctx, p.ID)
	if poolID == "" {
		return assistantwire.ModelBinding{}, false
	}
	machine := cmp.Or(poolMachine(ctx), p.MachineID)
	res, err := c.poolPort.ResolvePurposePool(ctx, poolID, machine)
	if err != nil || res.Kind != proto.ExecutionPoolNode || res.Verdict.Level == proto.CombinationBlocked || res.Launcher == "" {
		c.host.Logf("purpose pool %s for %s on %q fell back to model record: err=%v level=%s launcher=%q", poolID, p.ID, machine, err, res.Verdict.Level, res.Launcher)
		return assistantwire.ModelBinding{}, false
	}
	return assistantwire.ModelBinding{
		Provider:       LauncherProvider(res.Launcher),
		Model:          cmp.Or(res.Verdict.WireModel, res.Spec.Model),
		Effort:         poolWireEffort(res),
		PermissionMode: res.PermissionMode,
	}, true
}
