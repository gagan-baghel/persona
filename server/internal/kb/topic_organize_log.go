package kb

// The organizing batches (topic_organize.go), topics/.organize.json: every batch's state and edits, and for an applied
// one what an undo puts back.
//
// - Recorded first: a write records its batch as applying, with the plan an undo would use, before it touches a
//   topic, and marks it applied after. A batch still applying the next time the log is read for a write was stopped
//   in between. The user's confirmation is finished: the user said yes, so what was not written yet is written, where
//   the topic is still as the confirmation found it. Any other write is put back (only where the topic still holds
//   what it wrote) and its batch returns to where it was. So a stop never leaves a change nobody can undo, nor a
//   confirmation half applied. One that cannot be settled yet (a topic it names cannot be read or written) stays
//   applying and is logged: calls on its topics wait for it, every other call goes on.
// - Kept by time: a decided batch (applied, undone, rejected, stale) goes organizeKeepFor after it was decided, which
//   is also as long as an applied one can be undone; past organizeKeepMost decided batches the oldest go first. A
//   pending or applying batch never goes on its own.
// - Bounded: a batch takes at most maxBatchEdits calls; a writer keeps at most maxPendingPerWriter batches waiting.
// - A damaged file is kept aside (.organize.json.broken-<time>), logged, and read as empty, so organizing goes on.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

const (
	organizeFile = ".organize.json"
	// organizeKeepFor: how long a decided batch is kept, and so how long an applied one can be undone (as Memory
	// dreaming's runs: memorydream/journal.go).
	organizeKeepFor = 45 * 24 * time.Hour
	// organizeKeepMost: decided batches kept at most; past it the oldest go even within organizeKeepFor.
	organizeKeepMost = 1000
	// maxBatchEdits: the calls one batch takes (a knowledge base's first grouping is one call a topic).
	maxBatchEdits = 200
	// maxPendingPerWriter: batches one writer keeps waiting for the user at once.
	maxPendingPerWriter = 50
)

// organizeLog is topics/.organize.json. Rejected are the merges the user rejected, kept apart from the batches and
// so not with them (topic_organize_merge.go). waiting is not stored: the topics of the batches a stop left applying
// that could not be settled this time, each with its batch (organizeLogRecovered).
type organizeLog struct {
	Batches  []organizeBatch `json:"batches"`
	Rejected []rejectedMerge `json:"rejected,omitempty"`
	waiting  map[string]TopicBatchID
}

// organizeBatch is a batch as stored: what kb.get shows, who applied it (the user for a confirmed one), what an undo
// puts back, and while it is being written, how to put the write back.
type organizeBatch struct {
	TopicBatch
	Applier  string            `json:"applier,omitempty"`
	Undo     []topicUndo       `json:"undo,omitempty"`
	Inflight *organizeInflight `json:"inflight,omitempty"`
}

// organizeInflight is a write in progress on a batch (state applying): the undo entries from Undo on are its plan;
// putting it back returns the batch to Resume ("": the batch goes, the call opened it) with Edits edits, Applier and
// Decided as they were. Resume pending is the user's confirmation, which is finished instead.
type organizeInflight struct {
	Resume  kbwire.TopicBatchState `json:"resume,omitempty"`
	Edits   int                    `json:"edits"`
	Undo    int                    `json:"undo"`
	Applier string                 `json:"applier,omitempty"`
	Decided time.Time              `json:"decided,omitzero"`
}

// topicUndo is what applying a batch changed on one topic, made at Created (a topic made again under the same slug is
// another, and an undo leaves it). Group: the batch made the topic, as a group (topic_organize_group.go), which an
// undo takes away when it is still empty.
type topicUndo struct {
	Topic   string        `json:"topic"`
	Created time.Time     `json:"created,omitzero"`
	Group   bool          `json:"group,omitempty"`
	Parent  *parentChange `json:"parent,omitempty"`
	Paths   []pathChange  `json:"paths,omitempty"`
}

// parentChange is a parent before and after, with who held it on each side ("" free, "user", "ext:<id>").
type parentChange struct {
	Before     string `json:"before"`
	After      string `json:"after"`
	HeldBefore string `json:"held_before,omitempty"`
	HeldAfter  string `json:"held_after,omitempty"`
}

// pathChange is one point's subtopic path before and after.
type pathChange struct {
	ID     string   `json:"id"`
	Before []string `json:"before"`
	After  []string `json:"after"`
}

func (s *Store) organizePath() string { return filepath.Join(s.Dir, KindTopic, organizeFile) }

// readOrganize reads topics/.organize.json: empty when there is none; a file that does not decode is renamed aside
// (its new name returned) and read as empty. Callers hold topicMu.
func (s *Store) readOrganize() (organizeLog, string, error) {
	raw, err := os.ReadFile(s.organizePath())
	if errors.Is(err, fs.ErrNotExist) {
		return organizeLog{}, "", nil
	}
	if err != nil {
		return organizeLog{}, "", err
	}
	var l organizeLog
	if err := json.Unmarshal(raw, &l); err != nil {
		aside := s.organizePath() + ".broken-" + strconv.FormatInt(time.Now().UnixNano(), 10)
		if rerr := os.Rename(s.organizePath(), aside); rerr != nil {
			return organizeLog{}, "", errors.Join(err, rerr)
		}
		return organizeLog{}, aside, nil
	}
	return l, "", nil
}

// readOrganizeLog is readOrganize with a damaged file logged. Callers hold topicMu.
func (e *Engine) readOrganizeLog() (organizeLog, error) {
	l, aside, err := e.Store.readOrganize()
	if aside != "" {
		e.logf("topics/%s did not decode; kept as %s, organizing goes on without its batches", organizeFile, filepath.Base(aside))
	}
	return l, err
}

// organizeLogRecovered is the log with every write a stop left applying settled: the user's confirmation finished
// (finishInflight), any other write put back (putBackInflight); dirty when that changed the log (the caller writes it).
// One that cannot be settled now stays applying and is logged, its topics in l.waiting; the next call tries it again.
// Callers hold applyMu and topicMu.
func (e *Engine) organizeLogRecovered(now time.Time) (organizeLog, bool, error) {
	l, err := e.readOrganizeLog()
	if err != nil {
		return l, false, err
	}
	dirty := false
	for i := 0; i < len(l.Batches); i++ {
		b := &l.Batches[i]
		if b.State != kbwire.TopicBatchApplying || b.Inflight == nil {
			continue
		}
		gone := false
		var err error
		switch {
		case !b.Inflight.fits(b):
			// Not what this code writes (a hand edit, another version's): what the write reached is not known, so
			// nothing is put back or finished, and the batch can no longer be confirmed or undone.
			e.logf("organizing batch %s was stopped while it was written and its record does not add up; it turns stale, its topics as they are", b.ID)
			b.State, b.Decided, b.Inflight = kbwire.TopicBatchStale, now, nil
		case b.Inflight.Resume == kbwire.TopicBatchPending:
			e.logf("organizing batch %s, which the user confirmed, was stopped while it was written; finishing it", b.ID)
			err = e.finishInflight(b, now)
		default:
			e.logf("organizing batch %s was stopped while it was written; putting it back", b.ID)
			gone, err = e.putBackInflight(b, now)
		}
		if err != nil {
			e.logf("organizing batch %s stays applying, and organizing calls on its topics wait for it: %v", b.ID, err)
			l.hold(b)
			continue
		}
		dirty = true
		if gone {
			l.Batches = slices.Delete(l.Batches, i, i+1)
			i--
		}
	}
	return l, dirty, nil
}

// fits: inf is as this code writes it, its counts within b's lists and Resume a state a write starts from.
func (inf *organizeInflight) fits(b *organizeBatch) bool {
	switch inf.Resume {
	case "", kbwire.TopicBatchPending, kbwire.TopicBatchApplied:
	default:
		return false
	}
	return inf.Edits >= 0 && inf.Edits <= len(b.Edits) && inf.Undo >= 0 && inf.Undo <= len(b.Undo)
}

// resume returns b to where its write in progress found it; gone: the write opened b, so b goes.
func (b *organizeBatch) resume() (gone bool) {
	inf := b.Inflight
	if inf.Resume == "" {
		return true
	}
	b.Edits, b.Undo = b.Edits[:inf.Edits], b.Undo[:inf.Undo]
	b.State, b.Applier, b.Decided, b.Inflight = inf.Resume, inf.Applier, inf.Decided, nil
	return false
}

// inflightPlan is the undo entries of b's write in progress (b.Inflight fits b).
func (b *organizeBatch) inflightPlan() []topicUndo {
	return b.Undo[b.Inflight.Undo:]
}

// hold puts the topics of b's write in progress in l.waiting.
func (l *organizeLog) hold(b *organizeBatch) {
	if l.waiting == nil {
		l.waiting = map[string]TopicBatchID{}
	}
	for _, u := range b.inflightPlan() {
		l.waiting[u.Topic] = b.ID
	}
}

// waits refuses a call on any of slugs while a write a stop left on it is not settled (ErrConflict): the topic may be
// half written, and settling it comes first.
func (l *organizeLog) waits(slugs ...string) error {
	for _, slug := range slugs {
		if id, ok := l.waiting[slug]; ok {
			return fmt.Errorf("%w: topic %s waits for organizing batch %s, stopped while it was written and not settled yet; try again later", ErrConflict, slug, id)
		}
	}
	return nil
}

// putBackInflight puts back the write in progress on b (its undo entries from Inflight.Undo on, newest first) and
// returns b to where it was; gone: the write opened b, so b goes. Callers hold applyMu and topicMu.
func (e *Engine) putBackInflight(b *organizeBatch, now time.Time) (gone bool, err error) {
	plan, from := b.inflightPlan(), len(b.Undo)-len(b.inflightPlan())
	for i := len(plan) - 1; i >= 0; i-- { // every topic, so one that cannot be put back leaves no other changed
		if _, perr := e.putBack(plan[i], from+i, now); perr != nil {
			err = errors.Join(err, perr)
		}
	}
	if err != nil {
		return false, err
	}
	return b.resume(), nil
}

// finishInflight finishes the user's confirmation of b that a stop left applying: the user said yes, so each part of
// its plan is written where the topic is still as the confirmation found it, and counted as written where it holds
// what the confirmation writes already (written before the stop, or set so by the user's own hand since). A part is
// left, and logged, where its topic changed otherwise, is gone or made again, or where the parent it sets is gone,
// made again or would close a cycle now. b is then applied. Every part is tried; on an error b stays applying, and the
// next try writes only what is still missing. Callers hold applyMu and topicMu.
func (e *Engine) finishInflight(b *organizeBatch, now time.Time) error {
	made := map[string]time.Time{}
	groups := map[string]TopicGroup{}
	for _, ed := range b.Edits {
		made[ed.Topic] = ed.ParentCreated
		if ed.NewGroup != nil {
			groups[ed.Topic] = *ed.NewGroup
		}
	}
	call := organizeCall{writer: UserWriter, now: now}
	var err error
	for _, u := range b.inflightPlan() { // the groups first: a parent may be one
		if u.Group {
			left, ferr := e.finishGroup(u, groups[u.Topic], call)
			for _, why := range left {
				e.logf("organizing batch %s: %s", b.ID, why)
			}
			err = errors.Join(err, ferr)
		}
	}
	parents := TopicParents(e.Store.Topics()) // with the groups in
	for _, u := range b.inflightPlan() {
		left, ferr := e.finishPart(u, made[u.Topic], parents, call)
		for _, why := range left {
			e.logf("organizing batch %s: %s", b.ID, why)
		}
		err = errors.Join(err, ferr)
	}
	if err != nil {
		return err
	}
	b.State, b.Inflight = kbwire.TopicBatchApplied, nil
	return nil
}

// finishPart writes what is missing of one topic's part u of a confirmation (finishInflight), parents being the tree
// as the parts before it left it, and parentMade when the parent it sets was made (zero: not known). It returns the
// parts it left, and why. Callers hold applyMu and topicMu.
func (e *Engine) finishPart(u topicUndo, parentMade time.Time, parents map[string]string, call organizeCall) ([]string, error) {
	s := e.Store
	t, ok := s.Topic(u.Topic)
	switch {
	case !ok:
		return []string{"left topic " + u.Topic + ": it is gone"}, nil
	case !u.Created.IsZero() && !t.Created.UTC().Equal(u.Created):
		return []string{"left topic " + u.Topic + ": it was made again since"}, nil
	}
	var left []string
	var f topicFile
	var points []TopicPoint
	if len(u.Paths) > 0 {
		var err error
		if f, err = s.topicFile(u.Topic); err != nil {
			return nil, err
		}
		points = slices.Clone(f.Points)
		changed := 0
		for _, c := range u.Paths {
			j := slices.IndexFunc(points, func(p TopicPoint) bool { return p.ID == c.ID })
			switch {
			case j >= 0 && slices.Equal(points[j].Path, c.After): // written already
			case j >= 0 && slices.Equal(points[j].Path, c.Before):
				points[j].Path = slices.Clone(c.After)
			default:
				changed++
			}
		}
		if changed > 0 {
			left = append(left, fmt.Sprintf("left %s of topic %s: changed or gone since", pointCount(changed), u.Topic))
		}
	}
	var to *string
	if c := u.Parent; c != nil {
		held := heldBy(&t.Tagging, "parent")
		var p *Topic
		if c.After != "" {
			p, _ = s.Topic(c.After)
		}
		switch {
		case t.Parent == c.After && held == c.HeldAfter: // written already
		case t.Parent != c.Before || held != c.HeldBefore:
			left = append(left, "left the parent of topic "+u.Topic+": changed since")
		case c.After != "" && p == nil:
			left = append(left, "left the parent of topic "+u.Topic+": "+c.After+" is gone")
		case c.After != "" && !parentMade.IsZero() && !p.Created.UTC().Equal(parentMade):
			left = append(left, "left the parent of topic "+u.Topic+": "+c.After+" was made again since")
		case c.After != "" && closesCycle(u.Topic, c.After, parents):
			left = append(left, "left the parent of topic "+u.Topic+": "+c.After+" would close a cycle now")
		default:
			to = &c.After
			if c.After == "" {
				delete(parents, u.Topic)
			} else {
				parents[u.Topic] = c.After
			}
		}
	}
	if err := e.writeOrganized(t, f, points, to, call); err != nil {
		return left, err
	}
	if len(u.Paths) > 0 { // summary.md follows the points even when the stop came between the two files
		if t, ok := s.Topic(u.Topic); ok {
			return left, s.writeTopicSummary(t, points)
		}
	}
	return left, nil
}

// settleInflight answers a write of batch id that failed with writeErr: it puts back what was written and records the
// batch as it was, so the caller is told it failed and nothing of it stays. When even that fails the batch stays
// applying on disk, for the next write to settle (a confirmation is then finished). Callers hold applyMu and topicMu.
func (e *Engine) settleInflight(l *organizeLog, id TopicBatchID, now time.Time, writeErr error) error {
	i := slices.IndexFunc(l.Batches, func(b organizeBatch) bool { return b.ID == id })
	if i < 0 {
		return writeErr
	}
	gone, err := e.putBackInflight(&l.Batches[i], now)
	if err != nil {
		return errors.Join(writeErr, fmt.Errorf("kb: putting back organizing batch %s: %w", id, err))
	}
	if gone {
		l.Batches = slices.Delete(l.Batches, i, i+1)
	}
	return errors.Join(writeErr, e.Store.writeOrganize(*l, now))
}

// writeOrganize writes the log back, without the decided batches past organizeKeepFor, and past organizeKeepMost
// decided ones the oldest. Callers hold topicMu.
func (s *Store) writeOrganize(l organizeLog, now time.Time) error {
	decided := func(b organizeBatch) bool {
		return b.State != kbwire.TopicBatchPending && b.State != kbwire.TopicBatchApplying
	}
	l.Batches = slices.DeleteFunc(l.Batches, func(b organizeBatch) bool {
		return decided(b) && now.Sub(orTime(b.Decided, b.At)) > organizeKeepFor
	})
	n := 0
	for _, b := range l.Batches {
		if decided(b) {
			n++
		}
	}
	if extra := n - organizeKeepMost; extra > 0 { // the batches are kept oldest first
		l.Batches = slices.DeleteFunc(l.Batches, func(b organizeBatch) bool {
			if extra > 0 && decided(b) {
				extra--
				return true
			}
			return false
		})
	}
	if l.Batches == nil {
		l.Batches = []organizeBatch{}
	}
	return writeJSON(s.organizePath(), l)
}

func (l *organizeLog) find(id TopicBatchID) *organizeBatch {
	for i := range l.Batches {
		if l.Batches[i].ID == id {
			return &l.Batches[i]
		}
	}
	return nil
}

// pendingBy is how many batches of writer wait for the user.
func (l *organizeLog) pendingBy(writer string) int {
	n := 0
	for _, b := range l.Batches {
		if b.State == kbwire.TopicBatchPending && b.By == writer {
			n++
		}
	}
	return n
}

// names: the batch has edits of topic slug, or proposes merging into it. A batch action names a topic of the batch as
// kb.update's id, so a mistyped batch id cannot reach another pass's batch unnoticed.
func (b *organizeBatch) names(slug string) bool {
	return slices.ContainsFunc(b.Edits, func(ed TopicBatchEdit) bool { return ed.Topic == slug || ed.MergeInto == slug })
}

// topics are the topics b has edits of.
func (b *organizeBatch) topics() []string {
	out := make([]string, 0, len(b.Edits))
	for _, ed := range b.Edits {
		out = append(out, ed.Topic)
	}
	return out
}

// orphaned: every topic b edits is in gone (a merge proposal: either side).
func (b *organizeBatch) orphaned(gone map[string]bool) bool {
	return !slices.ContainsFunc(b.Edits, func(ed TopicBatchEdit) bool {
		return !gone[ed.Topic] && (ed.MergeInto == "" || !gone[ed.MergeInto])
	})
}

func newBatchID(now time.Time) TopicBatchID {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return TopicBatchID("b" + now.UTC().Format("20060102T150405") + "-" + hex.EncodeToString(b[:]))
}

// orTime is a, or b when a is zero.
func orTime(a, b time.Time) time.Time {
	if a.IsZero() {
		return b
	}
	return a
}

// TopicBatches are the pending, applying, stale and rejected batches that name topic slug, oldest first: what a pass
// reads before it proposes again (kb.get's organizing).
func (e *Engine) TopicBatches(slug string) []TopicBatch {
	s := e.Store
	s.topicMu.Lock()
	defer s.topicMu.Unlock()
	l, err := e.readOrganizeLog()
	if err != nil {
		return nil
	}
	var out []TopicBatch
	for i := range l.Batches {
		b := &l.Batches[i]
		switch b.State {
		case kbwire.TopicBatchPending, kbwire.TopicBatchApplying, kbwire.TopicBatchStale, kbwire.TopicBatchRejected:
		default:
			continue
		}
		if b.names(slug) {
			out = append(out, b.TopicBatch)
		}
	}
	return out
}

// AllTopicBatches are every batch kept, newest first: the user's list (GET /api/v1/kb-organizing).
func (e *Engine) AllTopicBatches() ([]TopicBatch, error) {
	s := e.Store
	s.topicMu.Lock()
	defer s.topicMu.Unlock()
	l, err := e.readOrganizeLog()
	if err != nil {
		return nil, err
	}
	out := make([]TopicBatch, 0, len(l.Batches))
	for i := len(l.Batches) - 1; i >= 0; i-- {
		out = append(out, l.Batches[i].TopicBatch)
	}
	return out, nil
}

// topicsRemoved turns stale the pending batches every topic of which is in gone (removed topics: forgetTopicSources),
// so they stop waiting for an answer about nothing and stop taking their writer's room. Callers hold topicMu.
func (e *Engine) topicsRemoved(gone []string, now time.Time) error {
	if len(gone) == 0 {
		return nil
	}
	set := map[string]bool{}
	for _, g := range gone {
		set[g] = true
	}
	l, err := e.readOrganizeLog()
	if err != nil {
		return err
	}
	changed := false
	for i := range l.Batches {
		b := &l.Batches[i]
		if b.State == kbwire.TopicBatchPending && b.orphaned(set) {
			b.State, b.Decided, changed = kbwire.TopicBatchStale, now.UTC(), true
		}
	}
	if !changed {
		return nil
	}
	return e.Store.writeOrganize(l, now)
}
