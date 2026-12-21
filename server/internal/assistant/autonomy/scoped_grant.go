package autonomy

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/proto"
)

const switchRollback = "extension_switch"

// ScopedGrant binds a single server-verified target. No caller-provided glob,
// free-form payload, cascade or cross-product of keys and tools is accepted.
type ScopedGrant struct {
	caller                                  TrustDecision
	tier                                    RiskTier
	tool, key, todo, installation, revision string
	enabled                                 bool
}

type grantRecord struct {
	ID           string    `json:"id"`
	Machine      string    `json:"machine"`
	Conversation string    `json:"conversation"`
	TodoID       string    `json:"todo_id,omitempty"`
	AllowedTools []string  `json:"allowed_tools"`
	AllowedKeys  []string  `json:"allowed_keys"`
	Installation string    `json:"installation"`
	CreatedAt    time.Time `json:"created_at"`
	ExpiresAt    time.Time `json:"expires_at"`
	MaxUses      int       `json:"max_uses"`
	UsedCount    int       `json:"used_count"`
}

func (g ScopedGrant) eligible() bool {
	id := g.extensionID()
	return g.caller.Policy() == settings.OrchestrationGuided && g.caller.MachineID() != "" && g.caller.SessionID() != "" &&
		Authorize(g.caller, g.caller.Policy(), g.tier) == DispositionRequireOwnerOrGrant &&
		g.tool == "persona_settings" && g.installation != "" && g.revision != "" && id != "" && !strings.ContainsAny(id, "*/? []\\") && g.key == "extension."+id+".enabled" &&
		settings.SettingRiskTier(g.key, "set", false, true) == Tier2OwnerSixClassSoft
}
func (g ScopedGrant) extensionID() string {
	return strings.TrimSuffix(strings.TrimPrefix(g.key, "extension."), ".enabled")
}

// A root grant spans steps in the same conversation only. A different
// worker session needs its own approval even when it shares the root.
func (g ScopedGrant) matches(r grantRecord) bool {
	return r.Machine == g.caller.MachineID() && r.Conversation == g.caller.SessionID() && r.TodoID == g.todo && r.Installation == g.installation &&
		slices.Equal(r.AllowedTools, []string{g.tool}) && slices.Equal(r.AllowedKeys, []string{g.key})
}

// The pre-write record holds the exact inverse and base revision. Rollback
// becomes available only after the registry confirms the committed revision.
func (g ScopedGrant) rollback(after string) *RollbackSpec {
	return &RollbackSpec{payload: rollbackPayload{TargetKind: switchRollback, TargetID: g.extensionID(), Action: strconv.FormatBool(g.enabled), BaseRevision: g.revision, AfterDigest: after}}
}

func (g ScopedGrant) audit() AuditInput {
	return NewAuditInput(g.caller, assistantwire.AutonomousActionPersonaSettings, g.tool, g.key, "Extension switch")
}

func (e *Engine) issueGrant(ctx context.Context, st SettingStore, g ScopedGrant, r proto.Resolution) (string, error) {
	if !r.UserAllowed() || !g.eligible() {
		return "", approval.ErrNotApplied
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	doc, err := loadAuditDoc(ctx, st)
	if err != nil {
		return "", err
	}
	now := e.nowUTC()
	doc.Grants = slices.DeleteFunc(doc.Grants, func(rec grantRecord) bool {
		return !now.Before(rec.ExpiresAt) || rec.UsedCount >= rec.MaxUses || g.matches(rec)
	})
	if len(doc.Grants) >= MaxAuditEntries {
		return "", ErrRollbackUnavailable
	}
	id := string(e.nextID())
	doc.Grants = append(doc.Grants, grantRecord{ID: id, Machine: g.caller.MachineID(), Conversation: g.caller.SessionID(), TodoID: g.todo, Installation: g.installation, AllowedTools: []string{g.tool}, AllowedKeys: []string{g.key}, CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour), MaxUses: 8})
	_, err = e.recordLocked(ctx, st, doc, g.audit().WithBeforeAfter("requested", "owner approved"), id)
	return id, err
}

// ConsumeGrant serializes validation, audit and quota reservation with revocation.
// A failed execution spends its reservation so retries cannot exceed the limit.
func (e *Engine) ConsumeGrant(ctx context.Context, st SettingStore, g ScopedGrant) (assistantwire.AutonomousAuditEntry, bool, error) {
	var empty assistantwire.AutonomousAuditEntry
	if !g.eligible() {
		return empty, false, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	doc, err := loadAuditDoc(ctx, st)
	if err != nil {
		return empty, false, err
	}
	now := e.nowUTC()
	for i := range doc.Grants {
		r := &doc.Grants[i]
		if !g.matches(*r) || r.ID == "" || r.MaxUses < 1 || r.MaxUses > 8 || r.UsedCount < 0 || r.UsedCount >= r.MaxUses || now.Before(r.CreatedAt) || !now.Before(r.ExpiresAt) || r.ExpiresAt.Sub(r.CreatedAt) > 72*time.Hour {
			continue
		}
		r.UsedCount++
		in := g.audit().WithBeforeAfter(strconv.FormatBool(!g.enabled), "authorized: "+strconv.FormatBool(g.enabled)).WithRollback(g.rollback(""))
		entry, err := e.recordLocked(ctx, st, doc, in, r.ID)
		return entry, err == nil, err
	}
	return empty, false, nil
}

func (e *Engine) RevokeGrant(ctx context.Context, st SettingStore, id string) error {
	return e.revokeMatching(ctx, st, func(r grantRecord) bool { return r.ID == id })
}
func (e *Engine) RevokeTodo(ctx context.Context, st SettingStore, id string) error {
	if id == "" {
		return nil
	}
	return e.revokeMatching(ctx, st, func(r grantRecord) bool { return r.TodoID == id })
}
func (e *Engine) revokeMatching(ctx context.Context, st SettingStore, match func(grantRecord) bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	doc, err := loadAuditDoc(ctx, st)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(doc.Grants, match) {
		return nil
	}
	doc.Grants = slices.DeleteFunc(doc.Grants, match)
	return saveAuditDoc(ctx, st, doc)
}

// PrepareSwitch wraps the owner callback only for an explicitly disclosed scope.
// The ordinary prepared operation still rebuilds the exact change before applying.
func (e *Engine) PrepareSwitch(ctx context.Context, st SettingStore, ix proto.Interaction, op *approval.Operation, resolve func(context.Context) (TrustDecision, string, bool)) (approval.Outcome, bool, error) {
	key, install, revision, enabled, request := op.ScopedSwitch()
	caller, todo, ok := resolve(ctx)
	g := ScopedGrant{caller, settings.SettingRiskTier(key, "set", len(ix.Fields) > 0, ok), ix.ToolName, key, todo, install, revision, enabled}
	var payload settingsCardPayload
	if connector.HasRepeatedField(ix.ToolInput) || json.Unmarshal(ix.ToolInput, &payload) != nil || payload.Redacted || payload.Key != key || payload.Action != "set" || len(payload.Changes) != 0 || string(payload.Value) != strconv.FormatBool(enabled) || ix.HasVoiceLintHardBlocks() || proto.InternalMaintenanceApproval(ix) {
		return approval.Outcome{}, false, nil
	}
	if !g.eligible() || revision == "" || ix.Kind != proto.IxPermission || isPhysicalSecretOrForm(ix) || HasAuthLink(ix) || ix.OutwardWrite || ix.MachineID == "" || ix.SessionID != caller.SessionID() {
		return approval.Outcome{}, false, nil
	}
	if request {
		apply := op.Apply
		op.Apply = func(actx context.Context, r proto.Resolution) (string, error) {
			if !r.UserAllowed() {
				return "", approval.ErrNotApplied
			}
			live, current, valid := resolve(actx)
			if !valid || current != todo || live.Policy() != caller.Policy() || !live.CanAudit() || live.SessionID() != caller.SessionID() || live.MachineID() != caller.MachineID() {
				return "", approval.ErrStale
			}
			text, err := apply(actx, r)
			if err != nil {
				return text, err
			}
			// The switch has committed. A missing grant must only cause another
			// owner check on a later call, never a retry of the committed change.
			if _, err := e.issueGrant(actx, st, g, r); err != nil {
				slog.WarnContext(actx, "Extension switch applied without a follow-up grant")
			}
			return text, nil
		}
		return approval.Outcome{}, false, nil
	}
	entry, used, err := e.ConsumeGrant(ctx, st, g)
	if !used {
		return approval.Outcome{}, err != nil, err
	}
	text, err := op.Apply(ctx, AutonomousCardResolution(proto.IxPermission))
	in := g.audit().WithBeforeAfter(strconv.FormatBool(!enabled), "failed")
	if err == nil {
		_, afterInstall, after, _, _ := op.ScopedSwitch()
		if afterInstall != install || after == "" {
			err = ErrRollbackUnavailable
		} else {
			in = g.audit().WithBeforeAfter(strconv.FormatBool(!enabled), strconv.FormatBool(enabled)).WithRollback(g.rollback(after))
		}
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return approval.Outcome{Text: text}, true, errors.Join(err, e.complete(finish, st, entry.ID, in))
}

// RetireTodo revokes approvals after a terminal task transition or deletion.
func (e *Engine) RetireTodo(st SettingStore, id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := e.RevokeTodo(ctx, st, id); err != nil {
		slog.WarnContext(ctx, "Could not revoke closed task grants")
	}
}

// MatterRoot resolves the complete ancestry. Missing or circular links must never
// turn a scoped permission into a conversation-wide grant.
func MatterRoot(id string, parent func(string) (string, bool)) (string, bool) {
	seen := map[string]bool{}
	for id != "" && !seen[id] {
		seen[id] = true
		next, ok := parent(id)
		if !ok {
			return "", false
		}
		if next == "" {
			return id, true
		}
		id = next
	}
	return "", false
}
