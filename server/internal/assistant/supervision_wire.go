package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/task/supervision"
)

// The supervision digest policy's side of the root package (internal/assistant/task/supervision): the component and
// its Host, the names the rest of the root calls the policy by, the settings it resolves, a superviseSignal as the
// policy reads it (digestSignal), and the parts that stay with the supervise book and the signal's own vocabulary.

// taskSupervisionOf is the Service's digest policy (internal/assistant/task/supervision). It holds no state, so each
// use makes it on the Service, a Service a test builds as a literal too, and the move adds no field; it is no Service
// method, so the move adds none either.
func taskSupervisionOf(s *Service) *supervision.Component {
	return supervision.New(supervisionHost{s, s})
}

// supervisionDigestPolicy is the routine-wake policy in effect. Enabled is the explicit new master switch. LegacyBatch
// keeps the pre-#24025 manager-configured batch interval working when the master has never been written; an explicit
// false switches all optional per-recipient batching off while retaining the ordinary recipient cooldown.
type supervisionDigestPolicy struct {
	Enabled      bool // the unified policy, not merely the legacy batch interval
	Batch        time.Duration
	TodoInterval time.Duration
	DedupWindow  time.Duration
}

// The urgency verdicts the enabled digest records on a signal (superviseSignal.digestUrgency).
const (
	supervisionUrgencyRoutine   = supervision.UrgencyRoutine
	supervisionUrgencyImmediate = supervision.UrgencyImmediate
)

func validSupervisionDigestMinutes(v *int) bool { return supervision.ValidMinutes(v) }

// supervisionDigestPolicyOf is v's routine-wake policy.
func supervisionDigestPolicyOf(v Settings) supervisionDigestPolicy {
	var p supervisionDigestPolicy
	p.Enabled, p.Batch, p.TodoInterval, p.DedupWindow = supervision.PolicyOf(supervisionBatchMinutesOf(v),
		v.SupervisionDigestEnabled, v.SupervisionBatchMinutes, v.SupervisionTodoIntervalMinutes,
		v.SupervisionDedupWindowMinutes)
	return p
}

func (s *Service) supervisionDigestPolicy(ctx context.Context) supervisionDigestPolicy {
	return supervisionDigestPolicyOf(s.settings(ctx))
}

func supervisionDigestSwitchOn(v Settings) bool {
	return supervision.SwitchOn(v.SupervisionDigestEnabled)
}

func supervisionBatchViewMinutes(v Settings, policy supervisionDigestPolicy) int {
	return supervision.BatchViewMinutes(policy.Enabled, policy.Batch, supervisionBatchMinutesOf(v))
}

func supervisionTodoIntervalMinutesOf(v Settings) int {
	return supervision.TodoIntervalMinutes(v.SupervisionTodoIntervalMinutes)
}

func supervisionDedupWindowMinutesOf(v Settings) int {
	return supervision.DedupWindowMinutes(v.SupervisionDedupWindowMinutes)
}

// refreshPendingDigestPriority rechecks structured priority before the scheduler filters on a previous batch deadline.
// A to-do promoted to P0 while its notice was already held must become immediate without waiting for that deadline.
// Todo reads happen outside b.mu to preserve the existing lock order (todo locks before supervise.mu).
func (s *Service) refreshPendingDigestPriority() {
	b := &s.supervise
	b.mu.Lock()
	list := make([]superviseSignal, 0, len(b.pending))
	for _, g := range b.pending {
		list = append(list, g)
	}
	b.mu.Unlock()
	taskSupervisionOf(s).MarkPriority(digestNotices(list))
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, g := range list {
		if g.digestUrgency != supervisionUrgencyImmediate {
			continue
		}
		if cur, ok := b.pending[g.id()]; ok && cur.digestUrgency != supervisionUrgencyImmediate {
			cur.digestUrgency = supervisionUrgencyImmediate
			b.pending[g.id()] = cur
		}
	}
}

// digestWaitForPolicy is how long until the pending signals are due under the enabled digest
// (supervision.WaitForPolicy).
func digestWaitForPolicy(now time.Time, pending []superviseSignal, p superviseTimings) (time.Duration, bool) {
	return supervision.WaitForPolicy(now, digestNotices(pending), p.gather)
}

// supervisionDigestMustWake reports whether list must wake its recipient now (supervision's MustWake), and list with the
// urgency verdicts the policy recorded; list itself is left as it is.
func (s *Service) supervisionDigestMustWake(ctx context.Context, list []superviseSignal) (bool, []superviseSignal) {
	next := make([]superviseSignal, len(list))
	copy(next, list)
	return taskSupervisionOf(s).MustWake(ctx, digestNotices(next)), next
}

// supervisionDigestKnownRoutine is the deterministic routine allowlist. Only notices outside it need the small model;
// in particular a common no-progress sweep must not become immediate merely because no model is configured.
func supervisionDigestKnownRoutine(g superviseSignal) bool {
	switch g.Kind {
	case sigNoProgress, sigLoopNoop, sigParkedSummary:
		return true
	case sigStalled:
		return !g.reportedBlock()
	case sigUnjudged:
		return g.JudgeDown
	case sigCheck:
		return g.Report == checkNoProgressReport
	}
	return false
}

// digestSignal is a superviseSignal as the digest policy reads it (supervision.Notice); SetUrgency writes the signal.
type digestSignal struct{ g *superviseSignal }

// digestNotices is list as the digest policy reads it, each entry the signal in list.
func digestNotices(list []superviseSignal) []supervision.Notice {
	out := make([]supervision.Notice, len(list))
	for i := range list {
		out[i] = digestSignal{&list[i]}
	}
	return out
}

func (n digestSignal) Todo() string              { return n.g.Todo }
func (n digestSignal) Kind() string              { return n.g.Kind }
func (n digestSignal) Report() string            { return n.g.Report }
func (n digestSignal) Detail() string            { return n.g.Detail }
func (n digestSignal) Ask() string               { return n.g.Ask }
func (n digestSignal) Minutes() int              { return n.g.Minutes }
func (n digestSignal) Immediate() bool           { return n.g.immediate() }
func (n digestSignal) AtOnce() bool              { return n.g.digestAtOnce() }
func (n digestSignal) KnownRoutine() bool        { return supervisionDigestKnownRoutine(*n.g) }
func (n digestSignal) Urgency() string           { return n.g.digestUrgency }
func (n digestSignal) SetUrgency(urgency string) { n.g.digestUrgency = urgency }
func (n digestSignal) GatherAt(gather time.Duration) time.Time {
	return superviseGatherAt(*n.g, gather)
}
func (n digestSignal) NotBefore() time.Time  { return n.g.hold.Due(n.g.NotBefore) }
func (n digestSignal) BatchUntil() time.Time { return n.g.batchUntil }

// supervisionHost is the digest policy's Host: the Service it forwards to, held in a field (platform_host.go says
// why).
type supervisionHost struct {
	platform.Base
	s *Service
}

var _ supervision.Host = supervisionHost{}

func (h supervisionHost) TodoNow(id string) (title, priority string, ok bool) {
	t, ok := h.s.todoNow(id)
	if !ok {
		return "", "", false
	}
	return t.Title, t.Priority, true
}

func (h supervisionHost) UrgencyModel() supervision.Model {
	model := h.s.digestUrgencyModel
	if model == nil {
		model = h.s.models().PurposeModelFor("inbox.triage", "supervision_triage")
	}
	return model
}
