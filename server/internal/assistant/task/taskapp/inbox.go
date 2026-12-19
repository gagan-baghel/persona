// Package taskapp runs the Task Kernel's application commands.
//
//persona:layer application
package taskapp

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/externalbinding/externalbindingadapt"
	"github.com/nwverse/persona/server/internal/assistant/externalsourcestore"
	"github.com/nwverse/persona/server/internal/assistant/inboxview"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	wire "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

const maxInboxSelection = 1000

var (
	ErrInboxUnavailable = errors.New("the Inbox or task store is unavailable")
	ErrInvalidPlacement = i18n.Err("inbox-errors.task_placement")
	errInvalidSelection = i18n.Err("inbox-errors.task_selection")
	errInboxItemMissing = errors.New("Inbox item not found")
	errInboxItemChanged = errors.New("Inbox item has changed")
	errInvalidEntity    = i18n.Err("inbox-errors.task_entity")
	errInvalidTitle     = i18n.Err("inbox-errors.task_title")
)

// Host supplies the Assistant's Inbox and Task book operations.
type Host interface {
	platform.Base
	InboxTaskSources(context.Context, []wire.ExternalInboxItemID) ([]InboxSource, error)
	FileTaskInbox(context.Context, wire.TaskID, []wire.TaskInboxArchive, bool) wire.TaskInboxFiling
	CommitInboxTask(context.Context, db.TodoRow, func(context.Context, db.TodoRow) error) (wire.TaskWritten, error)
	SyncInboxTaskLink(context.Context, wire.ExternalInboxItemID, wire.TaskID, wire.TaskID)
	TaskInboxChanged(context.Context, bool)
}

type inboxStore interface {
	TransactionContext(context.Context, func(context.Context, pgx.Tx) error) error
	TaskLinks() db.TaskLinkStore
}

// InboxSource is the selected version of a source item and its captured update.
type InboxSource struct {
	event   wire.ExternalInboxEvent
	version wire.TaskInboxVersion
	source  string
	entity  inboxview.EntityContext
}

// NewInboxSource takes a snapshot under the Inbox book's lock.
func NewInboxSource(event wire.ExternalInboxEvent, version wire.TaskInboxVersion, source string, entity inboxview.EntityContext) InboxSource {
	return InboxSource{event: event, version: version, source: source, entity: entity}
}

func (c commands) sources(ctx context.Context, selections []wire.TaskInboxSelection) ([]InboxSource, error) {
	if len(selections) == 0 || len(selections) > maxInboxSelection {
		return nil, errInvalidSelection
	}
	ids := make([]wire.ExternalInboxItemID, 0, len(selections))
	seen := make(map[wire.ExternalInboxItemID]bool, len(selections))
	for _, item := range selections {
		if !validInboxItemID(item.ID) {
			return nil, errInvalidSelection
		}
		if !seen[item.ID] {
			ids = append(ids, item.ID)
			seen[item.ID] = true
		}
	}
	items, err := c.host.InboxTaskSources(ctx, ids)
	if err != nil {
		return nil, err
	}
	versions := make(map[wire.ExternalInboxItemID]wire.TaskInboxVersion, len(items))
	for _, item := range items {
		versions[item.event.InboxID] = item.version
	}
	for _, item := range selections {
		version, ok := versions[item.ID]
		if !ok {
			return nil, errInboxItemMissing
		}
		if item.Version != "" && item.Version != version {
			return nil, errInboxItemChanged
		}
	}
	return items, nil
}

func validInboxItemID(id wire.ExternalInboxItemID) bool {
	v := string(id)
	return v != "" && len(v) <= 1024 && strings.TrimSpace(v) == v && !strings.ContainsFunc(v, unicode.IsControl)
}

func (c commands) link(ctx context.Context, store inboxStore, task wire.TaskID, input wire.TaskInboxLinkInput) (wire.TaskInboxLinkReply, error) {
	items, err := c.sources(ctx, input.Items)
	if err != nil {
		return wire.TaskInboxLinkReply{}, err
	}
	var result wire.TaskInboxLinkReply
	now := time.Now().UTC()
	err = store.TransactionContext(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if err := requireTask(ctx, tx, task); err != nil {
			return err
		}
		links, err := writeInboxLinks(ctx, tx, task, items, db.TaskLinkSourceManual, now)
		if err != nil {
			return err
		}
		result.Links = links
		if input.ForwardOnce {
			events := make([]wire.ExternalInboxEvent, 0, len(items))
			for _, item := range items {
				events = append(events, item.oneShot(task))
				result.ForwardScheduled = append(result.ForwardScheduled, item.event.InboxID)
			}
			return externalsourcestore.WriteExternalInboxEvents(ctx, tx, events, now)
		}
		return nil
	})
	if err != nil {
		return wire.TaskInboxLinkReply{}, err
	}
	if input.MarkDone {
		result.TaskInboxFiling = c.host.FileTaskInbox(ctx, task, forFiling(items), false)
	}
	for _, item := range items {
		c.host.SyncInboxTaskLink(ctx, item.event.InboxID, "", task)
	}
	c.host.TaskInboxChanged(ctx, input.ForwardOnce)
	return result, nil
}

func (c commands) create(ctx context.Context, store inboxStore, input wire.TaskFromInboxInput) (wire.TaskFromInboxReply, error) {
	items, err := c.sources(ctx, input.Items)
	if err != nil {
		return wire.TaskFromInboxReply{}, err
	}
	title, notes := taskWords(input, items)
	if title == "" {
		return wire.TaskFromInboxReply{}, errInvalidTitle
	}
	now := time.Now().UTC()
	id := wire.TaskID("todo_" + randomTaskID())
	var binding *inboxBinding
	if input.BindEntity != nil {
		in, err := bindingInput(id, wire.TaskInboxBindingInput{ExternalRef: *input.BindEntity})
		if err != nil {
			return wire.TaskFromInboxReply{}, err
		}
		ref := in.binding.ExternalRef
		if i := slices.IndexFunc(items, func(item InboxSource) bool { return slices.Contains(item.event.Path, ref) }); i >= 0 {
			in.label, in.detail = items[i].entity.Describe(ref)
		}
		binding = &in
	}
	row := db.TodoRow{ID: string(id), Title: title, Notes: notes, CreatedAt: now, UpdatedAt: now,
		ItemType: db.ItemTypeTask, DirectionID: strings.TrimSpace(string(input.DirectionID)), PartOf: strings.TrimSpace(string(input.PartOf))}
	var result wire.TaskFromInboxReply
	result.Task, err = c.host.CommitInboxTask(ctx, row, func(ctx context.Context, row db.TodoRow) error {
		return store.TransactionContext(ctx, func(ctx context.Context, tx pgx.Tx) error {
			if row.PartOf != "" {
				if err := requireTask(ctx, tx, wire.TaskID(row.PartOf)); err != nil {
					return err
				}
			}
			if err := db.CreateTodoTx(ctx, tx, row); err != nil {
				return err
			}
			links, err := writeInboxLinks(ctx, tx, id, items, db.TaskLinkSourcePlan, now)
			if err != nil {
				return err
			}
			result.Links = links
			if binding != nil {
				stored, err := writeBinding(ctx, tx, *binding, now)
				if err != nil {
					return err
				}
				result.Binding = &stored.Binding
				result.Links = append(result.Links, stored.Link)
			}
			return nil
		})
	})
	if err != nil {
		return wire.TaskFromInboxReply{}, err
	}
	if input.MarkDone {
		result.TaskInboxFiling = c.host.FileTaskInbox(ctx, id, forFiling(items), false)
	}
	for _, item := range items {
		c.host.SyncInboxTaskLink(ctx, item.event.InboxID, "", id)
	}
	c.host.TaskInboxChanged(ctx, false)
	return result, nil
}

func (c commands) confirm(ctx context.Context, store inboxStore, task wire.TaskID, item wire.ExternalInboxItemID, allowRevive bool, sourceKind string) (wire.TaskLinkReply, error) {
	if !validInboxItemID(item) {
		return wire.TaskLinkReply{}, errInvalidSelection
	}
	if sourceKind == "" {
		sourceKind = db.TaskLinkSourceManual
	}
	sources, err := c.host.InboxTaskSources(ctx, []wire.ExternalInboxItemID{item})
	if err != nil {
		return wire.TaskLinkReply{}, err
	}
	now := time.Now().UTC()
	var fallback *db.TaskLinkRow
	if len(sources) > 0 {
		candidate, rowErr := inboxLinkRow(task, sources[0], sourceKind, now)
		if rowErr != nil {
			return wire.TaskLinkReply{}, rowErr
		}
		fallback = &candidate
	}
	var row db.TaskLinkRow
	err = store.TransactionContext(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if err := requireTask(ctx, tx, task); err != nil {
			return err
		}
		var confirmErr error
		row, confirmErr = db.TaskLinksTx(tx).ConfirmInboxTaskLink(ctx, string(task), InboxLinkID(task, item), string(item), fallback, allowRevive, now)
		return confirmErr
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return wire.TaskLinkReply{}, errInboxItemMissing
	}
	if err != nil {
		return wire.TaskLinkReply{}, err
	}
	c.host.SyncInboxTaskLink(ctx, item, "", task)
	c.host.TaskInboxChanged(ctx, false)
	return wire.TaskLinkReply{Link: LinkRecord(row)}, nil
}

func (c commands) reject(ctx context.Context, store inboxStore, task wire.TaskID, item wire.ExternalInboxItemID, sourceKind string) (db.TaskLinkRow, error) {
	if !validInboxItemID(item) {
		return db.TaskLinkRow{}, errInvalidSelection
	}
	if sourceKind == "" {
		sourceKind = db.TaskLinkSourceManual
	}
	now := time.Now().UTC()
	var rejected db.TaskLinkRow
	err := store.TransactionContext(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if err := requireTask(ctx, tx, task); err != nil {
			return err
		}
		var rejectErr error
		rejected, rejectErr = db.TaskLinksTx(tx).RejectInboxTaskLinkWithSource(ctx, string(task), InboxLinkID(task, item), string(item), sourceKind, now)
		return rejectErr
	})
	if err != nil {
		return db.TaskLinkRow{}, err
	}
	c.host.SyncInboxTaskLink(ctx, item, task, "")
	c.host.TaskInboxChanged(ctx, false)
	return rejected, nil
}

func (c commands) rebind(ctx context.Context, store inboxStore, fromTask wire.TaskID, item wire.ExternalInboxItemID, input wire.TaskInboxRebindInput, allowRevive bool, sourceKind string) (wire.TaskLinkReply, bool, error) {
	if !validInboxItemID(item) {
		return wire.TaskLinkReply{}, false, errInvalidSelection
	}
	if sourceKind == "" {
		sourceKind = db.TaskLinkSourceManual
	}
	toTask := wire.TaskID(strings.TrimSpace(string(input.ToTaskID)))
	if toTask == "" {
		return wire.TaskLinkReply{}, false, errInvalidSelection
	}
	if fromTask != "" && fromTask == toTask {
		return wire.TaskLinkReply{}, false, db.ErrRebindSameTask
	}
	sources, err := c.host.InboxTaskSources(ctx, []wire.ExternalInboxItemID{item})
	if err != nil {
		return wire.TaskLinkReply{}, false, err
	}
	now := time.Now().UTC()
	var candidate db.TaskLinkRow
	hasSource := len(sources) > 0
	if hasSource {
		candidate, err = inboxLinkRow(toTask, sources[0], sourceKind, now)
		if err != nil {
			return wire.TaskLinkReply{}, false, err
		}
	}
	var rebound db.TaskLinkRow
	fromTombstoned := false
	err = store.TransactionContext(ctx, func(ctx context.Context, tx pgx.Tx) error {
		fromTombstoned = false
		// Lock both task rows in sorted ID order so concurrent opposite rebinds cannot deadlock.
		// A deleted source task is allowed so stale pointers can still be rebound onto a live target.
		if fromTask != "" {
			lockOne := func(id wire.TaskID) error {
				if id == toTask {
					return requireTask(ctx, tx, id)
				}
				exists, lockErr := requireOptionalFromTask(ctx, tx, id)
				if lockErr == nil {
					fromTombstoned = exists
				}
				return lockErr
			}
			first, second := fromTask, toTask
			if first > second {
				first, second = second, first
			}
			if err := lockOne(first); err != nil {
				return err
			}
			if err := lockOne(second); err != nil {
				return err
			}
		} else {
			if err := requireTask(ctx, tx, toTask); err != nil {
				return err
			}
		}
		st := db.TaskLinksTx(tx)
		newLink := candidate
		if !hasSource {
			var prev db.TaskLinkRow
			var found bool
			if fromTask != "" {
				prev, found, err = st.GetInboxTaskLinkState(ctx, string(fromTask), InboxLinkID(fromTask, item), string(item))
				if err != nil {
					return err
				}
			}
			if !found {
				return errInboxItemMissing
			}
			meta := prev.MetaJSON
			if len(meta) == 0 {
				meta, err = json.Marshal(struct {
					InboxItemID wire.ExternalInboxItemID `json:"inbox_item_id"`
					LinkedBy    string                   `json:"linked_by"`
				}{item, sourceKind})
				if err != nil {
					return err
				}
			}
			newLink = db.TaskLinkRow{
				ID: InboxLinkID(toTask, item), TaskID: string(toTask), Kind: prev.Kind,
				ExternalRef: db.TaskLinkInboxRefPrefix + string(item),
				TaskLinkAttributes: db.TaskLinkAttributes{
					Role: db.TaskLinkContext(), Label: prev.Label, URL: prev.URL, MetaJSON: meta,
				},
				State: db.TaskLinkStateConfirmed, SourceKind: sourceKind, CreatedAt: now, UpdatedAt: now,
			}
		}
		var rebindErr error
		rebound, rebindErr = st.RebindInboxTaskLink(ctx, string(fromTask), InboxLinkID(fromTask, item), newLink, string(item), allowRevive, now)
		return rebindErr
	})
	if err != nil {
		return wire.TaskLinkReply{}, false, err
	}
	c.host.SyncInboxTaskLink(ctx, item, fromTask, toTask)
	c.host.TaskInboxChanged(ctx, false)
	return wire.TaskLinkReply{Link: LinkRecord(rebound)}, fromTombstoned, nil
}

func taskWords(in wire.TaskFromInboxInput, items []InboxSource) (title, notes string) {
	title, notes = strings.TrimSpace(string(in.Title)), strings.TrimSpace(in.Notes)
	if title == "" {
		title = strings.TrimSpace(items[0].event.Title)
	}
	if notes != "" {
		return title, notes
	}
	var sections []string
	for _, item := range items {
		text := item.event.Summary
		if text == "" {
			text = item.event.Title
		}
		if len(items) > 1 && item.event.Title != "" && item.event.Title != text {
			text = item.event.Title + "\n" + text
		}
		if text != "" {
			sections = append(sections, "> "+strings.ReplaceAll(text, "\n", "\n> "))
		}
	}
	return title, strings.Join(sections, "\n\n")
}

func forFiling(items []InboxSource) []wire.TaskInboxArchive {
	out := make([]wire.TaskInboxArchive, 0, len(items))
	for _, item := range items {
		out = append(out, wire.TaskInboxArchive{TaskInboxSelection: wire.TaskInboxSelection{
			ID: item.event.InboxID, Version: item.version,
		}})
	}
	return out
}

func requireTask(ctx context.Context, tx pgx.Tx, task wire.TaskID) error {
	// The row lock orders linking and parent placement against deletion and type changes.
	var exists bool
	err := tx.QueryRow(ctx, `SELECT true FROM todos WHERE id = $1 AND item_type IS DISTINCT FROM $2 FOR SHARE`,
		task, db.ItemTypePersonal).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.ErrTodoNotFound
	}
	return err
}

func requireOptionalFromTask(ctx context.Context, tx pgx.Tx, task wire.TaskID) (bool, error) {
	var itemType string
	err := tx.QueryRow(ctx, `SELECT COALESCE(item_type, '') FROM todos WHERE id = $1 FOR SHARE`, task).Scan(&itemType)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if itemType == db.ItemTypePersonal {
		return false, db.ErrTodoNotFound
	}
	return true, nil
}

func randomTaskID() string {
	var b [8]byte
	// crypto/rand.Read always fills its buffer.
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// InboxLinkID identifies the manual association independently of its source URL.
func InboxLinkID(task wire.TaskID, item wire.ExternalInboxItemID) string {
	return linkID(task, db.TaskLinkInboxRefPrefix+string(item))
}

func linkID(task wire.TaskID, ref string) string {
	return "link_" + stableID(string(task), ref)
}

func stableID(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}

func (item InboxSource) oneShot(task wire.TaskID) wire.ExternalInboxEvent {
	ev := item.event
	ev.ManualTask = task
	ev.Key = stableID("manual Inbox forward", string(task), string(ev.InboxID), string(item.version))
	ev.EventID = wire.ExternalEventID("manual:" + ev.Key)
	return ev
}

func inboxLinkRow(task wire.TaskID, item InboxSource, sourceKind string, now time.Time) (db.TaskLinkRow, error) {
	id := item.event.InboxID
	ref := db.TaskLinkInboxRefPrefix + string(id)
	kind, sourceURL := inboxLink(item.event.URL, item.event.Ref.Provider)
	linkedBy := sourceKind
	if linkedBy == "" {
		linkedBy = db.TaskLinkSourceManual
	}
	meta, err := json.Marshal(struct {
		InboxItemID wire.ExternalInboxItemID `json:"inbox_item_id"`
		Source      string                   `json:"source"`
		LinkedBy    string                   `json:"linked_by"`
	}{id, item.source, linkedBy})
	if err != nil {
		return db.TaskLinkRow{}, err
	}
	return db.TaskLinkRow{
		ID: InboxLinkID(task, id), TaskID: string(task), Kind: kind, ExternalRef: ref,
		TaskLinkAttributes: db.TaskLinkAttributes{Role: db.TaskLinkContext(), Label: item.event.Title, URL: sourceURL, MetaJSON: meta},
		State:              db.TaskLinkStateConfirmed, SourceKind: linkedBy, CreatedAt: now, UpdatedAt: now,
	}, nil
}

func writeInboxLinks(ctx context.Context, tx pgx.Tx, task wire.TaskID, items []InboxSource, sourceKind string, now time.Time) ([]wire.TaskLinkRecord, error) {
	out := make([]wire.TaskLinkRecord, 0, len(items))
	// Different clients can link overlapping batches in opposite selection order.
	// Lock physical links in ID order, then build the reply in selection order.
	rows := make(map[wire.ExternalInboxItemID]wire.TaskLinkRecord, len(items))
	ordered := slices.Clone(items)
	slices.SortFunc(ordered, func(a, b InboxSource) int { return cmp.Compare(a.event.InboxID, b.event.InboxID) })
	for _, item := range ordered {
		candidate, err := inboxLinkRow(task, item, sourceKind, now)
		if err != nil {
			return nil, err
		}
		row, err := db.TaskLinksTx(tx).SaveInboxTaskLink(ctx, candidate)
		if err != nil {
			return nil, err
		}
		rows[item.event.InboxID] = LinkRecord(row)
	}
	for _, item := range items {
		out = append(out, rows[item.event.InboxID])
	}
	return out, nil
}

func inboxLink(raw string, provider wire.ExternalProvider) (kind, sourceURL string) {
	raw = SourceURL(raw)
	if raw == "" {
		return db.TaskLinkInboxItemKind, ""
	}
	if canonical, _, ok := NormalizeTaskLinkURL(raw); ok {
		// The row governs one Inbox item. Its URL identifies the shared code object for task reads.
		return db.TaskLinkInboxItemKind, canonical
	}
	u, _ := url.Parse(raw)
	host := strings.ToLower(u.Hostname())
	if provider == "lark" || host == "feishu.cn" || strings.HasSuffix(host, ".feishu.cn") ||
		host == "larksuite.com" || strings.HasSuffix(host, ".larksuite.com") {
		return "feishu", raw
	}
	return "web", raw
}

// SourceURL admits credential-free absolute source links for task context.
func SourceURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || u.Scheme != "https" || len(raw) > 2048 {
		return ""
	}
	return u.String()
}

type inboxBinding struct {
	binding       wire.ExternalBindingInput
	label, detail string
}

func bindingInput(task wire.TaskID, input wire.TaskInboxBindingInput) (inboxBinding, error) {
	if input.ExternalRef.Container == (wire.ExternalRefNode{}) && input.ExternalRef.Item == (wire.ExternalRefNode{}) {
		return inboxBinding{}, errInvalidEntity
	}
	policy := input.Policy
	if policy.Mode == nil {
		policy.Mode = new(wire.ExternalForwardMode("realtime"))
	}
	policy.ActionRole = new(wire.ExternalActionRole("owner"))
	in, err := externalbindingadapt.Binding(wire.ExternalBindingInput{
		ExternalRef: input.ExternalRef, TargetKind: wire.ExternalTargetTodo, TargetID: wire.ExternalTargetID(task), Policy: policy,
	})
	if err != nil {
		return inboxBinding{}, fmt.Errorf("%w: %w", errInvalidEntity, err)
	}
	return inboxBinding{binding: in, label: input.Label, detail: input.Detail}, nil
}

func writeBinding(ctx context.Context, tx pgx.Tx, input inboxBinding, now time.Time) (wire.TaskInboxBindingReply, error) {
	binding, err := externalsourcestore.BindInboxTaskTx(ctx, tx, input.binding)
	if err != nil {
		return wire.TaskInboxBindingReply{}, err
	}
	const maxDisplayRunes = 240
	label := repositorywire.OneLine(input.label, maxDisplayRunes)
	if label == "" {
		label = repositorywire.OneLine(bindingFallbackLabel(binding.ExternalRef), maxDisplayRunes)
	}
	detail := repositorywire.OneLine(input.detail, maxDisplayRunes)
	meta, err := json.Marshal(struct {
		BindingID   wire.ExternalBindingID `json:"binding_id"`
		ExternalRef wire.ExternalRef       `json:"external_ref"`
		Detail      string                 `json:"detail,omitempty"`
	}{binding.ID, binding.ExternalRef, detail})
	if err != nil {
		return wire.TaskInboxBindingReply{}, err
	}
	ref := db.TaskLinkBindingRefPrefix + string(binding.ID)
	row, err := db.TaskLinksTx(tx).SaveInboxTaskLink(ctx, db.TaskLinkRow{
		ID: linkID(wire.TaskID(binding.TargetID), ref), TaskID: string(binding.TargetID), Kind: db.TaskLinkExternalBindingKind,
		ExternalRef: ref, State: db.TaskLinkStateConfirmed, SourceKind: db.TaskLinkSourceBinding, CreatedAt: now, UpdatedAt: now,
		TaskLinkAttributes: db.TaskLinkAttributes{Role: db.TaskLinkContext(), Label: label, MetaJSON: meta},
	})
	return wire.TaskInboxBindingReply{Binding: binding, Link: LinkRecord(row)}, err
}

func bindingFallbackLabel(ref wire.ExternalRef) string {
	item, container := string(ref.Item.ID), string(ref.Container.ID)
	switch ref.Provider {
	case wire.ExternalProviderGitHub, "gitlab":
		if item == "" {
			return container
		}
		if ref.Provider == "gitlab" && (ref.Item.Kind == wire.ExternalKindPull || ref.Item.Kind == "merge_request") {
			return container + "!" + item
		}
		return container + "#" + item
	default:
		return string(ref.Provider) + " · " + cmp.Or(item, container)
	}
}
