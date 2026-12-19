package taskapp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nwverse/persona/server/internal/assistant/task/links"
	"github.com/nwverse/persona/server/internal/assistant/task/links/linksadapt"
	wire "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/prompts"
)

func validTaskIDInput(id wire.TaskID) bool {
	v := string(id)
	return v != "" && len(v) <= 256 && strings.TrimSpace(v) == v && !strings.ContainsFunc(v, unicode.IsControl)
}

// ValidateTwinTaskLink normalizes and checks a wire.TwinTaskLinkInput before any storage write.
func ValidateTwinTaskLink(in *wire.TwinTaskLinkInput) error {
	if in == nil {
		return nil
	}
	in.Action = wire.TwinTaskLinkAction(strings.ToLower(strings.TrimSpace(string(in.Action))))
	if in.Action == "unlink" {
		in.Action = wire.TwinTaskLinkReject
	}
	in.TaskID = wire.TaskID(strings.TrimSpace(string(in.TaskID)))
	in.ToTaskID = wire.TaskID(strings.TrimSpace(string(in.ToTaskID)))
	switch in.Action {
	case wire.TwinTaskLinkConfirm, wire.TwinTaskLinkReject:
		if !validTaskIDInput(in.TaskID) {
			return fmt.Errorf("task_link.task_id is required for action %q", in.Action)
		}
		if in.ToTaskID != "" {
			return fmt.Errorf("task_link.to_task_id goes with action %q only", wire.TwinTaskLinkRebind)
		}
	case wire.TwinTaskLinkRebind:
		if !validTaskIDInput(in.ToTaskID) {
			return errors.New("task_link.to_task_id is required for action \"rebind\"")
		}
		if in.TaskID != "" && !validTaskIDInput(in.TaskID) {
			return errors.New("task_link.task_id contains invalid characters")
		}
		if in.TaskID != "" && in.TaskID == in.ToTaskID {
			return db.ErrRebindSameTask
		}
	default:
		return fmt.Errorf("task_link.action %q: one of confirm, reject, rebind", in.Action)
	}
	return nil
}

// ProspectiveTodoID computes the Agent.TodoID that SyncInboxTaskLink will leave on an Inbox item
// after applying tl, so callers can pre-validate dependent actions (such as kind="handoff") before
// committing any database write.
func ProspectiveTodoID(currentTodoID string, tl *wire.TwinTaskLinkInput) string {
	if tl == nil {
		return currentTodoID
	}
	action := wire.TwinTaskLinkAction(strings.ToLower(strings.TrimSpace(string(tl.Action))))
	if action == "unlink" {
		action = wire.TwinTaskLinkReject
	}
	taskID := strings.TrimSpace(string(tl.TaskID))
	toTaskID := strings.TrimSpace(string(tl.ToTaskID))
	todo := currentTodoID
	switch action {
	case wire.TwinTaskLinkConfirm:
		if taskID != "" && (todo == "" || todo == taskID) {
			todo = taskID
		}
	case wire.TwinTaskLinkReject:
		if taskID != "" && todo == taskID {
			todo = ""
		}
	case wire.TwinTaskLinkRebind:
		if taskID != "" && todo == taskID {
			todo = ""
		}
		if toTaskID != "" && (todo == "" || todo == toTaskID) {
			todo = toTaskID
		}
	}
	return todo
}

// ApplyTwinTaskLink executes a governed confirm, reject (tombstone), or atomic rebind for the
// Inbox item bound to the calling OriginInbox processing conversation.
// AI twin mutations never revive a rejected tombstone (allowRevive=false) and record honest
// non-manual provenance (source_kind="judge", matching the closed task_links CHECK constraint).
func ApplyTwinTaskLink(ctx context.Context, host Host, item wire.ExternalInboxItemID, in wire.TwinTaskLinkInput) (wire.TwinTaskLinkResult, error) {
	if err := ValidateTwinTaskLink(&in); err != nil {
		return wire.TwinTaskLinkResult{}, err
	}
	if !validInboxItemID(item) {
		return wire.TwinTaskLinkResult{}, errors.New("invalid inbox item id for task_link")
	}
	store, ok := host.Store().(inboxStore)
	if !ok {
		return wire.TwinTaskLinkResult{}, ErrInboxUnavailable
	}
	c := commands{host: host}
	switch in.Action {
	case wire.TwinTaskLinkConfirm:
		reply, err := c.confirm(ctx, store, in.TaskID, item, false, db.TaskLinkSourceJudge)
		if err != nil {
			return wire.TwinTaskLinkResult{}, describeTwinTaskLinkError(in, err)
		}
		return wire.TwinTaskLinkResult{
			Action:          wire.TwinTaskLinkConfirm,
			InboxItemID:     item,
			LinkID:          reply.Link.ID,
			LinkState:       wire.TaskLinkStateConfirmed,
			ConfirmedTaskID: in.TaskID,
		}, nil
	case wire.TwinTaskLinkReject:
		row, err := c.reject(ctx, store, in.TaskID, item, db.TaskLinkSourceJudge)
		if err != nil {
			return wire.TwinTaskLinkResult{}, describeTwinTaskLinkError(in, err)
		}
		return wire.TwinTaskLinkResult{
			Action:           wire.TwinTaskLinkReject,
			InboxItemID:      item,
			LinkID:           wire.TaskLinkID(row.ID),
			Tombstone:        true,
			TombstonedTaskID: in.TaskID,
		}, nil
	case wire.TwinTaskLinkRebind:
		reply, fromTombstoned, err := c.rebind(ctx, store, in.TaskID, item, wire.TaskInboxRebindInput{ToTaskID: in.ToTaskID}, false, db.TaskLinkSourceJudge)
		if err != nil {
			return wire.TwinTaskLinkResult{}, describeTwinTaskLinkError(in, err)
		}
		res := wire.TwinTaskLinkResult{
			Action:          wire.TwinTaskLinkRebind,
			InboxItemID:     item,
			LinkID:          reply.Link.ID,
			LinkState:       wire.TaskLinkStateConfirmed,
			ConfirmedTaskID: in.ToTaskID,
		}
		if fromTombstoned && in.TaskID != "" {
			res.Tombstone = true
			res.TombstonedTaskID = in.TaskID
		}
		return res, nil
	default:
		return wire.TwinTaskLinkResult{}, fmt.Errorf("task_link.action %q: one of confirm, reject, rebind", in.Action)
	}
}

func describeTwinTaskLinkError(in wire.TwinTaskLinkInput, err error) error {
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, db.ErrTaskLinkTombstoned):
		target := in.TaskID
		if in.Action == wire.TwinTaskLinkRebind {
			target = in.ToTaskID
		}
		return fmt.Errorf("task_link %s refused: task %q was previously rejected for this item; only the owner can restore a rejected link", in.Action, target)
	case errors.Is(err, db.ErrTodoNotFound), errors.As(err, &pgErr) && pgErr.Code == "23503":
		if in.Action == wire.TwinTaskLinkRebind {
			return fmt.Errorf("task_link rebind failed: target task %q (or source task %q) does not exist or is a personal to-do", in.ToTaskID, in.TaskID)
		}
		return fmt.Errorf("task_link %s failed: task %q does not exist or is a personal to-do", in.Action, in.TaskID)
	case errors.Is(err, db.ErrRebindSameTask):
		return db.ErrRebindSameTask
	case errors.Is(err, errInboxItemMissing):
		return errors.New("task_link failed: the current inbox item is no longer available")
	case errors.Is(err, errInvalidSelection):
		return errors.New("task_link failed: invalid task or inbox item id")
	default:
		return err
	}
}

// FormatInboxSuggestReply builds the tool reply for inbox_suggest while keeping legacy wording byte-identical
// when no task_link governance action ran.
func FormatInboxSuggestReply(linkRes *wire.TwinTaskLinkResult, hasKind, hasFollow, hasRecap, hasReported, fromHandoff, titleIgnored bool) string {
	notice := ""
	if titleIgnored {
		notice = " The title was left unchanged because this item keeps its source's own title; the title argument was ignored."
	}
	prefix := ""
	if linkRes != nil {
		raw, _ := json.Marshal(linkRes)
		prefix = "Task link updated: " + string(raw)
		if !hasKind && !hasFollow && !hasRecap && !hasReported {
			return prefix + notice
		}
		prefix += " "
	}
	recorded := ""
	if hasReported {
		recorded = "The reported step is recorded. "
	}
	if hasFollow {
		message := "The recap and follow-up are updated; the item is waiting on the other side."
		if hasReported && !hasRecap {
			message = "The follow-up is updated; the item is waiting on the other side."
		}
		return prefix + recorded + message + notice
	}
	if !hasKind {
		if hasReported && !hasRecap {
			return prefix + strings.TrimSpace(recorded) + notice
		}
		return prefix + recorded + "The recap is updated." + notice
	}
	if fromHandoff {
		return prefix + recorded + "The suggestion is in the user's inbox and shown in this chat as a card (no need to repeat it in full); nothing goes out until they confirm. What they do with it is told here; later messages on the item are not." + notice
	}
	return prefix + recorded + "The suggestion is in the user's inbox; nothing goes out until they confirm. End this turn: what comes next (their answer, new messages) is sent here." + notice
}

// BuildSuggestedInboxTasks extracts unconfirmed (state=suggested) candidate tasks for inboxItemID
// from fetched InboxTodoLinks rows. Rejected tombstones and already-confirmed tasks are strictly excluded.
func BuildSuggestedInboxTasks(
	rows []db.InboxTodoLink,
	inboxItemID, confirmedTaskID string,
	resolve func(taskID string) (prompts.InboxTask, bool),
) []prompts.InboxSuggestedTask {
	if inboxItemID == "" || len(rows) == 0 || resolve == nil {
		return nil
	}
	excluded := make(map[string]bool)
	if confirmedTaskID != "" {
		excluded[confirmedTaskID] = true
	}
	bestConf := make(map[string]links.Confidence)
	for _, row := range rows {
		if row.InboxItem != inboxItemID {
			continue
		}
		if row.Backlink {
			excluded[row.Todo] = true
			continue
		}
		stateOpt := linksadapt.StateFromRaw(row.State)
		if opt.Fold(stateOpt, func(s links.State) bool { return s.IsRejected() || s.IsConfirmed() }, func() bool { return false }) {
			excluded[row.Todo] = true
			continue
		}
		if !opt.Fold(stateOpt, links.State.IsSuggested, func() bool { return false }) {
			continue
		}
		conf := linksadapt.ConfidenceFromRaw(row.Confidence)
		if prev, exists := bestConf[row.Todo]; !exists || conf.StrongerThan(prev) {
			bestConf[row.Todo] = conf
		}
	}
	var out []prompts.InboxSuggestedTask
	for taskID, conf := range bestConf {
		if excluded[taskID] {
			continue
		}
		task, ok := resolve(taskID)
		if !ok {
			continue
		}
		if task.ID == "" {
			task.ID = taskID
		}
		out = append(out, prompts.InboxSuggestedTask{
			InboxTask:  task,
			Confidence: string(linksadapt.WireConfidence(conf)),
		})
	}
	slices.SortFunc(out, func(a, b prompts.InboxSuggestedTask) int { return cmp.Compare(a.ID, b.ID) })
	return out
}
