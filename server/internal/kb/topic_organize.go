package kb

// Organizing topics (docs/assistant/knowledge.md "Organizing topics"): the one way an organizing pass (the built-in
// pipeline, or an extension over kb.update) changes the topics' tree and a topic's subtopics. A call names one topic
// and carries its edits (kbwire.TopicEdits: a parent, points moved to a subtopic, a subtopic renamed or folded into the
// level above) and the topic's fingerprint as the pass read it. The engine checks every edit on its own and drops the
// ones that fail, with the reason; refuses the whole call when the topic changed since the fingerprint (a pass's edits
// made against an older tree can pass every check and still undo what happened since); never loses or changes a point
// (only paths move); and records what it changed in a batch, which an undo puts back. A pass may also keep its edits
// pending for the user to confirm once (the first grouping of a knowledge base): confirming applies them as the
// user's own write, so the parents it sets are locked as the user's (locked_fields "parent", as PUT parent does) and
// later passes can only propose changing them.
//
// Who may write what follows "Who holds a field" (attribution.go): a parent the user or another extension holds is
// not changed (the edit is dropped as held); an extension's parent is held by it unless it writes with lock: false;
// the pipeline writes only a free parent and holds nothing. The points belong to the curation (topics.go): nobody holds
// a point's path, so the subtopic edits have no holder to check.
//
// A pass may also make a topic: a group with a name and one line and no points, for topics to sit under (new_group,
// topic_organize_group.go), in a call of its own or in a pending batch ahead of the parent edits that name it.
//
// On disk: topics/.organize.json holds the batches (topic_organize_log.go). Every write is recorded there first, with
// what an undo puts back, and only then made (applying), so a stop in between is settled the next time: the user's
// confirmation finished, any other write put back.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/kbwire"
)

type (
	TopicPointID        = kbwire.TopicPointID
	TopicBatchID        = kbwire.TopicBatchID
	TopicEdits          = kbwire.TopicEdits
	TopicMove           = kbwire.TopicMove
	TopicRename         = kbwire.TopicRename
	TopicFold           = kbwire.TopicFold
	TopicOrganize       = kbwire.TopicOrganize
	TopicOrganizeResult = kbwire.TopicOrganizeResult
	TopicOpResult       = kbwire.TopicOpResult
	TopicOpKind         = kbwire.TopicOpKind
	TopicOpOutcome      = kbwire.TopicOpOutcome
	TopicOpReason       = kbwire.TopicOpReason
	TopicHint           = kbwire.TopicHint
	TopicBatch          = kbwire.TopicBatch
	TopicBatchEdit      = kbwire.TopicBatchEdit
)

// The outcomes (kbwire.TopicOpOutcome) and reasons (kbwire.TopicOpReason) an edit's answer uses.
const (
	TopicOpParent = kbwire.TopicOpParent

	TopicOpApplied = kbwire.TopicOpApplied
	TopicOpDropped = kbwire.TopicOpDropped
	TopicOpPending = kbwire.TopicOpPending
	TopicOpUndone  = kbwire.TopicOpUndone
	TopicOpSkipped = kbwire.TopicOpSkipped

	TopicOpPointNotFound = kbwire.TopicOpPointNotFound
	TopicOpPathNotFound  = kbwire.TopicOpPathNotFound
	TopicOpBadPath       = kbwire.TopicOpBadPath
	TopicOpBadName       = kbwire.TopicOpBadName
	TopicOpNoChange      = kbwire.TopicOpNoChange
	TopicOpParentSelf    = kbwire.TopicOpParentSelf
	TopicOpParentCycle   = kbwire.TopicOpParentCycle
	TopicOpParentMissing = kbwire.TopicOpParentMissing
	TopicOpHeld          = kbwire.TopicOpHeld
	TopicOpStale         = kbwire.TopicOpStale
	TopicOpChanged       = kbwire.TopicOpChanged
)

// PipelineWriter names the built-in pipeline as the writer of an organizing batch.
const PipelineWriter = "persona"

// The batch actions the user's route takes: a topic's organizing batch, PUT /api/v1/kb/topics/{id}/organizing.
const (
	TopicBatchConfirm = "confirm"
	TopicBatchReject  = "reject"
	TopicBatchUndo    = "undo"
)

// ErrInvalidOrganize: an organizing call the engine cannot take as asked (invalid_params over RPC).
var ErrInvalidOrganize = errors.New("invalid organizing call")

const (
	// maxTopicEdits: the edits one call may carry.
	maxTopicEdits = 60
	// The soft limits the hints name (kbwire.TopicHintCode).
	hintDirectPoints   = 30
	hintChildren       = 12
	hintSmallPoints    = 2
	hintSmallTopicSize = 20
)

func fingerprintOf(v any) string {
	raw, _ := json.Marshal(v)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

// treeFingerprint is a topic's place in the tree: which topic it is (its slug and when it was made, so one made again
// under the same slug is another), its parent and who holds the parent. A pending parent edit is checked against it.
func treeFingerprint(t *Topic) string {
	return fingerprintOf(struct {
		Slug    string    `json:"slug"`
		Created time.Time `json:"created"`
		Parent  string    `json:"parent"`
		Held    string    `json:"held"`
	}{t.Slug, t.Created.UTC(), t.Parent, heldBy(&t.Tagging, "parent")})
}

// pointsFingerprint is a topic's points as a pass arranges them: ids, paths, kinds and texts. A pending edit that moves
// points is checked against it too. Pending candidates are left out: the distill step files them all the time without
// changing the points a pass arranged.
func pointsFingerprint(points []TopicPoint) string {
	type point struct {
		ID   string   `json:"i"`
		Path []string `json:"p"`
		Kind string   `json:"k"`
		Text string   `json:"t"`
	}
	out := make([]point, 0, len(points))
	for _, p := range points {
		path := p.Path
		if len(path) == 0 {
			path = nil
		}
		out = append(out, point{p.ID, path, p.Kind, p.Text})
	}
	return fingerprintOf(out)
}

// organizeFingerprint is what an organizing pass read of a topic, the expected_fingerprint of a call: its tree and
// points fingerprints, and its name, one line, aliases and pinned facts.
func organizeFingerprint(t *Topic, points []TopicPoint) string {
	return fingerprintOf(struct {
		Tree    string   `json:"tree"`
		Points  string   `json:"points"`
		Name    string   `json:"name"`
		Note    string   `json:"note"`
		Aliases []string `json:"aliases"`
		Pinned  string   `json:"pinned"`
	}{treeFingerprint(t), pointsFingerprint(points), t.Name, t.Note, t.Aliases, t.Pinned})
}

// organizeCall is one call's settings.
type organizeCall struct {
	writer  string
	lock    bool // an extension's parent is held by it (kb.update's lock, default true)
	dryRun  bool
	pending bool
	now     time.Time
}

// OrganizeTopic takes one topic's organizing edits from writer (ExtensionWriter(id) or PipelineWriter; the user's
// come through ConfirmTopicBatch). lock is kb.update's lock (unset is true). It answers with every edit's outcome; it
// refuses the call whole, writing nothing, when o.ExpectedFingerprint is not the topic's fingerprint now (Stale). A call
// that makes the topic as a group (o.NewGroup) has no fingerprint, the topic not being there yet.
func (e *Engine) OrganizeTopic(slug string, o TopicOrganize, writer string, lock bool, now time.Time) (TopicOrganizeResult, error) {
	if o.NewGroup != nil { // the topic does not exist yet: no fingerprint, no subtopic edits (topic_organize_group.go)
		return e.organizeNewGroup(slug, o, writer, lock, now)
	}
	switch {
	case e.Store.ReadOnly():
		return TopicOrganizeResult{}, ErrReadOnly
	case writer == "" || writer == UserWriter:
		return TopicOrganizeResult{}, fmt.Errorf("%w: the user's edits come through confirm_batch", ErrInvalidOrganize)
	case o.ConfirmBatch != "" || o.RejectBatch != "" || o.UndoBatch != "":
		return TopicOrganizeResult{}, fmt.Errorf("%w: a batch action goes alone", ErrInvalidOrganize)
	case strings.TrimSpace(o.ExpectedFingerprint) == "":
		return TopicOrganizeResult{}, fmt.Errorf("%w: expected_fingerprint (the topic's fingerprint from kb.get) is required", ErrInvalidOrganize)
	case o.Parent == nil && len(o.MovePoints)+len(o.RenamePath)+len(o.FoldPath) == 0:
		return TopicOrganizeResult{}, fmt.Errorf("%w: no edits", ErrInvalidOrganize)
	case len(o.MovePoints)+len(o.RenamePath)+len(o.FoldPath) > maxTopicEdits:
		return TopicOrganizeResult{}, fmt.Errorf("%w: at most %d subtopic edits a call", ErrInvalidOrganize, maxTopicEdits)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	call := organizeCall{writer: writer, lock: lock && writer != PipelineWriter, dryRun: o.DryRun, pending: o.Pending, now: now.UTC()}
	s := e.Store
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	s.topicMu.Lock()
	defer s.topicMu.Unlock()
	l, dirty, err := e.organizeLogRecovered(call.now)
	if err != nil {
		return TopicOrganizeResult{}, err
	}
	done := func(res TopicOrganizeResult, err error) (TopicOrganizeResult, error) {
		if dirty { // a stopped write was settled, or a batch kept: on disk even when this call writes nothing else
			err = errors.Join(err, s.writeOrganize(l, call.now))
		}
		return res, err
	}
	t, ok := s.Topic(slug)
	if !ok {
		return done(TopicOrganizeResult{}, ErrNotFound)
	}
	slug = t.Slug
	if err := l.waits(slug); err != nil {
		return done(TopicOrganizeResult{}, err)
	}
	f, err := s.topicFile(slug)
	if err != nil {
		return done(TopicOrganizeResult{}, err)
	}
	fp := organizeFingerprint(t, f.Points)
	res := TopicOrganizeResult{DryRun: o.DryRun, Ops: []TopicOpResult{}}
	if strings.TrimSpace(o.ExpectedFingerprint) != fp {
		// No fingerprint goes back: a caller must read the topic again, not send its edits again unseen.
		res.Stale = true
		for _, r := range plannedOps(slug, o.TopicEdits) {
			r.Outcome, r.Reason = kbwire.TopicOpDropped, kbwire.TopicOpStale
			res.Ops = append(res.Ops, r)
		}
		return done(res, nil)
	}
	var join *organizeBatch
	if o.Batch != "" {
		join = l.find(o.Batch)
		want := kbwire.TopicBatchApplied
		if o.Pending {
			want = kbwire.TopicBatchPending
		}
		switch {
		case join == nil || join.By != writer || join.State != want ||
			want == kbwire.TopicBatchApplied && join.Applier != writer: // a batch the user confirmed is the user's now
			return done(TopicOrganizeResult{}, fmt.Errorf("%w: batch %s is not an open %s batch of this writer", ErrInvalidOrganize, o.Batch, want))
		case len(join.Edits) >= maxBatchEdits:
			return done(TopicOrganizeResult{}, fmt.Errorf("%w: batch %s holds %d calls already, the most a batch takes: open a new one", ErrInvalidOrganize, o.Batch, maxBatchEdits))
		case o.Pending && slices.ContainsFunc(join.Edits, func(ed TopicBatchEdit) bool { return ed.Topic == slug }):
			// Every edit of a pending batch is checked against the topic as it was; a second call would be checked
			// without the first one's edits and confirmed on top of them.
			return done(TopicOrganizeResult{}, fmt.Errorf("%w: batch %s already holds edits of %s: send a topic's edits in one call", ErrInvalidOrganize, o.Batch, slug))
		}
	}
	all := s.Topics()
	if join != nil && o.Pending { // the groups a pending batch makes are there for a parent to name
		all = append(all, batchGroups(join, call)...)
	}
	parents := TopicParents(all)
	if join != nil && o.Pending { // a pending batch's earlier parents count for its cycles
		for _, ed := range join.Edits {
			if ed.Parent != nil {
				if *ed.Parent == "" {
					delete(parents, ed.Topic)
				} else {
					parents[ed.Topic] = *ed.Parent
				}
			}
		}
	}
	beforeHints := organizeHints(slug, f.Points, parents, all)

	// The subtopic edits, then the parent.
	points, ops, kept := organizePoints(slug, f.Points, o.TopicEdits)
	if err := samePoints(f.Points, points); err != nil {
		return done(TopicOrganizeResult{}, err)
	}
	res.Ops = append(res.Ops, ops...)
	var parentTo *string
	if o.Parent != nil {
		r, to := e.checkParent(t, *o.Parent, parents, all, call)
		res.Ops = append(res.Ops, r)
		if to != nil {
			parentTo, kept.Parent = to, to
			if *to == "" {
				delete(parents, slug)
			} else {
				parents[slug] = *to
			}
		}
	}
	moves := len(kept.MovePoints)+len(kept.RenamePath)+len(kept.FoldPath) > 0
	for _, h := range organizeHints(slug, points, parents, all) {
		if !slices.ContainsFunc(beforeHints, func(b TopicHint) bool { return sameHint(b, h) }) {
			res.Hints = append(res.Hints, h)
		}
	}
	if call.pending {
		for i := range res.Ops {
			if res.Ops[i].Outcome == kbwire.TopicOpApplied {
				res.Ops[i].Outcome = kbwire.TopicOpPending
			}
		}
	}
	res.Fingerprint = fp
	if call.dryRun || !moves && parentTo == nil {
		return done(res, nil)
	}
	edit := TopicBatchEdit{Topic: slug, TreeFingerprint: treeFingerprint(t), TopicEdits: kept}
	if moves {
		edit.PointsFingerprint = pointsFingerprint(f.Points)
	}
	if parentTo != nil && *parentTo != "" {
		if i := slices.IndexFunc(all, func(x *Topic) bool { return x.Slug == *parentTo }); i >= 0 {
			edit.ParentCreated = all[i].Created.UTC()
		}
	}
	if call.pending {
		if join == nil {
			if n := l.pendingBy(writer); n >= maxPendingPerWriter {
				return done(TopicOrganizeResult{}, fmt.Errorf("%w: %d batches of this writer wait for the user already (at most %d)", ErrInvalidOrganize, n, maxPendingPerWriter))
			}
			l.Batches = append(l.Batches, organizeBatch{TopicBatch: TopicBatch{ID: newBatchID(now), By: writer, At: call.now,
				Why: oneLine(o.Why), State: kbwire.TopicBatchPending}})
			join = &l.Batches[len(l.Batches)-1]
		}
		join.Edits = append(join.Edits, edit)
		res.Batch = join.ID
		dirty = true
		return done(res, nil)
	}

	// Applied now: recorded first (applying, with what puts it back), then written, then marked applied.
	plan := e.organizePlan(t, f, points, parentTo, call)
	if join == nil {
		l.Batches = append(l.Batches, organizeBatch{TopicBatch: TopicBatch{ID: newBatchID(now), By: writer, At: call.now,
			Why: oneLine(o.Why), State: kbwire.TopicBatchApplied}, Applier: writer})
		join = &l.Batches[len(l.Batches)-1]
		join.Inflight = &organizeInflight{} // Resume "": the batch goes when the write is put back
	} else {
		join.Inflight = &organizeInflight{Resume: join.State, Edits: len(join.Edits), Undo: len(join.Undo), Applier: join.Applier, Decided: join.Decided}
	}
	id := join.ID
	join.Edits, join.Undo = append(join.Edits, edit), append(join.Undo, plan)
	join.State, join.Decided = kbwire.TopicBatchApplying, call.now
	if err := s.writeOrganize(l, call.now); err != nil {
		return res, err
	}
	dirty = false
	if err := e.writeOrganized(t, f, points, parentTo, call); err != nil {
		return res, e.settleInflight(&l, id, call.now, err)
	}
	b := l.find(id)
	b.State, b.Inflight = kbwire.TopicBatchApplied, nil
	res.Batch = id
	if t, ok := s.Topic(slug); ok {
		if f, err := s.topicFile(slug); err == nil {
			res.Fingerprint = organizeFingerprint(t, f.Points)
		}
	}
	return res, s.writeOrganize(l, call.now)
}

// plannedOps names every edit a call carries, in the order it is checked, without an outcome.
func plannedOps(slug string, ed TopicEdits) []TopicOpResult {
	var out []TopicOpResult
	add := func(op TopicOpKind, n int) {
		for i := range n {
			out = append(out, TopicOpResult{Topic: slug, Op: op, Index: i})
		}
	}
	if ed.NewGroup != nil {
		add(kbwire.TopicOpNewGroup, 1)
	}
	add(kbwire.TopicOpMovePoints, len(ed.MovePoints))
	add(kbwire.TopicOpRenamePath, len(ed.RenamePath))
	add(kbwire.TopicOpFoldPath, len(ed.FoldPath))
	if ed.Parent != nil {
		add(kbwire.TopicOpParent, 1)
	}
	return out
}

// checkTopicPath is a subtopic path as an edit gives it: every level trimmed, none empty or past topicPathRunes, all of
// them within topicPathTotalRunes. It refuses rather than clips: a path the pass did not write is not the one it meant.
func checkTopicPath(path []string) ([]string, string) {
	out := make([]string, 0, len(path))
	total := 0
	for _, x := range path {
		x = strings.Join(strings.Fields(x), " ")
		n := utf8.RuneCountInString(x)
		switch {
		case x == "":
			return nil, "an empty level"
		case n > topicPathRunes:
			return nil, fmt.Sprintf("a level over %d characters", topicPathRunes)
		}
		if total += n; total > topicPathTotalRunes {
			return nil, fmt.Sprintf("over %d characters in all", topicPathTotalRunes)
		}
		out = append(out, x)
	}
	return out, ""
}

func pathRunes(path []string) int {
	n := 0
	for _, x := range path {
		n += utf8.RuneCountInString(x)
	}
	return n
}

func underPath(p, prefix []string) bool {
	return len(p) >= len(prefix) && slices.Equal(p[:len(prefix)], prefix)
}

// clipIDs names at most five ids, each clipped, for an edit's detail.
func clipIDs(ids []string) string {
	var out []string
	for i, id := range ids {
		if i == 5 {
			out = append(out, fmt.Sprintf("+%d more", len(ids)-5))
			break
		}
		out = append(out, clipRunes(id, 40))
	}
	return strings.Join(out, ", ")
}

// organizePoints applies the subtopic edits to a copy of points in order (moves, renames, folds), each checked against
// the points as the edits before it left them. It returns the points, every edit's outcome, and the edits that applied.
func organizePoints(slug string, points []TopicPoint, ed TopicEdits) ([]TopicPoint, []TopicOpResult, TopicEdits) {
	out := slices.Clone(points)
	for i := range out {
		out[i].Path = slices.Clone(out[i].Path)
	}
	var res []TopicOpResult
	var kept TopicEdits
	result := func(op TopicOpKind, i int) *TopicOpResult {
		res = append(res, TopicOpResult{Topic: slug, Op: op, Index: i, Outcome: kbwire.TopicOpApplied})
		return &res[len(res)-1]
	}
	drop := func(r *TopicOpResult, reason kbwire.TopicOpReason, detail string) {
		r.Outcome, r.Reason, r.Detail = kbwire.TopicOpDropped, reason, detail
	}
	held := func(prefix []string) int {
		n := 0
		for _, p := range out {
			if underPath(p.Path, prefix) {
				n++
			}
		}
		return n
	}
	for i, m := range ed.MovePoints {
		r := result(kbwire.TopicOpMovePoints, i)
		to, bad := checkTopicPath(m.To)
		if bad != "" {
			drop(r, kbwire.TopicOpBadPath, bad)
			continue
		}
		if len(m.IDs) == 0 {
			drop(r, kbwire.TopicOpPointNotFound, "ids is empty")
			continue
		}
		var missing []string
		want := map[string]bool{}
		for _, id := range m.IDs {
			if !slices.ContainsFunc(out, func(p TopicPoint) bool { return p.ID == string(id) }) {
				missing = append(missing, string(id))
			}
			want[string(id)] = true
		}
		if len(missing) > 0 { // one unknown id refuses the edit: a pass that names a point it does not have read wrongly
			drop(r, kbwire.TopicOpPointNotFound, clipIDs(missing))
			continue
		}
		moved := 0
		for j := range out {
			if want[out[j].ID] && !slices.Equal(out[j].Path, to) {
				out[j].Path = slices.Clone(to)
				moved++
			}
		}
		if moved == 0 {
			drop(r, kbwire.TopicOpNoChange, "already there")
			continue
		}
		if len(to) > SuggestedTreeDepth {
			r.Detail = fmt.Sprintf("%d levels deep", len(to))
		}
		kept.MovePoints = append(kept.MovePoints, kbwire.TopicMove{IDs: m.IDs, To: to})
	}
	for i, rn := range ed.RenamePath {
		r := result(kbwire.TopicOpRenamePath, i)
		from, bad := checkTopicPath(rn.Path)
		if bad == "" && len(from) == 0 {
			bad = "the topic itself has no name to change here"
		}
		if bad != "" {
			drop(r, kbwire.TopicOpBadPath, bad)
			continue
		}
		name, badName := checkTopicPath([]string{rn.Name})
		if badName != "" {
			drop(r, kbwire.TopicOpBadName, badName)
			continue
		}
		if name[0] == from[len(from)-1] {
			drop(r, kbwire.TopicOpNoChange, "same name")
			continue
		}
		if held(from) == 0 {
			drop(r, kbwire.TopicOpPathNotFound, strings.Join(from, " / "))
			continue
		}
		to := append(slices.Clone(from[:len(from)-1]), name[0])
		// Every point that moves along keeps its whole path within topicPathTotalRunes: a longer name higher up makes
		// every path below it longer.
		grow := utf8.RuneCountInString(name[0]) - utf8.RuneCountInString(from[len(from)-1])
		if slices.ContainsFunc(out, func(p TopicPoint) bool {
			return underPath(p.Path, from) && pathRunes(p.Path)+grow > topicPathTotalRunes
		}) {
			drop(r, kbwire.TopicOpBadPath, fmt.Sprintf("a point's path would be over %d characters in all", topicPathTotalRunes))
			continue
		}
		if held(to) > 0 {
			r.Detail = "joined the subtopic that already had this name"
		}
		for j := range out {
			if underPath(out[j].Path, from) {
				out[j].Path = append(slices.Clone(to), out[j].Path[len(from):]...)
			}
		}
		kept.RenamePath = append(kept.RenamePath, kbwire.TopicRename{Path: from, Name: name[0]})
	}
	for i, fd := range ed.FoldPath {
		r := result(kbwire.TopicOpFoldPath, i)
		path, bad := checkTopicPath(fd.Path)
		if bad == "" && len(path) == 0 {
			bad = "the topic itself has no level above it"
		}
		if bad != "" {
			drop(r, kbwire.TopicOpBadPath, bad)
			continue
		}
		n := held(path)
		if n == 0 {
			drop(r, kbwire.TopicOpPathNotFound, strings.Join(path, " / "))
			continue
		}
		for j := range out {
			if underPath(out[j].Path, path) {
				out[j].Path = append(slices.Clone(path[:len(path)-1]), out[j].Path[len(path):]...)
			}
		}
		r.Detail = pointCount(n) + " up one level"
		kept.FoldPath = append(kept.FoldPath, kbwire.TopicFold{Path: path})
	}
	return out, res, kept
}

// samePoints holds the one rule no edit may break: the same points, in the same order, each the same but for its
// path. A difference is a defect in the edits above, never written.
func samePoints(before, after []TopicPoint) error {
	if len(before) != len(after) {
		return fmt.Errorf("kb: organizing would change a topic's %d points to %d", len(before), len(after))
	}
	for i := range before {
		a, b := before[i], after[i]
		a.Path, b.Path = nil, nil
		ja, _ := json.Marshal(a)
		jb, _ := json.Marshal(b)
		if string(ja) != string(jb) {
			return fmt.Errorf("kb: organizing would change point %s beyond its path", before[i].ID)
		}
	}
	return nil
}

// resolveTopic finds the topic want names, by slug, else by name or alias; nil when none does.
func (e *Engine) resolveTopic(want string, all []*Topic) *Topic {
	for _, x := range all {
		if x.Slug == want {
			return x
		}
	}
	return e.Store.findTopic(want, all)
}

// closesCycle: putting topic slug under parent closes a cycle in parents (the tree as the caller sees it).
func closesCycle(slug, parent string, parents map[string]string) bool {
	for at, seen := parent, map[string]bool{}; at != "" && !seen[at]; at = parents[at] {
		seen[at] = true
		if at == slug {
			return true
		}
	}
	return false
}

// checkParent checks a parent edit of topic t against parents (the tree as the call sees it): the topic named (by slug,
// else name or alias) exists and is not t or below it, the parent changes, and writer may write it (attribution.go;
// the user takes over any holder, and a pending edit is the user's to confirm, so only the rest is checked). It
// returns the slug to set, or nil.
func (e *Engine) checkParent(t *Topic, want string, parents map[string]string, all []*Topic, call organizeCall) (TopicOpResult, *string) {
	r := TopicOpResult{Topic: t.Slug, Op: kbwire.TopicOpParent, Outcome: kbwire.TopicOpApplied}
	drop := func(reason kbwire.TopicOpReason, detail string) (TopicOpResult, *string) {
		r.Outcome, r.Reason, r.Detail = kbwire.TopicOpDropped, reason, detail
		return r, nil
	}
	want = strings.TrimSpace(want)
	to := ""
	if want != "" {
		p := e.resolveTopic(want, all)
		switch {
		case p == nil:
			return drop(kbwire.TopicOpParentMissing, clipRunes(want, 80))
		case p.Slug == t.Slug:
			return drop(kbwire.TopicOpParentSelf, "")
		case closesCycle(t.Slug, p.Slug, parents):
			return drop(kbwire.TopicOpParentCycle, p.Slug)
		}
		to = p.Slug
	}
	if strings.TrimSpace(t.Parent) == to {
		return drop(kbwire.TopicOpNoChange, "already there")
	}
	if holder := heldBy(&t.Tagging, "parent"); !call.pending && call.writer != UserWriter && holder != "" && holder != call.writer {
		return drop(kbwire.TopicOpHeld, holder)
	}
	return r, &to
}

// holdParent is what writing a parent as call.writer does to its lock and provenance: the user's locks it as the
// user's (as PUT parent does); an extension's with lock locks it as the extension's; lock: false and the pipeline
// change neither.
func holdParent(tg *Tagging, call organizeCall) {
	switch {
	case call.writer == UserWriter:
		tg.LockedFields = addUnique(tg.LockedFields, "parent")
		delete(tg.Provenance, "parent")
	case call.lock:
		tg.LockedFields = addUnique(tg.LockedFields, "parent")
		if tg.Provenance == nil {
			tg.Provenance = map[string]Provenance{}
		}
		tg.Provenance["parent"] = Provenance{By: call.writer, At: call.now}
	}
	slices.Sort(tg.LockedFields)
}

// organizePlan is what writing points and a parent (to, when set) on topic t changes, as an undo puts it back, worked
// out before anything is written.
func (e *Engine) organizePlan(t *Topic, f topicFile, points []TopicPoint, to *string, call organizeCall) topicUndo {
	plan := topicUndo{Topic: t.Slug, Created: t.Created.UTC()}
	for i := range f.Points {
		if !slices.Equal(f.Points[i].Path, points[i].Path) {
			plan.Paths = append(plan.Paths, pathChange{ID: points[i].ID, Before: f.Points[i].Path, After: points[i].Path})
		}
	}
	if to != nil {
		after := Tagging{LockedFields: slices.Clone(t.LockedFields), Provenance: map[string]Provenance{}}
		for k, v := range t.Provenance {
			after.Provenance[k] = v
		}
		holdParent(&after, call)
		plan.Parent = &parentChange{Before: t.Parent, After: *to, HeldBefore: heldBy(&t.Tagging, "parent"), HeldAfter: heldBy(&after, "parent")}
	}
	return plan
}

// writeOrganized writes topic t's organized points (when they changed) and its parent (to, when set) as call.writer.
// The caller holds applyMu and topicMu.
func (e *Engine) writeOrganized(t *Topic, f topicFile, points []TopicPoint, to *string, call organizeCall) error {
	s := e.Store
	if slices.ContainsFunc(points, func(p TopicPoint) bool {
		i := slices.IndexFunc(f.Points, func(b TopicPoint) bool { return b.ID == p.ID })
		return i < 0 || !slices.Equal(f.Points[i].Path, p.Path)
	}) {
		next := f
		next.Points = points
		if err := s.writeTopic(t, next, call.now); err != nil {
			return err
		}
		back, err := s.topicFile(t.Slug) // read back: the points on disk are the ones meant, none lost
		if err != nil {
			return err
		}
		if len(back.Points) != len(points) || slices.ContainsFunc(points, func(p TopicPoint) bool {
			i := slices.IndexFunc(back.Points, func(b TopicPoint) bool { return b.ID == p.ID })
			return i < 0 || !slices.Equal(back.Points[i].Path, p.Path)
		}) {
			return fmt.Errorf("kb: topic %s's points on disk differ from the ones written", t.Slug)
		}
	}
	if to != nil {
		if err := s.editTopicParent(t.Slug, func(parent *string, tg *Tagging) {
			*parent = *to
			holdParent(tg, call)
		}); err != nil {
			return err
		}
	}
	if t, ok := s.Topic(t.Slug); ok {
		e.index(KindTopic, t.Slug, t.Name, t.Tagging, t.Note, t.Updated)
	}
	return nil
}

// editTopicParent changes a topic's parent and its parent lock and provenance in place under metaMu: the rest of
// meta.json stays as it is on disk (editProjectTree's way). A missing topic is ErrNotFound.
func (s *Store) editTopicParent(slug string, edit func(parent *string, t *Tagging)) (err error) {
	if s.readOnly {
		return ErrReadOnly
	}
	s.metaMu.Lock()
	changed := false
	defer func() {
		s.metaMu.Unlock()
		if err == nil && changed {
			s.notify(KindTopic, slug, "metadata")
		}
	}()
	path := s.entityPath(KindTopic, slug)
	current := map[string]json.RawMessage{}
	exists, err := readJSON(path, &current)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("%s: %w", slug, ErrNotFound)
	}
	var f struct {
		Parent string `json:"parent"`
		Tagging
	}
	raw, _ := json.Marshal(current)
	_ = json.Unmarshal(raw, &f)
	edit(&f.Parent, &f.Tagging)
	next := map[string]json.RawMessage{}
	for k, v := range current {
		next[k] = v
	}
	set := func(key string, v any, empty bool) {
		if empty {
			delete(next, key)
			return
		}
		b, _ := json.Marshal(v)
		next[key] = b
	}
	set("parent", f.Parent, f.Parent == "")
	set("locked_fields", f.LockedFields, len(f.LockedFields) == 0)
	set("provenance", f.Provenance, len(f.Provenance) == 0)
	before, _ := json.Marshal(current)
	after, _ := json.Marshal(next)
	if changed = string(before) != string(after); changed {
		err = writeJSON(path, next)
	}
	return err
}

// pointCount is "1 point" or "n points".
func pointCount(n int) string {
	if n == 1 {
		return "1 point"
	}
	return fmt.Sprintf("%d points", n)
}

// organizeHints are the soft limits topic slug hits with points, and the topic tree (parents) around it: its own
// subtopics, how many topics sit under it and under its parent, and how deep it and the topics below it sit.
func organizeHints(slug string, points []TopicPoint, parents map[string]string, all []*Topic) []TopicHint {
	var out []TopicHint
	type node struct {
		direct, total int
		kids          map[string]bool
	}
	nodes := map[string]*node{}
	at := func(path []string) *node {
		k := strings.Join(path, "\x00")
		if nodes[k] == nil {
			nodes[k] = &node{kids: map[string]bool{}}
		}
		return nodes[k]
	}
	paths := map[string][]string{"": nil}
	for _, p := range points {
		at(nil).total++
		for i := range p.Path {
			at(p.Path[:i]).kids[p.Path[i]] = true
			n := at(p.Path[:i+1])
			n.total++
			paths[strings.Join(p.Path[:i+1], "\x00")] = p.Path[:i+1]
		}
		at(p.Path).direct++
	}
	for k, path := range paths {
		n := at(path)
		if n.direct > hintDirectPoints {
			out = append(out, TopicHint{Code: kbwire.TopicHintManyPoints, Topic: slug, Path: path, Count: n.direct})
		}
		if len(n.kids) > hintChildren {
			out = append(out, TopicHint{Code: kbwire.TopicHintManySubtopics, Topic: slug, Path: path, Count: len(n.kids)})
		}
		if k != "" && len(points) >= hintSmallTopicSize && n.total < hintSmallPoints {
			out = append(out, TopicHint{Code: kbwire.TopicHintSmallSubtopic, Topic: slug, Path: path, Count: n.total})
		}
		if len(path) == SuggestedTreeDepth+1 {
			out = append(out, TopicHint{Code: kbwire.TopicHintDeepSubtopic, Topic: slug, Path: path, Count: len(path)})
		}
	}
	kids := map[string]int{}
	for _, p := range parents {
		kids[p]++
	}
	for _, x := range []string{slug, parents[slug]} {
		if x != "" && kids[x] > hintChildren {
			out = append(out, TopicHint{Code: kbwire.TopicHintManyTopics, Topic: x, Count: kids[x]})
		}
	}
	depth := func(x string) int {
		d := 1
		for at, seen := parents[x], map[string]bool{x: true}; at != "" && !seen[at]; at = parents[at] {
			seen[at] = true
			d++
		}
		return d
	}
	for _, t := range all { // the topic and every topic below it move with it
		below := t.Slug == slug
		for at, seen := parents[t.Slug], map[string]bool{t.Slug: true}; !below && at != "" && !seen[at]; at = parents[at] {
			seen[at] = true
			below = at == slug
		}
		if d := depth(t.Slug); below && d > SuggestedTreeDepth {
			out = append(out, TopicHint{Code: kbwire.TopicHintDeepTopic, Topic: t.Slug, Count: d})
		}
	}
	slices.SortFunc(out, func(a, b TopicHint) int {
		return strings.Compare(string(a.Code)+a.Topic+strings.Join(a.Path, "\x00"), string(b.Code)+b.Topic+strings.Join(b.Path, "\x00"))
	})
	return out
}

// sameHint: two hints name the same threshold at the same place (the count may differ).
func sameHint(a, b TopicHint) bool {
	return a.Code == b.Code && a.Topic == b.Topic && slices.Equal(a.Path, b.Path)
}
