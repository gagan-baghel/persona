package kb

// Whole-topic merges an organizing pass proposes (docs/assistant/knowledge.md "Organizing topics"): never applied
// here. A merge becomes a pending batch of its own, for the user to answer; one the user rejects is remembered apart
// from the batches (organizeLog.Rejected), so a pass is told and does not propose it again however many batches come
// after. Confirming a merge is not available until topics can be merged; until then the user can only reject one.

import (
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// The merge outcome and reasons (kbwire.TopicOpOutcome, kbwire.TopicOpReason).
const (
	TopicOpMergeInto = kbwire.TopicOpMergeInto
	TopicOpProposed  = kbwire.TopicOpProposed

	TopicOpTooManyPoints = kbwire.TopicOpTooManyPoints
	TopicOpMergeSelf     = kbwire.TopicOpMergeSelf
	TopicOpMergeMissing  = kbwire.TopicOpMergeMissing
	TopicOpRejected      = kbwire.TopicOpRejected
)

// organizeRejectedMost: rejected merges remembered at most; past it the oldest go.
const organizeRejectedMost = 1000

// rejectedMerge is a merge the user rejected: topic From into Into, in batch Batch, at At.
type rejectedMerge struct {
	From  string       `json:"from"`
	Into  string       `json:"into"`
	Batch TopicBatchID `json:"batch"`
	At    time.Time    `json:"at"`
}

// merge is b's merge edit, nil when b is not a merge proposal.
func (b *organizeBatch) merge() *TopicBatchEdit {
	for i := range b.Edits {
		if b.Edits[i].MergeInto != "" {
			return &b.Edits[i]
		}
	}
	return nil
}

// rejectMerge remembers that the user rejected b, when b is a merge proposal.
func (l *organizeLog) rejectMerge(b *organizeBatch, now time.Time) {
	m := b.merge()
	if m == nil {
		return
	}
	l.Rejected = append(l.Rejected, rejectedMerge{From: m.Topic, Into: m.MergeInto, Batch: b.ID, At: now})
	if extra := len(l.Rejected) - organizeRejectedMost; extra > 0 {
		l.Rejected = l.Rejected[extra:]
	}
}

// ProposeTopicMerge proposes merging topic slug into the topic into names, from writer (an extension or the
// pipeline): checked (checkMerge), and on o.DryRun only answered; otherwise kept as a pending batch of its own for the
// user. o.ExpectedFingerprint is required as for OrganizeTopic; a merge goes alone, with only o.Why besides.
func (e *Engine) ProposeTopicMerge(slug, into string, o TopicOrganize, writer string, now time.Time) (TopicOrganizeResult, error) {
	switch {
	case e.Store.ReadOnly():
		return TopicOrganizeResult{}, ErrReadOnly
	case writer == "" || writer == UserWriter:
		return TopicOrganizeResult{}, fmt.Errorf("%w: the user merges topics by hand, not through a proposal", ErrInvalidOrganize)
	case o.Parent != nil || len(o.MovePoints)+len(o.RenamePath)+len(o.FoldPath) > 0 || o.Pending || o.Batch != "" ||
		o.ConfirmBatch != "" || o.RejectBatch != "" || o.UndoBatch != "":
		return TopicOrganizeResult{}, fmt.Errorf("%w: a merge goes alone", ErrInvalidOrganize)
	case strings.TrimSpace(o.ExpectedFingerprint) == "":
		return TopicOrganizeResult{}, fmt.Errorf("%w: expected_fingerprint (the topic's fingerprint from kb.get) is required", ErrInvalidOrganize)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	s := e.Store
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	s.topicMu.Lock()
	defer s.topicMu.Unlock()
	l, dirty, err := e.organizeLogRecovered(now)
	if err != nil {
		return TopicOrganizeResult{}, err
	}
	done := func(res TopicOrganizeResult, err error) (TopicOrganizeResult, error) {
		if dirty {
			if werr := s.writeOrganize(l, now); werr != nil && err == nil {
				err = werr
			}
		}
		return res, err
	}
	t, ok := s.Topic(slug)
	if !ok {
		return done(TopicOrganizeResult{}, ErrNotFound)
	}
	if err := l.waits(t.Slug); err != nil {
		return done(TopicOrganizeResult{}, err)
	}
	f, err := s.topicFile(t.Slug)
	if err != nil {
		return done(TopicOrganizeResult{}, err)
	}
	res := TopicOrganizeResult{DryRun: o.DryRun, Ops: []TopicOpResult{}}
	fp := organizeFingerprint(t, f.Points)
	if strings.TrimSpace(o.ExpectedFingerprint) != fp {
		res.Stale = true
		res.Ops = append(res.Ops, TopicOpResult{Topic: t.Slug, Op: TopicOpMergeInto, Outcome: kbwire.TopicOpDropped, Reason: kbwire.TopicOpStale})
		return done(res, nil)
	}
	r, target := e.checkMerge(t, len(f.Points), into, s.Topics(), l, o.Why)
	res.Ops, res.Fingerprint = append(res.Ops, r), fp
	if o.DryRun || target == "" {
		return done(res, nil)
	}
	if n := l.pendingBy(writer); n >= maxPendingPerWriter {
		return done(TopicOrganizeResult{}, fmt.Errorf("%w: %d batches of this writer wait for the user already (at most %d)", ErrInvalidOrganize, n, maxPendingPerWriter))
	}
	id := newBatchID(now)
	l.Batches = append(l.Batches, organizeBatch{TopicBatch: TopicBatch{ID: id, By: writer, At: now, Why: oneLine(o.Why),
		State: kbwire.TopicBatchPending, Edits: []TopicBatchEdit{{Topic: t.Slug, TreeFingerprint: treeFingerprint(t), MergeInto: target}}}})
	if flags := res.Ops[0].Detail; flags != "" {
		res.Ops[0].Detail = string(id) + " (" + flags + ")"
	} else {
		res.Ops[0].Detail = string(id)
	}
	res.Batch = id
	return res, s.writeOrganize(l, now)
}

// checkMerge checks a merge of topic t (n points) into the topic mergeInto names: it exists and is another topic, both
// together stay within maxTopicPoints, and the same merge is neither waiting already nor rejected before. A merge that
// passes is proposed, never applied; the detail flags what the user should know (confirmed facts, held fields, a
// doubtful reason: dedupe.go's hedged, flagged rather than refused, as the user answers it anyway).
func (e *Engine) checkMerge(t *Topic, n int, mergeInto string, all []*Topic, l organizeLog, why string) (TopicOpResult, string) {
	r := TopicOpResult{Topic: t.Slug, Op: TopicOpMergeInto, Outcome: kbwire.TopicOpProposed}
	drop := func(reason kbwire.TopicOpReason, detail string) (TopicOpResult, string) {
		r.Outcome, r.Reason, r.Detail = kbwire.TopicOpDropped, reason, detail
		return r, ""
	}
	want := strings.TrimSpace(mergeInto)
	into := e.resolveTopic(want, all)
	switch {
	case into == nil:
		return drop(kbwire.TopicOpMergeMissing, clipRunes(want, 80))
	case into.Slug == t.Slug:
		return drop(kbwire.TopicOpMergeSelf, "")
	case n+into.Points > maxTopicPoints:
		return drop(kbwire.TopicOpTooManyPoints, fmt.Sprintf("%d points together, at most %d: set a parent instead", n+into.Points, maxTopicPoints))
	}
	for _, rj := range l.Rejected {
		if rj.From == t.Slug && rj.Into == into.Slug {
			return drop(kbwire.TopicOpRejected, "rejected: "+string(rj.Batch))
		}
	}
	for i := range l.Batches {
		b := &l.Batches[i]
		if m := b.merge(); m != nil && m.Topic == t.Slug && m.MergeInto == into.Slug && b.State == kbwire.TopicBatchPending {
			return drop(kbwire.TopicOpNoChange, "already proposed: "+string(b.ID))
		}
	}
	var flags []string
	if t.Pinned != "" || into.Pinned != "" {
		flags = append(flags, "confirmed facts")
	}
	if len(t.LockedFields) > 0 || t.Locked {
		flags = append(flags, "held fields")
	}
	if len(normalizeSensitiveCategories(t.SensitiveCategories)) > 0 || len(normalizeSensitiveCategories(into.SensitiveCategories)) > 0 {
		flags = append(flags, "sensitive categories")
	}
	if hedged(why) {
		flags = append(flags, "doubtful reason")
	}
	r.Detail = strings.Join(flags, ", ")
	return r, into.Slug
}
