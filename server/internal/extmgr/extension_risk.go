package extmgr

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/autonomy"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
)

type ExtensionPatchAssessment struct {
	tier          autonomy.RiskTier
	reason        string
	before, after json.RawMessage
	baseRevision  string
}

func (a ExtensionPatchAssessment) Tier() autonomy.RiskTier { return a.tier }

func (a ExtensionPatchAssessment) Reason() string { return a.reason }

// AssessExtensionPatch admits only declared scalar controls. Nested data requires owner review.
func AssessExtensionPatch(p *extension.Extension, patch map[string]json.RawMessage) ExtensionPatchAssessment {
	deny := func(reason string) ExtensionPatchAssessment {
		return ExtensionPatchAssessment{tier: autonomy.Tier3HardRedLine, reason: reason}
	}
	if p == nil || p.Schema == nil || len(patch) == 0 {
		return deny("missing_schema_or_patch")
	}
	if p.Schema.HasMeetingSwitch() {
		return deny("meeting_consent")
	}
	before := savedSettings(p.Record.Config)
	old := map[string]json.RawMessage{}
	for _, k := range slices.Sorted(maps.Keys(patch)) {
		v := patch[k]
		if k == "enabled" && len(patch) == 1 {
			if f := fieldNamed(p.Schema.Fields, k); f != nil && f.Type == "array" {
				return deny("unproven_scalar")
			}
			return ExtensionPatchAssessment{tier: autonomy.Tier2OwnerSixClassSoft, reason: "enabled"}
		}
		if k == "" || k == "enabled" || slices.Contains(iphoneOwnFields, k) || proto.SecretKey(k) {
			return deny("protected_field")
		}
		found := false
		for _, f := range p.Schema.Fields {
			if f.Name != k {
				continue
			}
			if found || f.Secret != nil || f.ClearsSecret || f.Confirm != "" || f.Format != "" || strings.EqualFold(strings.TrimSpace(f.Section), "connection") {
				return deny("protected_schema")
			}
			found = true
			var x any
			if json.Unmarshal(v, &x) != nil {
				return deny("invalid_value")
			}
			switch x.(type) {
			case bool:
				if f.Type != "boolean" {
					return deny("invalid_boolean")
				}
			case float64:
				if f.Type != "integer" && f.Type != "number" {
					return deny("invalid_number")
				}
			case string:
				if f.Type != "string" || len(f.Enum) == 0 {
					return deny("free_text")
				}
			default:
				return deny("unproven_scalar")
			}
		}
		if !found {
			return deny("unknown_field")
		}
		if val, ok := before[k]; ok {
			old[k] = val
		}
	}
	b, _ := json.Marshal(old)
	a, _ := json.Marshal(patch)
	return ExtensionPatchAssessment{tier: autonomy.Tier1InternalReversible, reason: "runtime_scalar", before: b, after: a, baseRevision: p.Record.UpdatedAt.UTC().Format(time.RFC3339Nano)}
}

// assessRuntimePatch uses the same effective configuration as the registry's
// commit check. A write that unbinds credentials needs owner review up front.
func (h *Manager) assessRuntimePatch(p *extension.Extension, patch map[string]json.RawMessage, next json.RawMessage) ExtensionPatchAssessment {
	assessment := AssessExtensionPatch(p, patch)
	reg := h.extensions.reg
	if assessment.tier == autonomy.Tier1InternalReversible && reg.BoundSecrets != nil &&
		len(reg.BoundSecrets(p, reg.Config(p), p.Schema.Effective(next))) != 0 {
		return ExtensionPatchAssessment{tier: autonomy.Tier3HardRedLine, reason: "bound_secrets"}
	}
	return assessment
}

type runtimePatch struct {
	manager    *Manager
	id         string
	assessment ExtensionPatchAssessment
}

func (r runtimePatch) Snapshot() (string, string, json.RawMessage, json.RawMessage) {
	a := r.assessment
	return r.id, a.baseRevision, a.before, a.after
}

func (r runtimePatch) Commit(ctx context.Context) (string, error) {
	id, base, b, a := r.Snapshot()
	return r.manager.writeRuntimePatch(ctx, id, base, b, a, false)
}

func (h *Manager) RestoreExtensionConfig(ctx context.Context, id, revision string, before, after json.RawMessage) error {
	_, err := h.writeRuntimePatch(ctx, id, revision, before, after, true)
	return err
}

func (h *Manager) writeRuntimePatch(ctx context.Context, id, revision string, before, after json.RawMessage, undo bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	reg := h.extensions.reg
	p := reg.Snapshot(id)
	if p == nil || p.ReadOnly() || revision == "" {
		return "", autonomy.ErrRollbackUnavailable
	}
	saved, rev := reg.ConfigSnapshot(p)
	patch := savedSettings(after)
	if rev != revision || AssessExtensionPatch(p, patch).tier != autonomy.Tier1InternalReversible {
		return "", autonomy.ErrRollbackConflict
	}
	now, old := savedSettings(saved), savedSettings(before)
	for k, v := range patch {
		expected, next := old[k], v
		if undo {
			expected, next = v, old[k]
		}
		if !sameValue(now[k], expected) {
			return "", autonomy.ErrRollbackConflict
		}
		if next == nil {
			delete(now, k)
		} else {
			now[k] = next
		}
	}
	raw, err := json.Marshal(now)
	if err != nil {
		return "", err
	}
	if err = h.checkExtensionSettings(p, raw); err != nil {
		return "", err
	}
	return reg.SaveRuntimeConfig(ctx, id, raw, revision)
}
