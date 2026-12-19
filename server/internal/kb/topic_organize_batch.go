package kb

// The answers to an organizing batch (topic_organize.go): the user's confirmation and rejection of a pending one, and
// an undo of an applied one.

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// ConfirmTopicBatch is the user's yes to a pending batch that names topic slug. It applies every edit as the user's
// own write (a parent it sets is locked as the user's), all or nothing:
//   - every topic must be the one the edits were made for, with the same parent and holder (the tree fingerprint),
//     and, for one whose points the edits move, the same points (the points fingerprint); new points arriving, a
//     reworded one line or a new alias do not matter to a parent edit, and do not stop it;
//   - every edit must still apply, checked in order on the tree as the edits before it leave it; a parent is the
//     topic the edit was checked with, by slug and when it was made, never another found by that name or made again.
//
// When either fails, nothing is written and the batch turns stale, the answer naming the topics and edits that
// stopped it; the pass proposes again from what is there now. Confirming a batch the user confirmed already answers
// as the first time did, with nothing written (a confirmation a stop left is finished first: topic_organize_log.go).
// A merge proposal cannot be confirmed yet (topic_organize_merge.go).
func (e *Engine) ConfirmTopicBatch(slug string, id TopicBatchID, now time.Time) (TopicOrganizeResult, error) {
	if e.Store.ReadOnly() {
		return TopicOrganizeResult{}, ErrReadOnly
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
	done := func(res TopicOrganizeResult, err error, write bool) (TopicOrganizeResult, error) {
		if dirty || write {
			err = errors.Join(err, s.writeOrganize(l, now))
		}
		return res, err
	}
	b := l.find(id)
	switch {
	case b == nil || !b.names(slug):
		return done(TopicOrganizeResult{}, fmt.Errorf("%w: no batch %s on topic %s", ErrNotFound, id, slug), false)
	case b.State == kbwire.TopicBatchApplied && b.Applier == UserWriter:
		res := TopicOrganizeResult{Batch: id, Ops: []TopicOpResult{}}
		for _, ed := range b.Edits {
			for _, r := range plannedOps(ed.Topic, ed.TopicEdits) {
				r.Outcome, r.Detail = kbwire.TopicOpApplied, "confirmed already"
				res.Ops = append(res.Ops, r)
			}
		}
		return done(res, nil, false)
	case b.State != kbwire.TopicBatchPending:
		return done(TopicOrganizeResult{}, fmt.Errorf("%w: batch %s is %s, not pending", ErrInvalidOrganize, id, b.State), false)
	case b.merge() != nil:
		return done(TopicOrganizeResult{}, fmt.Errorf("%w: merging topics is not available yet; reject the proposal or leave it", ErrInvalidOrganize), false)
	}
	if err := l.waits(b.topics()...); err != nil {
		return done(TopicOrganizeResult{}, err, false)
	}
	res := TopicOrganizeResult{Batch: id, Ops: []TopicOpResult{}}
	stale := func(detail map[string]string) {
		res.Stale = true
		for _, ed := range b.Edits {
			for _, r := range plannedOps(ed.Topic, ed.TopicEdits) {
				r.Outcome, r.Reason, r.Detail = kbwire.TopicOpDropped, kbwire.TopicOpStale, detail[ed.Topic]
				res.Ops = append(res.Ops, r)
			}
		}
		b.State, b.Decided = kbwire.TopicBatchStale, now
	}

	// The fingerprints: the tree for every edit, the points for an edit that moves them.
	changed := map[string]bool{}
	for _, ed := range b.Edits {
		if ed.NewGroup != nil { // no topic yet: its slug, name and room are checked below, with the edits
			continue
		}
		t, ok := s.Topic(ed.Topic)
		if !ok || treeFingerprint(t) != ed.TreeFingerprint {
			changed[ed.Topic] = true
			continue
		}
		if ed.PointsFingerprint != "" {
			f, err := s.topicFile(ed.Topic)
			if err != nil {
				return done(res, err, false)
			}
			if pointsFingerprint(f.Points) != ed.PointsFingerprint {
				changed[ed.Topic] = true
			}
		}
	}
	if len(changed) > 0 {
		detail := map[string]string{}
		for _, ed := range b.Edits {
			if changed[ed.Topic] {
				detail[ed.Topic] = "changed since"
			} else {
				detail[ed.Topic] = "another topic of the batch changed since"
			}
		}
		stale(detail)
		return done(res, nil, true)
	}

	// Every edit, checked as it would apply: one that would not leaves the batch stale whole, never half confirmed.
	call := organizeCall{writer: UserWriter, now: now}
	all := s.Topics()
	parents := TopicParents(all)
	// The groups the batch makes come first, each checked as it would be made (a slug and a name nobody has now, room
	// under the topic limit), so that a parent edit after it may name it.
	groups, groupOps := map[string]*Topic{}, map[string]TopicOpResult{}
	for _, ed := range b.Edits {
		if ed.NewGroup != nil {
			r, g := e.checkNewGroup(ed.Topic, *ed.NewGroup, all, call)
			groupOps[ed.Topic] = r
			if g != nil {
				groups[ed.Topic] = g
				all = append(all, g)
			}
		}
	}
	type step struct {
		t      *Topic
		f      topicFile
		points []TopicPoint
		to     *string
		made   bool // a group of the batch: made before any parent is set
	}
	var steps []step
	failed := false
	for _, ed := range b.Edits {
		t, _ := s.Topic(ed.Topic)
		if ed.NewGroup != nil {
			if t = groups[ed.Topic]; t == nil { // dropped: nothing is made, so nothing sits anywhere
				res.Ops = append(res.Ops, groupOps[ed.Topic])
				if ed.Parent != nil {
					res.Ops = append(res.Ops, TopicOpResult{Topic: ed.Topic, Op: kbwire.TopicOpParent, Outcome: kbwire.TopicOpDropped,
						Reason: kbwire.TopicOpNoChange, Detail: "the group was not made"})
				}
				failed = true
				continue
			}
		}
		f, err := s.topicFile(ed.Topic)
		if err != nil {
			return done(res, err, false)
		}
		points, ops, _ := organizePoints(ed.Topic, f.Points, ed.TopicEdits)
		if err := samePoints(f.Points, points); err != nil {
			return done(res, err, false)
		}
		if ed.NewGroup != nil {
			ops = append([]TopicOpResult{groupOps[ed.Topic]}, ops...)
		}
		var to *string
		if ed.Parent != nil {
			r, p := e.checkParent(t, *ed.Parent, parents, all, call)
			if want := *ed.Parent; want != "" { // by slug only, and the same topic (a group of this batch is made first)
				if pt, ok := s.Topic(want); groups[want] == nil && (!ok || !ed.ParentCreated.IsZero() && !pt.Created.UTC().Equal(ed.ParentCreated)) {
					detail := want
					if ok {
						detail += ": made again since"
					}
					r, p = TopicOpResult{Topic: ed.Topic, Op: kbwire.TopicOpParent, Outcome: kbwire.TopicOpDropped,
						Reason: kbwire.TopicOpParentMissing, Detail: detail}, nil
				}
			}
			ops, to = append(ops, r), p
			if p != nil {
				if *p == "" {
					delete(parents, ed.Topic)
				} else {
					parents[ed.Topic] = *p
				}
			}
		}
		if slices.ContainsFunc(ops, func(r TopicOpResult) bool { return r.Outcome == kbwire.TopicOpDropped }) {
			failed = true
		}
		res.Ops = append(res.Ops, ops...)
		steps = append(steps, step{t, f, points, to, ed.NewGroup != nil})
	}
	if failed {
		res.Stale = true
		b.State, b.Decided = kbwire.TopicBatchStale, now
		return done(res, nil, true)
	}

	// Recorded first (applying, with the whole plan), then every group made, then every topic written, then marked applied.
	var plan []topicUndo
	for _, st := range steps {
		u := e.organizePlan(st.t, st.f, st.points, st.to, call)
		u.Group = st.made
		plan = append(plan, u)
	}
	for i := range b.Edits { // a parent that is a group of this batch is the one made now: finishing a stop checks it
		if p := b.Edits[i].Parent; p != nil && groups[*p] != nil {
			b.Edits[i].ParentCreated = groups[*p].Created.UTC()
		}
	}
	b.Inflight = &organizeInflight{Resume: kbwire.TopicBatchPending, Edits: len(b.Edits), Undo: len(b.Undo), Applier: b.Applier, Decided: b.Decided}
	b.State, b.Decided, b.Applier, b.Undo = kbwire.TopicBatchApplying, now, UserWriter, append(b.Undo, plan...)
	if err := s.writeOrganize(l, now); err != nil {
		return res, err
	}
	for _, st := range steps { // the groups first: a parent may be one
		if st.made {
			if err := e.createGroup(st.t, call); err != nil {
				return res, e.settleInflight(&l, id, now, err)
			}
		}
	}
	for _, st := range steps {
		if err := e.writeOrganized(st.t, st.f, st.points, st.to, call); err != nil {
			return res, e.settleInflight(&l, id, now, err)
		}
	}
	b = l.find(id)
	b.State, b.Inflight = kbwire.TopicBatchApplied, nil
	return res, s.writeOrganize(l, now)
}

// RejectTopicBatch is the user's no to a pending (or stale) batch that names topic slug: nothing is applied, and the
// batch is kept as rejected so passes read it and do not propose it again.
func (e *Engine) RejectTopicBatch(slug string, id TopicBatchID, now time.Time) (TopicOrganizeResult, error) {
	if e.Store.ReadOnly() {
		return TopicOrganizeResult{}, ErrReadOnly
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
	b := l.find(id)
	switch {
	case b == nil || !b.names(slug):
		err = fmt.Errorf("%w: no batch %s on topic %s", ErrNotFound, id, slug)
	case b.State != kbwire.TopicBatchPending && b.State != kbwire.TopicBatchStale:
		err = fmt.Errorf("%w: batch %s is %s, not pending", ErrInvalidOrganize, id, b.State)
	}
	if err != nil {
		if dirty {
			err = errors.Join(err, s.writeOrganize(l, now))
		}
		return TopicOrganizeResult{}, err
	}
	b.State, b.Decided = kbwire.TopicBatchRejected, now
	l.rejectMerge(b, now) // remembered apart from the batches, so it is never proposed again (topic_organize_merge.go)
	return TopicOrganizeResult{Batch: id, Ops: []TopicOpResult{}}, s.writeOrganize(l, now)
}

// UndoTopicBatch puts back what an applied batch that names topic slug changed, by the writer that applied it or the
// user, within organizeKeepFor; newest first, so a topic changed twice in one batch ends where it began. What is not
// as the batch left it is left as it is now and named (skipped): a point or parent changed again since (a later write
// wins), a topic gone or made again under the same slug, and a parent that is gone or would close a cycle now. An
// undo stopped halfway can be run again: what it put back already is then named as changed.
func (e *Engine) UndoTopicBatch(slug string, id TopicBatchID, by string, now time.Time) (TopicOrganizeResult, error) {
	if e.Store.ReadOnly() {
		return TopicOrganizeResult{}, ErrReadOnly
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
	b := l.find(id)
	switch {
	case b == nil || !b.names(slug):
		err = fmt.Errorf("%w: no batch %s on topic %s", ErrNotFound, id, slug)
	case b.State != kbwire.TopicBatchApplied:
		err = fmt.Errorf("%w: batch %s is %s, not applied", ErrInvalidOrganize, id, b.State)
	case by != UserWriter && by != b.Applier:
		err = fmt.Errorf("%w: batch %s was applied by %s", ErrInvalidOrganize, id, b.Applier)
	case now.Sub(orTime(b.Decided, b.At)) > organizeKeepFor:
		err = fmt.Errorf("%w: batch %s is older than %d days", ErrInvalidOrganize, id, int(organizeKeepFor.Hours()/24))
	default:
		err = l.waits(b.topics()...)
	}
	if err != nil {
		if dirty {
			err = errors.Join(err, s.writeOrganize(l, now))
		}
		return TopicOrganizeResult{}, err
	}
	res := TopicOrganizeResult{Batch: id, Ops: []TopicOpResult{}}
	for i := len(b.Undo) - 1; i >= 0; i-- {
		ops, err := e.putBack(b.Undo[i], i, now)
		res.Ops = append(res.Ops, ops...)
		if err != nil {
			return res, errors.Join(err, s.writeOrganize(l, now))
		}
	}
	b.State, b.Decided = kbwire.TopicBatchUndone, now
	return res, s.writeOrganize(l, now)
}

// putBack puts back one topic's part of an applied batch (u, the batch's index-th call) where the topic still holds
// what the batch wrote, and names each part it leaves. Callers hold applyMu and topicMu.
func (e *Engine) putBack(u topicUndo, index int, now time.Time) ([]TopicOpResult, error) {
	s := e.Store
	skip := func(op TopicOpKind, reason kbwire.TopicOpReason, detail string) TopicOpResult {
		return TopicOpResult{Topic: u.Topic, Op: op, Index: index, Outcome: kbwire.TopicOpSkipped, Reason: reason, Detail: detail}
	}
	t, ok := s.Topic(u.Topic)
	if !ok && u.Group { // a stop in the group's making leaves a directory that is no topic yet
		if err := e.dropHalfMadeGroup(u.Topic); err != nil {
			return nil, err
		}
	}
	switch {
	case !ok:
		return []TopicOpResult{skip(kbwire.TopicOpTopic, kbwire.TopicOpChanged, "gone")}, nil
	case !u.Created.IsZero() && !t.Created.UTC().Equal(u.Created):
		return []TopicOpResult{skip(kbwire.TopicOpTopic, kbwire.TopicOpChanged, "made again since")}, nil
	case u.Group: // made by the batch: taken away when it is empty still (topic_organize_group.go)
		return e.putBackGroup(t, u, index)
	}
	var out []TopicOpResult
	if len(u.Paths) > 0 {
		f, err := s.topicFile(u.Topic)
		if err != nil {
			return out, err
		}
		back, skipped := 0, 0
		for _, c := range u.Paths {
			j := slices.IndexFunc(f.Points, func(p TopicPoint) bool { return p.ID == c.ID })
			if j < 0 || !slices.Equal(f.Points[j].Path, c.After) {
				skipped++
				continue
			}
			f.Points[j].Path = slices.Clone(c.Before)
			back++
		}
		if back > 0 {
			if err := s.writeTopic(t, f, now); err != nil {
				return out, err
			}
		}
		r := TopicOpResult{Topic: u.Topic, Op: kbwire.TopicOpPaths, Index: index, Outcome: kbwire.TopicOpUndone,
			Detail: fmt.Sprintf("%s back, %d changed since", pointCount(back), skipped)}
		if back == 0 {
			r.Outcome, r.Reason = kbwire.TopicOpSkipped, kbwire.TopicOpChanged
		}
		out = append(out, r)
		if t2, ok := s.Topic(u.Topic); ok {
			t = t2
		}
	}
	if c := u.Parent; c != nil {
		parents := TopicParents(s.Topics())
		delete(parents, u.Topic)
		switch {
		case t.Parent != c.After || heldBy(&t.Tagging, "parent") != c.HeldAfter:
			out = append(out, skip(kbwire.TopicOpParent, kbwire.TopicOpChanged, ""))
		case c.Before != "" && !s.topicExists(c.Before):
			out = append(out, skip(kbwire.TopicOpParent, kbwire.TopicOpParentMissing, c.Before))
		case c.Before != "" && (c.Before == u.Topic || closesCycle(u.Topic, c.Before, parents)):
			out = append(out, skip(kbwire.TopicOpParent, kbwire.TopicOpParentCycle, c.Before))
		default:
			if err := s.editTopicParent(u.Topic, func(parent *string, tg *Tagging) {
				*parent = c.Before
				delete(tg.Provenance, "parent")
				tg.LockedFields = slices.DeleteFunc(tg.LockedFields, func(f string) bool { return f == "parent" })
				switch {
				case c.HeldBefore == UserWriter:
					tg.LockedFields = addUnique(tg.LockedFields, "parent")
				case c.HeldBefore != "":
					tg.LockedFields = addUnique(tg.LockedFields, "parent")
					if tg.Provenance == nil {
						tg.Provenance = map[string]Provenance{}
					}
					tg.Provenance["parent"] = Provenance{By: c.HeldBefore, At: now}
				}
				slices.Sort(tg.LockedFields)
			}); err != nil {
				return out, err
			}
			out = append(out, TopicOpResult{Topic: u.Topic, Op: kbwire.TopicOpParent, Index: index, Outcome: kbwire.TopicOpUndone})
		}
	}
	if t, ok := s.Topic(u.Topic); ok {
		e.index(KindTopic, t.Slug, t.Name, t.Tagging, t.Note, t.Updated)
	}
	return out, nil
}

// topicExists: a topic with this slug is stored.
func (s *Store) topicExists(slug string) bool {
	_, ok := s.Topic(slug)
	return ok
}
