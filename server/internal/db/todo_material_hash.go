package db

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// TodoExternalRunMaterial is the run's semantic binding; UpdatedAt remains in observations.
type TodoExternalRunMaterial struct {
	Source  string                              `json:"source"`
	RunID   assistantwire.TodoExternalRunID     `json:"run_id"`
	Status  assistantwire.TodoExternalRunStatus `json:"status"`
	Summary string                              `json:"summary,omitempty"`
	URL     string                              `json:"url,omitempty"`
}

// TodoMaterialView is the exact Agent-visible DTO used by TodoMaterialHash. It deliberately
// excludes activity/lifecycle fields such as updated_at, seen/restored/review clocks and
// auto_seen_undone so a later relink cannot leave an accepted canvas displaying stale activity.
type TodoMaterialView struct {
	ID                   string                   `json:"id"`
	Title                string                   `json:"title"`
	Notes                string                   `json:"notes"`
	DoneAt               *time.Time               `json:"done_at"`
	CreatedAt            time.Time                `json:"created_at"`
	Origin               string                   `json:"origin"`
	PlanID               string                   `json:"plan_id"`
	StartError           string                   `json:"start_error"`
	DoneBy               string                   `json:"done_by"`
	DoneReason           string                   `json:"done_reason"`
	ReopenedAt           *time.Time               `json:"reopened_at"`
	DueAt                *time.Time               `json:"due_at"`
	DueDate              *time.Time               `json:"due_date"`
	RemindAt             *time.Time               `json:"remind_at"`
	Priority             string                   `json:"priority"`
	Project              string                   `json:"project"`
	Kind                 string                   `json:"kind"`
	InboxItem            string                   `json:"inbox_item"`
	PartOf               string                   `json:"part_of"`
	After                []string                 `json:"after"`
	RequireAcceptedAfter bool                     `json:"require_accepted_after"`
	SomedayUntil         *time.Time               `json:"someday_until"`
	Responsible          *TodoResponsible         `json:"responsible,omitempty"`
	Audience             string                   `json:"audience,omitempty"`
	DirectionID          string                   `json:"direction_id,omitempty"`
	ConversationID       string                   `json:"conversation_id,omitempty"`
	WaitingKind          string                   `json:"waiting_kind,omitempty"`
	WaitingOn            string                   `json:"waiting_on,omitempty"`
	SplitFrom            string                   `json:"split_from,omitempty"`
	MergedInto           string                   `json:"merged_into,omitempty"`
	ItemType             string                   `json:"item_type,omitempty"`
	Images               []TodoImage              `json:"images,omitempty"`
	ExternalRun          *TodoExternalRunMaterial `json:"external_run,omitempty"`
	Thread               map[string]any           `json:"thread,omitempty"`
	Source               map[string]any           `json:"source,omitempty"`
}

// NewTodoMaterialView returns the canonical material projection shared by Agent reads and hashes.
func NewTodoMaterialView(todo *TodoRow) TodoMaterialView {
	if todo == nil {
		return TodoMaterialView{}
	}
	after := append([]string(nil), todo.After...)
	if len(after) == 0 {
		after = []string{}
	} else {
		sort.Strings(after)
	}
	thread, source := TodoMaterialProvenance(todo)
	view := TodoMaterialView{
		ID: todo.ID, Title: todo.Title, Notes: todo.Notes,
		DoneAt: utcMaterialTime(todo.DoneAt), CreatedAt: todo.CreatedAt.UTC(),
		Origin: todo.Origin, PlanID: todo.PlanID, StartError: todo.StartError,
		DoneBy: todo.DoneBy, DoneReason: todo.DoneReason, ReopenedAt: utcMaterialTime(todo.ReopenedAt),
		DueAt: utcMaterialTime(todo.DueAt), DueDate: utcMaterialTime(todo.DueDate), RemindAt: utcMaterialTime(todo.RemindAt),
		Priority: todo.Priority, Project: todo.Project, Kind: todo.Kind, InboxItem: todo.InboxItem,
		PartOf: todo.PartOf, After: after, RequireAcceptedAfter: todo.RequireAcceptedAfter,
		SomedayUntil: utcMaterialTime(todo.SomedayUntil), Responsible: todo.Responsible,
		Audience: todo.Audience, DirectionID: todo.DirectionID, ConversationID: todo.ConversationID,
		WaitingKind: todo.WaitingKind, WaitingOn: todo.WaitingOn, SplitFrom: todo.SplitFrom,
		MergedInto: todo.MergedInto, ItemType: todo.ItemType,
		Images: append([]TodoImage(nil), todo.Images...), Thread: thread, Source: source,
	}
	if todo.ExternalRun != nil {
		run := todo.ExternalRun
		view.ExternalRun = &TodoExternalRunMaterial{Source: run.Source, RunID: run.RunID, Status: run.Status,
			Summary: run.Summary, URL: run.URL}
	}
	return view
}

// TodoMaterialHash hashes the exact material DTO exposed to an assigned Agent.
func TodoMaterialHash(todo *TodoRow) string {
	if todo == nil {
		return ""
	}
	raw, _ := json.Marshal(NewTodoMaterialView(todo))
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func utcMaterialTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	utc := value.UTC()
	return &utc
}

// TodoMaterialProvenance exposes only the thread/source fields included in the material
// hash, without report checkpoints, claim attempts or other runtime bookkeeping.
func TodoMaterialProvenance(todo *TodoRow) (thread, source map[string]any) {
	if todo == nil {
		return nil, nil
	}
	thread = materialJSONFields(todo.Thread, "channel", "chat_id", "thread_id", "title")
	source = materialJSONFields(todo.Source, "channel", "chat_id", "message_id", "thread_id", "anchor", "handoff", "no_report")
	return thread, source
}

func materialJSONFields(raw json.RawMessage, keys ...string) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var all map[string]any
	if err := json.Unmarshal(raw, &all); err != nil {
		return map[string]any{"invalid_raw": string(raw)}
	}
	out := make(map[string]any)
	for _, key := range keys {
		if value, ok := all[key]; ok {
			out[key] = value
		}
	}
	return out
}

// TodoDecisionsMaterialHash hashes the complete decision ledger, including supersession.
// The caller should request all decisions so a changed supersedes/superseded_by relationship
// is visible even when the currently effective choice text did not change.
func TodoDecisionsMaterialHash(rows []TodoDecisionRow) string {
	rows = append([]TodoDecisionRow(nil), rows...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	for i := range rows {
		rows[i].CreatedAt = rows[i].CreatedAt.UTC()
	}
	if rows == nil {
		rows = []TodoDecisionRow{}
	}
	raw, _ := json.Marshal(rows)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// TodoBlockersMaterialHash hashes blocker topology and settlement state, excluding attempt,
// observation and wake-bookkeeping counters.
func TodoBlockersMaterialHash(rows []TodoBlockerRow) string {
	type materialBlocker struct {
		ID            string     `json:"id"`
		Kind          string     `json:"kind"`
		TargetRef     string     `json:"target_ref"`
		ConditionJSON string     `json:"condition_json"`
		State         string     `json:"state"`
		ResolvedAt    *time.Time `json:"resolved_at"`
		EdgeEpoch     int64      `json:"edge_epoch"`
		LegacyAfter   bool       `json:"legacy_after"`
	}
	material := make([]materialBlocker, 0, len(rows))
	for _, row := range rows {
		material = append(material, materialBlocker{ID: row.ID, Kind: row.Kind, TargetRef: row.TargetRef,
			ConditionJSON: row.ConditionJSON, State: row.State, ResolvedAt: utcMaterialTime(row.ResolvedAt),
			EdgeEpoch: row.EdgeEpoch, LegacyAfter: row.LegacyAfter})
	}
	sort.Slice(material, func(i, j int) bool { return material[i].ID < material[j].ID })
	raw, _ := json.Marshal(material)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// TodoVisualMaterialHash combines the todo and decision projections. Keeping the two hashes
// separate lets journey enrichment reuse the todo hash and the visual reader add current decisions.
func TodoVisualMaterialHash(todoHash string, decisions []TodoDecisionRow) string {
	return TodoVisualMaterialHashWithBlockers(todoHash, decisions, nil)
}

func TodoVisualMaterialHashWithBlockers(todoHash string, decisions []TodoDecisionRow, blockers []TodoBlockerRow) string {
	h := sha256.New()
	_, _ = h.Write([]byte(todoHash))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(TodoDecisionsMaterialHash(decisions)))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(TodoBlockersMaterialHash(blockers)))
	return hex.EncodeToString(h.Sum(nil))
}
