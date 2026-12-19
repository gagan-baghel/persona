// Package supervisequeue provides deterministic backlog deduplication, stale-snapshot pruning,
// and turn-report folding for queued supervision digests before dequeue and delivery.
//
//persona:layer library
package supervisequeue

import (
	"slices"
	"time"
)

// SignalMeta describes one supervision signal for deduplication and stale-snapshot pruning.
type SignalMeta struct {
	todo    string
	key     string
	kind    string
	report  string
	handoff bool
	at      time.Time
}

// DescribeSignal constructs a SignalMeta from a supervision signal's identity, kind, report subtype,
// handoff flag, and event timestamp.
func DescribeSignal(todo, key, kind, report string, handoff bool, at time.Time) SignalMeta {
	return SignalMeta{
		todo:    todo,
		key:     key,
		kind:    kind,
		report:  report,
		handoff: handoff,
		at:      at,
	}
}

// QueueItemMeta describes a queued supervision relay message's wait-time and urgency metadata.
type QueueItemMeta struct {
	queuedAt   time.Time
	at         time.Time
	depth      int
	urgent     bool
	decisionAt time.Time
}

// DescribeQueueItem constructs a QueueItemMeta for chronological ordering and wait-time preservation.
func DescribeQueueItem(queuedAt, at time.Time, depth int, urgent bool, decisionAt time.Time) QueueItemMeta {
	return QueueItemMeta{
		queuedAt:   queuedAt,
		at:         at,
		depth:      depth,
		urgent:     urgent,
		decisionAt: decisionAt,
	}
}

// BacklogMeta captures preserved queue-wait and urgency metadata across compacted supervision entries.
type BacklogMeta struct {
	queuedAt   time.Time
	depth      int
	decisionAt time.Time
	at         time.Time
}

// QueuedAt returns the earliest non-zero QueuedAt across compacted entries.
func (m BacklogMeta) QueuedAt() time.Time { return m.queuedAt }

// Depth returns the queue depth recorded on the earliest compacted entry.
func (m BacklogMeta) Depth() int { return m.depth }

// DecisionAt returns the earliest decision-wait timestamp across urgent compacted entries.
func (m BacklogMeta) DecisionAt() time.Time { return m.decisionAt }

// At returns the latest event timestamp across compacted entries.
func (m BacklogMeta) At() time.Time { return m.at }

// Stats summarizes how many queued messages and signals were folded or pruned during compaction.
type Stats struct {
	absorbedMessages int
	foldedDuplicates int
	prunedSuperseded int
}

// AbsorbedMessages returns how many sibling queued supervision messages behind the head were absorbed.
func (s Stats) AbsorbedMessages() int { return s.absorbedMessages }

// FoldedDuplicates returns how many duplicate (todo, signal) occurrences were collapsed into their latest snapshot.
func (s Stats) FoldedDuplicates() int { return s.foldedDuplicates }

// PrunedSuperseded returns how many earlier transient snapshots were pruned because a newer phase signal superseded them.
func (s Stats) PrunedSuperseded() int { return s.prunedSuperseded }

// Changed reports whether compaction absorbed sibling messages, folded duplicate signals, or pruned stale snapshots.
func (s Stats) Changed() bool {
	return s.absorbedMessages > 0 || s.foldedDuplicates > 0 || s.prunedSuperseded > 0
}

// IsSuperseding reports whether a newer signal of kind/report for a to-do supersedes earlier
// transient monitoring snapshots for that same to-do.
func IsSuperseding(kind, report string) bool {
	switch kind {
	case "review", "all_stopped", "timed_out", "pr_merged", "parent_closeout", "park_decided", "handoff_result":
		return true
	case "report":
		return report == "done"
	}
	return false
}

// IsSupersededTransient reports whether a signal of kind/report/handoff is a transient monitoring
// or intermediate progress snapshot that can be safely pruned once a newer superseding phase signal
// exists for the same to-do. Decision-waiting, question, blocked, and handoff-failure signals always
// return false and are never cross-pruned.
func IsSupersededTransient(kind, report string, handoff bool) bool {
	switch kind {
	case "stalled":
		return report != "blocked"
	case "idle":
		return !handoff
	case "report":
		return report == "progress"
	case "foreground_stalled", "no_progress", "loop_noop", "estimate_due", "overdue",
		"unjudged", "interrupted", "outage_recovery", "review_nudge":
		return true
	}
	return false
}

type supersedingPoint struct {
	seq int
	at  time.Time
}

func newerSuperseding(cur, cand supersedingPoint) bool {
	if !cur.at.IsZero() && !cand.at.IsZero() {
		if cand.at.After(cur.at) {
			return true
		}
		if cand.at.Before(cur.at) {
			return false
		}
	}
	return cand.seq > cur.seq
}

// CompactSignals deduplicates signals in chronological order by their canonical (todo, signal) key,
// keeping the newest snapshot (invoking merge when provided to preserve report/inbox/outage/handoff
// accumulation semantics), and prunes earlier transient monitoring snapshots superseded by a newer
// phase/terminal signal for the same to-do.
func CompactSignals[S any](
	signals []S,
	metaOf func(S) SignalMeta,
	merge func(older, newer S) S,
) ([]S, Stats) {
	if len(signals) <= 1 {
		return slices.Clone(signals), Stats{}
	}
	if merge == nil {
		merge = func(_ S, newer S) S { return newer }
	}
	out := make([]S, 0, len(signals))
	outMeta := make([]SignalMeta, 0, len(signals))
	outSeq := make([]int, 0, len(signals))
	indexByKey := make(map[string]int, len(signals))
	var stats Stats

	for seq, sig := range signals {
		m := metaOf(sig)
		if m.key == "" {
			out = append(out, sig)
			outMeta = append(outMeta, m)
			outSeq = append(outSeq, seq)
			continue
		}
		if idx, seen := indexByKey[m.key]; seen {
			stats.foldedDuplicates++
			prevMeta := outMeta[idx]
			if !prevMeta.at.IsZero() && !m.at.IsZero() && m.at.Before(prevMeta.at) {
				merged := merge(sig, out[idx])
				mergedMeta := metaOf(merged)
				mergedMeta.at = prevMeta.at
				out[idx] = merged
				outMeta[idx] = mergedMeta
			} else {
				merged := merge(out[idx], sig)
				mergedMeta := metaOf(merged)
				if !m.at.IsZero() && (mergedMeta.at.IsZero() || m.at.After(mergedMeta.at)) {
					mergedMeta.at = m.at
				}
				if !prevMeta.at.IsZero() && (mergedMeta.at.IsZero() || prevMeta.at.After(mergedMeta.at)) {
					mergedMeta.at = prevMeta.at
				}
				out[idx] = merged
				outMeta[idx] = mergedMeta
				outSeq[idx] = seq
			}
			continue
		}
		indexByKey[m.key] = len(out)
		out = append(out, sig)
		outMeta = append(outMeta, m)
		outSeq = append(outSeq, seq)
	}

	latestSup := make(map[string]supersedingPoint)
	for i, m := range outMeta {
		if m.todo == "" || !IsSuperseding(m.kind, m.report) {
			continue
		}
		cand := supersedingPoint{seq: outSeq[i], at: m.at}
		if cur, ok := latestSup[m.todo]; !ok || newerSuperseding(cur, cand) {
			latestSup[m.todo] = cand
		}
	}
	if len(latestSup) == 0 {
		return out, stats
	}

	pruned := make([]S, 0, len(out))
	for i, m := range outMeta {
		if m.todo != "" && IsSupersededTransient(m.kind, m.report, m.handoff) {
			if sup, ok := latestSup[m.todo]; ok {
				superseded := false
				if !sup.at.IsZero() && !m.at.IsZero() {
					superseded = !sup.at.Before(m.at)
				} else {
					superseded = sup.seq >= outSeq[i]
				}
				if superseded {
					stats.prunedSuperseded++
					continue
				}
			}
		}
		pruned = append(pruned, out[i])
	}
	return pruned, stats
}

type indexedBacklogItem[M any, S any] struct {
	origIndex int
	msg       M
	signals   []S
	meta      QueueItemMeta
}

func effectiveOrderTime(m QueueItemMeta) time.Time {
	if !m.queuedAt.IsZero() {
		return m.queuedAt
	}
	return m.at
}

func compareBacklogItems[M any, S any](a, b indexedBacklogItem[M, S]) int {
	ta, tb := effectiveOrderTime(a.meta), effectiveOrderTime(b.meta)
	if !ta.IsZero() && !tb.IsZero() {
		if c := ta.Compare(tb); c != 0 {
			return c
		}
	}
	if !a.meta.at.IsZero() && !b.meta.at.IsZero() {
		if c := a.meta.at.Compare(b.meta.at); c != 0 {
			return c
		}
	}
	switch {
	case a.origIndex < b.origIndex:
		return -1
	case a.origIndex > b.origIndex:
		return 1
	default:
		return 0
	}
}

// CollectBacklog gathers queue[0] together with all eligible untried supervision siblings in
// queue[1:], sorts them chronologically so frontLocked priority promotion cannot let an older
// snapshot overwrite a newer one, compacts their signals with CompactSignals, and returns:
//   - the compacted signal list,
//   - snapshots of the absorbed sibling messages from queue[1:] in queue order,
//   - preserved BacklogMeta across the compacted messages,
//   - compaction Stats.
//
// If queue is empty or queue[0] is not eligible, CollectBacklog returns nil and zero Stats.
func CollectBacklog[M any, S any](
	queue []M,
	eligible func(M) ([]S, bool),
	itemMeta func(M) QueueItemMeta,
	signalMeta func(S) SignalMeta,
	mergeSignal func(older, newer S) S,
) ([]S, []M, BacklogMeta, Stats) {
	if len(queue) == 0 {
		return nil, nil, BacklogMeta{}, Stats{}
	}
	headSignals, ok := eligible(queue[0])
	if !ok || len(headSignals) == 0 {
		return nil, nil, BacklogMeta{}, Stats{}
	}

	items := make([]indexedBacklogItem[M, S], 0, len(queue))
	items = append(items, indexedBacklogItem[M, S]{
		origIndex: 0,
		msg:       queue[0],
		signals:   headSignals,
		meta:      itemMeta(queue[0]),
	})

	var absorbed []M
	for i := 1; i < len(queue); i++ {
		sigs, match := eligible(queue[i])
		if !match || len(sigs) == 0 {
			continue
		}
		absorbed = append(absorbed, queue[i])
		items = append(items, indexedBacklogItem[M, S]{
			origIndex: i,
			msg:       queue[i],
			signals:   sigs,
			meta:      itemMeta(queue[i]),
		})
	}

	slices.SortStableFunc(items, compareBacklogItems[M, S])

	var combined []S
	var meta BacklogMeta
	for _, it := range items {
		combined = append(combined, it.signals...)
		if !it.meta.queuedAt.IsZero() && (meta.queuedAt.IsZero() || it.meta.queuedAt.Before(meta.queuedAt)) {
			meta.queuedAt = it.meta.queuedAt
			meta.depth = it.meta.depth
		}
		if it.meta.urgent {
			dec := it.meta.decisionAt
			if dec.IsZero() {
				dec = effectiveOrderTime(it.meta)
			}
			if !dec.IsZero() && (meta.decisionAt.IsZero() || dec.Before(meta.decisionAt)) {
				meta.decisionAt = dec
			}
		}
		if !it.meta.at.IsZero() && (meta.at.IsZero() || it.meta.at.After(meta.at)) {
			meta.at = it.meta.at
		}
	}

	compacted, stats := CompactSignals(combined, signalMeta, mergeSignal)
	stats.absorbedMessages = len(absorbed)
	return compacted, absorbed, meta, stats
}

// RemoveAbsorbed verifies that every absorbed sibling snapshot still exists 1-to-1 in queue[1:]
// (preserving queue[0] and all non-absorbed entries in their exact original order) and returns
// the compacted queue. If any absorbed snapshot was concurrently modified or removed, it returns
// (nil, false) so the caller can abort safely without dropping updates.
func RemoveAbsorbed[M any](queue []M, absorbed []M, equal func(a, b M) bool) ([]M, bool) {
	if len(absorbed) == 0 {
		return slices.Clone(queue), true
	}
	if len(queue) <= len(absorbed) {
		return nil, false
	}
	matched := make([]bool, len(queue))
	for _, target := range absorbed {
		found := false
		for i := 1; i < len(queue); i++ {
			if matched[i] {
				continue
			}
			if equal(queue[i], target) {
				matched[i] = true
				found = true
				break
			}
		}
		if !found {
			return nil, false
		}
	}
	out := make([]M, 0, len(queue)-len(absorbed))
	for i, m := range queue {
		if matched[i] {
			continue
		}
		out = append(out, m)
	}
	return out, true
}
