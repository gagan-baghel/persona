package attentiondecaypolicy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// AuditStore persists downgrades and category restores. Restore marks the
// audit's whole fixed category restored, so a later notice returns to baseline
// instead of being downgraded again.
type AuditStore interface {
	Append(ctx context.Context, audit assistantwire.AttentionDecayAudit) error
	Restored(ctx context.Context, source assistantwire.AttentionDecaySourceKey, kind assistantwire.NotificationKind) (bool, error)
	Restore(ctx context.Context, id assistantwire.AttentionDecayAuditID, at time.Time) (assistantwire.AttentionDecayRestore, error)
}

// Applier evaluates one notice. Its zero value is disabled and performs no I/O.
type Applier struct {
	policy policy
	stats  StatsSource
	audits AuditStore
	now    func() time.Time
}

// Open reads assistant.attention_decay_apply and its optional mode and delivery.
// The switch defaults to false; enabled with no mode means suggest. apply is an
// explicit opt-in and defaults to held. A nil clock uses the wall clock.
func Open(configFile string, stats StatsSource, audits AuditStore, now func() time.Time) (Applier, error) {
	p, err := readPolicy(configFile)
	if err != nil {
		return Applier{}, err
	}
	if now == nil {
		now = time.Now
	}
	a := Applier{policy: p, stats: stats, audits: audits, now: now}
	if !p.enabled {
		return a, nil
	}
	if stats == nil {
		return Applier{}, errNoStats
	}
	if p.mode == assistantwire.AttentionDecayPolicyModeApply && audits == nil {
		return Applier{}, errors.New("attention decay apply requires an audit store")
	}
	return a, nil
}

// CanChangeDelivery reports whether Evaluate may apply rather than only advise.
func (a Applier) CanChangeDelivery() bool {
	return a.policy.enabled && a.policy.mode == assistantwire.AttentionDecayPolicyModeApply
}

// Evaluate consumes ignore statistics only for an enabled, eligible notice.
// Suggest never writes. Apply appends its audit before returning a downgrade;
// an audit failure returns no downgrade. Restored categories stay at baseline.
func (a Applier) Evaluate(ctx context.Context, notice assistantwire.AttentionDecayNotice) (assistantwire.AttentionDecayPolicyResult, error) {
	none := assistantwire.AttentionDecayPolicyResult{Action: assistantwire.AttentionDecayPolicyNone}
	if !a.policy.enabled || !a.policy.eligible(notice) {
		return none, nil
	}
	stats, err := a.stats.Stats(ctx)
	if err != nil {
		return none, err
	}
	result := a.policy.decide(notice, stats)
	if result.Action == assistantwire.AttentionDecayPolicyNone || result.Action == assistantwire.AttentionDecayPolicyActionSuggest {
		return result, nil
	}
	restored, err := a.audits.Restored(ctx, notice.SourceKey, notice.Kind)
	if err != nil {
		return none, err
	}
	if restored {
		return none, nil
	}
	var stat assistantwire.AttentionDecayStats
	for _, candidate := range stats {
		if candidate.SourceKey == notice.SourceKey && candidate.Kind == notice.Kind {
			stat = candidate
			break
		}
	}
	var idBytes [16]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return none, err
	}
	audit := assistantwire.AttentionDecayAudit{
		ID: assistantwire.AttentionDecayAuditID(hex.EncodeToString(idBytes[:])), At: a.now().UTC(),
		SourceKey: notice.SourceKey, Kind: notice.Kind, OriginalLevel: notice.Level, Action: result.Action,
		Resolved: stat.Acted + stat.Dismissed + stat.Timeout, IgnoreRate: *stat.IgnoreRate,
	}
	if err := a.audits.Append(ctx, audit); err != nil {
		return none, err
	}
	result.Audit = &audit
	return result, nil
}

// Restore reverses a recorded category downgrade in one call. It remains
// available after the policy switch is turned off so disabling never strands
// a previous downgrade.
func (a Applier) Restore(ctx context.Context, id assistantwire.AttentionDecayAuditID) (assistantwire.AttentionDecayRestore, error) {
	if a.audits == nil {
		return assistantwire.AttentionDecayRestore{}, errors.New("attention decay restore requires an audit store")
	}
	return a.audits.Restore(ctx, id, a.now().UTC())
}
