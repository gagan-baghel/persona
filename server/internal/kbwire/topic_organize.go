package kbwire

import "time"

// Organizing topics (docs/assistant/knowledge.md "Organizing topics"): the edits an organizing pass makes to one topic
// (its parent, and where its points sit among its subtopics), checked one by one, applied against the fingerprint the
// pass read, grouped in batches that are undone, confirmed or rejected as one. The built-in pipeline calls the engine;
// an extension sends the same edits in kb.update.

// TopicPointID is one knowledge point of a topic, as points.json names it ("p12").
type TopicPointID string

// TopicBatchID names a batch of organizing edits.
type TopicBatchID string

// TopicMove files points of the topic under To: a subtopic that exists or a new one; an empty To is the topic itself.
type TopicMove struct {
	IDs []TopicPointID `json:"ids"`
	To  []string       `json:"to,omitempty"`
}

// TopicRename gives the subtopic at Path a new last level, Name; what is under it moves along.
type TopicRename struct {
	Path []string `json:"path"`
	Name string   `json:"name"`
}

// TopicFold folds the subtopic at Path into the level above: its points and subtopics move up one level.
type TopicFold struct {
	Path []string `json:"path"`
}

// TopicGroup is a topic made to hold other topics: a name and one line, and no points of its own. The call that makes
// it names its slug as the topic.
type TopicGroup struct {
	Name string `json:"name"`
	Note string `json:"note,omitempty"`
}

// TopicEdits are one topic's organizing edits: NewGroup (makes the topic, which does not exist yet, as a group; the
// only edit besides Parent that it takes), Parent (the slug of the topic to sit under, "" for the top level), then the
// subtopic edits, applied in this order: moves, renames, folds.
type TopicEdits struct {
	NewGroup   *TopicGroup   `json:"new_group,omitempty"`
	Parent     *string       `json:"parent,omitempty"`
	MovePoints []TopicMove   `json:"move_points,omitempty"`
	RenamePath []TopicRename `json:"rename_path,omitempty"`
	FoldPath   []TopicFold   `json:"fold_path,omitempty"`
}

// TopicOrganize is what kb.update adds for organizing a topic (topics only): the edits, and how they apply.
// ExpectedFingerprint is the topic's fingerprint as the caller read it (Detail.Fingerprint); the call is refused whole
// when the topic changed since. A call that makes a new group has none: there is no topic to read yet. DryRun checks
// and writes nothing; Pending checks and keeps the edits in a pending
// batch for the user to confirm. Batch adds the call's changes to a batch an earlier call of the same writer opened.
// ConfirmBatch and RejectBatch are the user's answer to a pending batch; UndoBatch puts back what an applied batch
// changed. A batch action goes alone.
type TopicOrganize struct {
	TopicEdits
	Why                 string       `json:"why,omitempty"`
	ExpectedFingerprint string       `json:"expected_fingerprint,omitempty"`
	DryRun              bool         `json:"dry_run,omitempty"`
	Pending             bool         `json:"pending,omitempty"`
	Batch               TopicBatchID `json:"batch,omitempty"`
	ConfirmBatch        TopicBatchID `json:"confirm_batch,omitempty"`
	RejectBatch         TopicBatchID `json:"reject_batch,omitempty"`
	UndoBatch           TopicBatchID `json:"undo_batch,omitempty"`
}

// TopicOpKind names the edit an outcome is about: one of the edit lists, or, in an undo's answer, the points a topic
// got back (paths), a group taken away again (new_group) or a topic that is gone or was made again (topic).
type TopicOpKind string

const (
	TopicOpNewGroup   TopicOpKind = "new_group"
	TopicOpParent     TopicOpKind = "parent"
	TopicOpMovePoints TopicOpKind = "move_points"
	TopicOpRenamePath TopicOpKind = "rename_path"
	TopicOpFoldPath   TopicOpKind = "fold_path"
	TopicOpMergeInto  TopicOpKind = "merge_into"
	TopicOpPaths      TopicOpKind = "paths"
	TopicOpTopic      TopicOpKind = "topic"
)

// TopicOpOutcome is what became of one organizing edit.
type TopicOpOutcome string

const (
	TopicOpApplied  TopicOpOutcome = "applied"  // written (on a dry run: would be)
	TopicOpDropped  TopicOpOutcome = "dropped"  // refused, with a reason; nothing of it written
	TopicOpPending  TopicOpOutcome = "pending"  // checked and kept in a pending batch for the user
	TopicOpProposed TopicOpOutcome = "proposed" // a whole-topic merge: kept as a pending batch of its own, never applied
	TopicOpUndone   TopicOpOutcome = "undone"   // put back by an undo
	TopicOpSkipped  TopicOpOutcome = "skipped"  // left by an undo: changed again since the batch, or not safe to put back
)

// TopicOpReason is why an edit was dropped or skipped.
type TopicOpReason string

const (
	TopicOpPointNotFound TopicOpReason = "point_not_found" // an id the topic does not hold (detail names them)
	TopicOpPathNotFound  TopicOpReason = "path_not_found"  // no point at or under the path
	TopicOpBadPath       TopicOpReason = "bad_path"        // an empty level, a level over 40 characters, over 400 in all
	TopicOpBadName       TopicOpReason = "bad_name"
	TopicOpNoChange      TopicOpReason = "no_change"
	TopicOpParentSelf    TopicOpReason = "parent_self"
	TopicOpParentCycle   TopicOpReason = "parent_cycle"
	TopicOpParentMissing TopicOpReason = "parent_not_found"
	TopicOpHeld          TopicOpReason = "held"            // the user or another extension holds the field (detail: who)
	TopicOpTooManyPoints TopicOpReason = "too_many_points" // a merge past a topic's 300 points: set a parent instead
	TopicOpMergeSelf     TopicOpReason = "merge_self"
	TopicOpMergeMissing  TopicOpReason = "merge_not_found"
	TopicOpRejected      TopicOpReason = "rejected" // the user rejected the same merge before (detail: the batch)
	TopicOpStale         TopicOpReason = "stale"    // the topic changed since the fingerprint the edit was made against
	TopicOpChanged       TopicOpReason = "changed"  // an undo found the value changed again since the batch

	TopicOpNameTaken     TopicOpReason = "name_taken"      // a new group's name or slug is another topic's name, slug or alias (detail: that topic)
	TopicOpSlugTaken     TopicOpReason = "slug_taken"      // a topic or a directory holds the new group's slug already
	TopicOpTooManyTopics TopicOpReason = "too_many_topics" // the knowledge base holds as many topics as the pipeline opens (150)
	TopicOpNotEmpty      TopicOpReason = "not_empty"       // an undo found a group with points, candidates or topics under it
)

// TopicOpResult is one edit's outcome: which list it came from and its place there, on which topic. An undo answers
// per topic of the batch: paths (the points it put back) and parent, or topic for a topic that is gone or was made
// again, Index being the call of the batch it undoes.
type TopicOpResult struct {
	Topic   string         `json:"topic"`
	Op      TopicOpKind    `json:"op"`
	Index   int            `json:"index"`
	Outcome TopicOpOutcome `json:"outcome"`
	Reason  TopicOpReason  `json:"reason,omitempty"`
	Detail  string         `json:"detail,omitempty"`
}

// TopicHintCode names a threshold an organized topic hits (the same soft limits the organizing prompts use).
type TopicHintCode string

const (
	TopicHintManyPoints    TopicHintCode = "many_points"    // a subtopic (or the topic itself) holds over 30 points directly
	TopicHintManySubtopics TopicHintCode = "many_subtopics" // over 12 subtopics directly under one subtopic or the topic
	TopicHintSmallSubtopic TopicHintCode = "small_subtopic" // a subtopic of fewer than 2 points in a topic of 20 or more
	TopicHintDeepSubtopic  TopicHintCode = "deep_subtopic"  // a subtopic more than 3 levels deep
	TopicHintManyTopics    TopicHintCode = "many_topics"    // over 12 topics directly under one topic
	TopicHintDeepTopic     TopicHintCode = "deep_topic"     // a topic more than 3 levels down the topic tree
)

// TopicHint is a threshold one topic (and, for its subtopics, Path) hits, and the count that hits it.
type TopicHint struct {
	Code  TopicHintCode `json:"code"`
	Topic string        `json:"topic"`
	Path  []string      `json:"path,omitempty"`
	Count int           `json:"count"`
}

// TopicOrganizeResult is kb.update's answer to an organizing call. Batch is the batch its changes went into (none on a
// dry run, or when nothing was kept). Stale: the topic changed since the expected fingerprint (or, for a confirmation,
// a topic of the batch changed or an edit would no longer apply), so nothing was done; read the topic again. Ops are
// every edit's outcome. Hints are the thresholds the topics it touched hit after it and not before. Fingerprint is the
// topic's after the call, for a next call on the same topic without reading it again; a stale answer has none.
type TopicOrganizeResult struct {
	Batch       TopicBatchID    `json:"batch,omitempty"`
	DryRun      bool            `json:"dry_run,omitempty"`
	Stale       bool            `json:"stale,omitempty"`
	Ops         []TopicOpResult `json:"ops"`
	Hints       []TopicHint     `json:"hints,omitempty"`
	Fingerprint string          `json:"fingerprint,omitempty"`
}

// TopicBatchState is where a batch stands.
type TopicBatchState string

const (
	TopicBatchApplied  TopicBatchState = "applied"
	TopicBatchApplying TopicBatchState = "applying" // being written; one a stop left is settled by the next write
	TopicBatchPending  TopicBatchState = "pending"  // waiting for the user: confirm_batch or reject_batch
	TopicBatchRejected TopicBatchState = "rejected" // the user said no; kept so a pass does not propose it again
	TopicBatchStale    TopicBatchState = "stale"    // it can no longer apply as the user would have seen it: propose it again
	TopicBatchUndone   TopicBatchState = "undone"
)

// TopicBatchEdit is one topic's part of a batch: the edits, and what a confirmation checks they still apply to. The
// tree fingerprint (the topic itself, its parent and who holds it) is every edit's, but a new group's, which has none
// (there is no topic: a confirmation checks that its slug and name are free still); the points fingerprint (its
// points' ids, paths, kinds and texts) only an edit that moves points has. ParentCreated is when the topic Parent
// names was made: a confirmation sets the parent only under that same topic, never one made again under its slug (it
// is none for a group of the same batch, which a confirmation makes first).
type TopicBatchEdit struct {
	Topic             string    `json:"topic"`
	TreeFingerprint   string    `json:"tree_fingerprint"`
	PointsFingerprint string    `json:"points_fingerprint,omitempty"`
	ParentCreated     time.Time `json:"parent_created,omitzero"`
	TopicEdits
	MergeInto string `json:"merge_into,omitempty"`
}

// TopicBatch is a batch as kb.get shows it on the topics it names: who made it, when, why, where it stands, and the
// edits it holds.
type TopicBatch struct {
	ID      TopicBatchID     `json:"id"`
	By      string           `json:"by"`
	At      time.Time        `json:"at"`
	Why     string           `json:"why,omitempty"`
	State   TopicBatchState  `json:"state"`
	Decided time.Time        `json:"decided,omitzero"`
	Edits   []TopicBatchEdit `json:"edits"`
}
