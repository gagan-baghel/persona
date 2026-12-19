package taskapp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/task/links"
	"github.com/nwverse/persona/server/internal/assistant/task/links/linksadapt"
	wire "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
)

// BuildGovernedInboxLinkRow constructs the association for one (task, Inbox item) pair.
// Code URLs are stored on the association for the task link projection to group by object.
func BuildGovernedInboxLinkRow(
	taskID wire.TaskID,
	inboxItemID wire.ExternalInboxItemID,
	source, title, rawURL string,
	provider wire.ExternalProvider,
	sourceKind links.SourceKind,
	confidence links.Confidence,
	now time.Time,
) (db.TaskLinkRow, error) {
	rec := linksadapt.GovernedRecord(sourceKind, confidence)
	kind, sourceURL := inboxLink(rawURL, provider)
	linkedBy := rec.SourceKind
	if linkedBy == "" {
		linkedBy = db.TaskLinkSourceManual
	}
	meta, err := json.Marshal(struct {
		InboxItemID wire.ExternalInboxItemID `json:"inbox_item_id"`
		Source      string                   `json:"source,omitempty"`
		LinkedBy    string                   `json:"linked_by"`
	}{inboxItemID, source, linkedBy})
	if err != nil {
		return db.TaskLinkRow{}, err
	}
	return db.TaskLinkRow{
		ID:          InboxLinkID(taskID, inboxItemID),
		TaskID:      string(taskID),
		Kind:        kind,
		ExternalRef: db.TaskLinkInboxRefPrefix + string(inboxItemID),
		TaskLinkAttributes: db.TaskLinkAttributes{
			Role:     db.TaskLinkContext(),
			Label:    title,
			URL:      sourceURL,
			MetaJSON: meta,
		},
		State:      rec.State,
		SourceKind: rec.SourceKind,
		Confidence: rec.Confidence,
		RejectedAt: rec.RejectedAt,
		CreatedAt:  now,
		UpdatedAt:  now,
	}, nil
}

// PersistGovernedInboxLink writes an Inbox-to-Task link to task_links under RFC #23350 governance rules.
// When the store has no PostgreSQL TaskLinkStore (e.g. in-memory unit fixtures), it evaluates the core state
// machine without DB I/O and returns applied=true.
func PersistGovernedInboxLink(
	ctx context.Context,
	store platform.Store,
	taskID, inboxItemID, source, title, rawURL string,
	provider wire.ExternalProvider,
	sourceKind links.SourceKind,
	authority links.Authority,
	confidence links.Confidence,
	now time.Time,
) (applied, blockedByTombstone, preservedConfirmed bool, err error) {
	taskID, inboxItemID = strings.TrimSpace(taskID), strings.TrimSpace(inboxItemID)
	if taskID == "" || inboxItemID == "" {
		return false, false, false, nil
	}
	st, ok := TaskLinkStore(store)
	if !ok {
		tr := links.DecideUpsert(opt.None[links.State](), sourceKind, authority, confidence)
		return tr.ShouldWrite(), tr.BlockedByTombstone(), tr.PreservedConfirmed(), nil
	}
	row, err := BuildGovernedInboxLinkRow(
		wire.TaskID(taskID), wire.ExternalInboxItemID(inboxItemID),
		source, title, rawURL, provider, sourceKind, confidence, now.UTC(),
	)
	if err != nil {
		return false, false, false, err
	}
	out, err := st.UpsertGovernedInboxTaskLink(ctx, row, authority.IsExplicit())
	if err != nil {
		return false, false, false, err
	}
	return out.Applied, out.BlockedByTombstone, out.PreservedConfirmed, nil
}

type inboxTaskLinkStateReader interface {
	GetInboxTaskLinkState(ctx context.Context, taskID, linkID, inboxItemID string) (db.TaskLinkRow, bool, error)
}

func taskLinkStateReader(store platform.Store) (inboxTaskLinkStateReader, bool) {
	if st, ok := TaskLinkStore(store); ok {
		return st, true
	}
	if st, ok := store.(inboxTaskLinkStateReader); ok {
		return st, true
	}
	return nil, false
}

// InboxLinkAllowsAutomation enforces the hard gate on forwarding, supervision wakes, and task-done auto-filing.
// When task_links storage is available, the persisted row is authoritative (failing closed on DB error or unknown state).
// When no task_links row exists yet (legacy items or in-memory fixtures), mirroredState decides via links.State.AllowsAutomation.
func InboxLinkAllowsAutomation(ctx context.Context, store platform.Store, taskID, inboxItemID, mirroredState string) bool {
	taskID, inboxItemID = strings.TrimSpace(taskID), strings.TrimSpace(inboxItemID)
	if taskID == "" || inboxItemID == "" {
		return false
	}
	if st, ok := taskLinkStateReader(store); ok {
		row, found, err := st.GetInboxTaskLinkState(ctx, taskID, InboxLinkID(wire.TaskID(taskID), wire.ExternalInboxItemID(inboxItemID)), inboxItemID)
		if err != nil {
			return false
		}
		if found {
			return opt.Fold(linksadapt.StateFromRaw(row.State), links.State.AllowsAutomation, func() bool { return false })
		}
	}
	if strings.TrimSpace(mirroredState) == "" {
		return true
	}
	return opt.Fold(linksadapt.StateFromRaw(mirroredState), links.State.AllowsAutomation, func() bool { return false })
}

// InboxLinkBlockedByTombstone reports whether (taskID, inboxItemID) carries a rejected tombstone in task_links.
// Fails closed (returns true) on storage read error so automatic passes never resurrect a rejected association.
func InboxLinkBlockedByTombstone(ctx context.Context, store platform.Store, taskID, inboxItemID string) bool {
	taskID, inboxItemID = strings.TrimSpace(taskID), strings.TrimSpace(inboxItemID)
	if taskID == "" || inboxItemID == "" {
		return false
	}
	st, ok := taskLinkStateReader(store)
	if !ok {
		return false
	}
	row, found, err := st.GetInboxTaskLinkState(ctx, taskID, InboxLinkID(wire.TaskID(taskID), wire.ExternalInboxItemID(inboxItemID)), inboxItemID)
	if err != nil {
		return true
	}
	if !found {
		return false
	}
	return opt.Fold(linksadapt.StateFromRaw(row.State), links.State.BlocksAutomaticWrite, func() bool { return true })
}

// TaskLinkAllowsAutomation reports whether a single fetched task_links row permits automation.
func TaskLinkAllowsAutomation(row db.TaskLinkRow) bool {
	return opt.Fold(linksadapt.StateFromRaw(row.State), links.State.AllowsAutomation, func() bool { return false })
}

// MirroredLinkAllowsAutomation checks an in-memory mirrored state without DB I/O (under lock).
// Empty mirrored state corresponds to legacy pre-governance confirmed links.
func MirroredLinkAllowsAutomation(mirroredState string) bool {
	if strings.TrimSpace(mirroredState) == "" {
		return true
	}
	return opt.Fold(linksadapt.StateFromRaw(mirroredState), links.State.AllowsAutomation, func() bool { return false })
}

// ConfirmedInboxItemsForTask returns deduplicated Inbox item IDs that hold a confirmed association to taskID:
// authoritative confirmed task_links rows plus an unsuppressed legacy todos.inbox_item backlink.
// Suggested links and rejected tombstones are strictly excluded; storage errors fail closed.
func ConfirmedInboxItemsForTask(ctx context.Context, store platform.Store, taskID, legacyBacklinkItemID string) ([]string, error) {
	taskID = strings.TrimSpace(taskID)
	legacyBacklinkItemID = strings.TrimSpace(legacyBacklinkItemID)
	if taskID == "" {
		return nil, nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	if st, ok := TaskLinkStore(store); ok {
		ids, err := st.ListConfirmedInboxItemIDsForTask(ctx, taskID)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			add(id)
		}
		if legacyBacklinkItemID != "" && !seen[legacyBacklinkItemID] {
			if InboxTaskLinkConfirmedForFollow(ctx, store, taskID, legacyBacklinkItemID, true) {
				add(legacyBacklinkItemID)
			}
		}
		return out, nil
	}
	if legacyBacklinkItemID != "" {
		add(legacyBacklinkItemID)
	}
	return out, nil
}

// InboxTaskLinkConfirmedForFollow verifies that (taskID, inboxItemID) is an authoritative confirmed link
// (or an unsuppressed legacy backlink/pointer when no task_links row exists yet). Suggested and rejected
// links fail closed.
func InboxTaskLinkConfirmedForFollow(ctx context.Context, store platform.Store, taskID, inboxItemID string, legacyConfirmed bool) bool {
	taskID, inboxItemID = strings.TrimSpace(taskID), strings.TrimSpace(inboxItemID)
	if taskID == "" || inboxItemID == "" {
		return false
	}
	if st, ok := taskLinkStateReader(store); ok {
		row, found, err := st.GetInboxTaskLinkState(ctx, taskID, InboxLinkID(wire.TaskID(taskID), wire.ExternalInboxItemID(inboxItemID)), inboxItemID)
		if err != nil {
			return false
		}
		if found {
			return opt.Fold(linksadapt.StateFromRaw(row.State), links.State.AllowsAutomation, func() bool { return false })
		}
		return legacyConfirmed
	}
	return legacyConfirmed
}

// ValidateFollowTaskTarget validates that follow(target_kind="task", task_id=taskID) targets an existing,
// non-personal, non-concern, open task that is already confirmed for inboxItemID (or being confirmed/rebound
// in the same call without reviving a rejected tombstone).
func ValidateFollowTaskTarget(
	ctx context.Context,
	store platform.Store,
	taskID, inboxItemID, currentTodoID string,
	exists, ineligible, terminal, legacyBacklink bool,
	tl *wire.TwinTaskLinkInput,
) error {
	taskID, inboxItemID = strings.TrimSpace(taskID), strings.TrimSpace(inboxItemID)
	if !exists || ineligible {
		return fmt.Errorf("follow.task_id %q does not exist or is a personal/concern to-do", taskID)
	}
	if terminal {
		return fmt.Errorf("follow.task_id %q is already finished or cancelled; do not wait on a terminal task", taskID)
	}
	if tl != nil {
		action := wire.TwinTaskLinkAction(strings.ToLower(strings.TrimSpace(string(tl.Action))))
		if action == "unlink" {
			action = wire.TwinTaskLinkReject
		}
		tlTask := strings.TrimSpace(string(tl.TaskID))
		tlTo := strings.TrimSpace(string(tl.ToTaskID))
		if action == wire.TwinTaskLinkReject && tlTask == taskID {
			return fmt.Errorf("follow.task_id %q cannot target the task being rejected in task_link", taskID)
		}
		if action == wire.TwinTaskLinkRebind && tlTask == taskID && tlTo != taskID {
			return fmt.Errorf("follow.task_id %q cannot target the task being rebound away in task_link", taskID)
		}
		if (action == wire.TwinTaskLinkConfirm && tlTask == taskID) || (action == wire.TwinTaskLinkRebind && tlTo == taskID) {
			if InboxLinkBlockedByTombstone(ctx, store, taskID, inboxItemID) {
				return fmt.Errorf("follow.task_id %q was previously rejected for this item; only the owner can restore a rejected link", taskID)
			}
			return nil
		}
	}
	if !InboxTaskLinkConfirmedForFollow(ctx, store, taskID, inboxItemID, legacyBacklink || currentTodoID == taskID) {
		return fmt.Errorf("follow.task_id %q is not a confirmed link for this item; confirm it with task_link first", taskID)
	}
	return nil
}

// OtherOpenConfirmedTasksByInboxItem checks read links (task_links + backlinks) and returns the set of
// inbox item IDs that hold another confirmed (non-rejected, non-suggested) task besides excludeTaskID
// for which unresolved(otherTaskID) is true.
func OtherOpenConfirmedTasksByInboxItem(
	ctx context.Context,
	reader func(context.Context, []string) ([]db.InboxTodoLink, error),
	itemIDs []string,
	excludeTaskID string,
	unresolved func(taskID string) bool,
) (map[string]bool, error) {
	if reader == nil || len(itemIDs) == 0 || unresolved == nil {
		return nil, nil
	}
	rows, err := reader(ctx, itemIDs)
	if err != nil {
		return nil, err
	}
	type pair struct{ item, task string }
	hasGoverned, blocked := map[pair]bool{}, map[pair]bool{}
	for _, r := range rows {
		if r.Backlink {
			continue
		}
		p := pair{strings.TrimSpace(r.InboxItem), strings.TrimSpace(r.Todo)}
		hasGoverned[p] = true
		if !opt.Fold(linksadapt.StateFromRaw(r.State), links.State.AllowsAutomation, func() bool { return false }) {
			blocked[p] = true
		}
	}
	out := map[string]bool{}
	for _, r := range rows {
		itemID, taskID := strings.TrimSpace(r.InboxItem), strings.TrimSpace(r.Todo)
		p := pair{itemID, taskID}
		if itemID == "" || taskID == "" || taskID == excludeTaskID || blocked[p] || (r.Backlink && hasGoverned[p]) {
			continue
		}
		if unresolved(taskID) {
			out[itemID] = true
		}
	}
	return out, nil
}

// ConfirmedTasksByInboxItems returns, for each confirmed (non-rejected, non-suggested) task matching
// keep(taskID), the deduplicated list of associated inbox item IDs from reader.
func ConfirmedTasksByInboxItems(
	ctx context.Context,
	reader func(context.Context, []string) ([]db.InboxTodoLink, error),
	itemIDs []string,
	keep func(taskID string) bool,
) (map[string][]string, error) {
	return confirmedTasksByInboxItems(ctx, reader, itemIDs, keep, nil)
}

func confirmedTasksByInboxItems(
	ctx context.Context,
	reader func(context.Context, []string) ([]db.InboxTodoLink, error),
	itemIDs []string,
	keep func(taskID string) bool,
	allowBacklink func(taskID string) bool,
) (map[string][]string, error) {
	if reader == nil || len(itemIDs) == 0 || keep == nil {
		return nil, nil
	}
	rows, err := reader(ctx, itemIDs)
	if err != nil {
		return nil, err
	}
	type pair struct{ item, task string }
	hasGoverned, blocked := map[pair]bool{}, map[pair]bool{}
	for _, r := range rows {
		if r.Backlink {
			continue
		}
		p := pair{strings.TrimSpace(r.InboxItem), strings.TrimSpace(r.Todo)}
		hasGoverned[p] = true
		if !opt.Fold(linksadapt.StateFromRaw(r.State), links.State.AllowsAutomation, func() bool { return false }) {
			blocked[p] = true
		}
	}
	seen := map[pair]bool{}
	out := map[string][]string{}
	for _, r := range rows {
		itemID, taskID := strings.TrimSpace(r.InboxItem), strings.TrimSpace(r.Todo)
		p := pair{itemID, taskID}
		if itemID == "" || taskID == "" || blocked[p] || (r.Backlink && (hasGoverned[p] || allowBacklink != nil && !allowBacklink(taskID))) || seen[p] || !keep(taskID) {
			continue
		}
		seen[p] = true
		out[taskID] = append(out[taskID], itemID)
	}
	return out, nil
}

// URLCandidate carries one URL-matched Inbox-to-Task link awaiting governed persistence.
type URLCandidate struct {
	itemID   string
	todoID   string
	source   string
	title    string
	url      string
	provider wire.ExternalProvider
}

// NewURLCandidate constructs a URLCandidate with unexported fields.
func NewURLCandidate(itemID, todoID, source, title, rawURL string, provider wire.ExternalProvider) URLCandidate {
	return URLCandidate{itemID: itemID, todoID: todoID, source: source, title: title, url: rawURL, provider: provider}
}

// ItemID returns the candidate's Inbox item ID.
func (c URLCandidate) ItemID() string { return c.itemID }

// TodoID returns the candidate's matched task ID.
func (c URLCandidate) TodoID() string { return c.todoID }

// PersistURLCandidates writes automatic URL-matched links to task_links, returning only candidates
// that succeeded and were not blocked by a rejected tombstone.
func PersistURLCandidates(
	ctx context.Context,
	store platform.Store,
	logf func(string, ...any),
	candidates []URLCandidate,
	now time.Time,
) []URLCandidate {
	var admitted []URLCandidate
	for _, c := range candidates {
		_, blocked, _, err := PersistGovernedInboxLink(ctx, store, c.todoID, c.itemID, c.source, c.title, c.url, c.provider,
			links.SourceKindURL(), links.AuthorityAutomatic(), links.ConfidenceNone(), now)
		if err != nil {
			if logf != nil {
				logf("inbox: persist URL task link %s -> %s: %v", c.itemID, c.todoID, err)
			}
			continue
		}
		if !blocked {
			admitted = append(admitted, c)
		}
	}
	return admitted
}

// LinkReceipts reads the repository link receipts of the named to-dos in one query; none where store keeps none.
func LinkReceipts(ctx context.Context, store platform.Store, ids []string) (map[string][]string, error) {
	if st, ok := store.(interface {
		ListTodoRepositoryLinkReceipts(context.Context, []string) (map[string][]string, error)
	}); ok {
		return st.ListTodoRepositoryLinkReceipts(ctx, ids)
	}
	return nil, nil
}
