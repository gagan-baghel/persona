package knowledge

// Organizing topics over RPC (docs/assistant/knowledge.md "Organizing topics"): an extension's kb.update edits one
// topic's tree and subtopics (kbwire.TopicOrganize) against the fingerprint it read (or makes a new group, which has
// none: new_group), proposes merging the topic into
// another (merge_into, only ever a pending batch for the user), or undoes a batch of its own; the
// user's kb.update (from the hub or an app, without an extension) answers a batch: confirm_batch, reject_batch,
// undo_batch. The built-in pipeline calls the engine directly (kb.Engine.OrganizeTopic).

import (
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kbwire"
)

// organizing tells whether update is an organizing call: it carries one of kbwire.TopicOrganize's fields, or (an
// extension's) a topic's merge_into, which is only ever proposed.
func organizing(update assistantwire.KBUpdateParams, extension string) bool {
	o := update.TopicOrganize
	return o.NewGroup != nil || o.Parent != nil || len(o.MovePoints)+len(o.RenamePath)+len(o.FoldPath) > 0 || o.Why != "" ||
		o.ExpectedFingerprint != "" || o.DryRun || o.Pending || o.Batch != "" || o.ConfirmBatch != "" ||
		o.RejectBatch != "" || o.UndoBatch != "" || extension != "" && update.MergeInto != ""
}

// organizeIgnored are the fields an organizing call carries that it does not use, each with why (answered as ignored,
// as every write path does with what a kind does not take).
func organizeIgnored(update assistantwire.KBUpdateParams, action bool) []kbwire.IgnoredField {
	var out []kbwire.IgnoredField
	add := func(set bool, field, reason string) {
		if set {
			out = append(out, kbwire.IgnoredField{Field: field, Reason: reason})
		}
	}
	const notKept = "an organizing call keeps no evidence, log line or profile"
	add(len(update.Evidence) > 0, "evidence", notKept)
	add(update.Log != "", "log", notKept)
	add(update.Source != "", "source", notKept)
	add(update.Profile != nil, "profile", notKept)
	add(update.NewGroup != nil && update.ExpectedFingerprint != "", "expected_fingerprint", "a new group has no topic to read yet, so there is no fingerprint to check")
	add(len(update.Unlock) > 0, "unlock", "an organizing call hands nothing back; a parent this extension holds goes back only with undo_batch (lock: false adds no lock and removes none)")
	add(update.Lock != nil && (action || update.Pending), "lock",
		"lock applies to a parent an extension writes now: a pending batch or a merge proposal is the user's to answer, a batch action writes no parent of its own")
	return out
}

// topicOrganizeRPC answers an organizing kb.update on a topic. A batch action goes alone; edits go without the topic's
// own fields (name, note, aliases, tags, pinned), which stay a plain kb.update.
func topicOrganizeRPC(e *kb.Engine, update assistantwire.KBUpdateParams, extension string) (*assistantwire.KBUpdateResult, error) {
	const method = assistantwire.MethodKBUpdate
	o := update.TopicOrganize
	actions := 0
	for _, id := range []kb.TopicBatchID{o.ConfirmBatch, o.RejectBatch, o.UndoBatch} {
		if id != "" {
			actions++
		}
	}
	edits := o.NewGroup != nil || o.Parent != nil || len(o.MovePoints)+len(o.RenamePath)+len(o.FoldPath) > 0
	merge := update.MergeInto != ""
	switch {
	case len(kb.UpdateFields(update.Update)) > 0:
		return nil, kbInvalidParams(method, "organizing a topic goes in a call of its own, without the topic's fields")
	case actions > 1 || actions == 1 && (edits || merge || o.ExpectedFingerprint != "" || o.DryRun || o.Pending || o.Batch != ""):
		return nil, kbInvalidParams(method, "a batch action goes alone")
	case merge && (edits || o.Pending || o.Batch != ""):
		return nil, kbInvalidParams(method, "a merge goes alone (with expected_fingerprint, why and dry_run)")
	case extension != "" && (o.ConfirmBatch != "" || o.RejectBatch != ""):
		return nil, kbInvalidParams(method, "confirming or rejecting a batch is the user's")
	case extension == "" && actions == 0:
		return nil, kbInvalidParams(method, "organizing edits are an organizing pass's; the user sets a topic's parent with parent on PUT")
	}
	by := kb.UserWriter
	if extension != "" {
		by = kb.ExtensionWriter(extension)
	}
	now := time.Now().UTC()
	var res kb.TopicOrganizeResult
	var err error
	switch {
	case o.ConfirmBatch != "":
		res, err = e.ConfirmTopicBatch(update.ID.String(), o.ConfirmBatch, now)
	case o.RejectBatch != "":
		res, err = e.RejectTopicBatch(update.ID.String(), o.RejectBatch, now)
	case o.UndoBatch != "":
		res, err = e.UndoTopicBatch(update.ID.String(), o.UndoBatch, by, now)
	case merge:
		res, err = e.ProposeTopicMerge(update.ID.String(), update.MergeInto, o, by, now)
	default:
		res, err = e.OrganizeTopic(update.ID.String(), o, by, update.Lock == nil || *update.Lock, now)
	}
	if errors.Is(err, kb.ErrInvalidOrganize) {
		return nil, kbInvalidParams(method, err.Error())
	}
	if err != nil {
		return nil, kbRPCError(err)
	}
	return &assistantwire.KBUpdateResult{ID: update.ID, Organize: &res, Ignored: organizeIgnored(update, actions > 0 || merge)}, nil
}
