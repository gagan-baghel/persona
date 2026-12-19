// Package organization assembles the read-only organization snapshot.
//
//persona:layer library
package organization

import (
	"time"
)

const (
	Available     = "available"
	Unknown       = "unknown"
	Offline       = "offline"
	Stale         = "stale"
	NotApplicable = "not_applicable"
)

type availability struct {
	Status     string     `json:"status"`
	Reason     string     `json:"reason,omitempty"`
	Source     string     `json:"source"`
	ObservedAt *time.Time `json:"observed_at,omitempty"`
}

type field[T any] struct {
	Value      *T         `json:"value"`
	Status     string     `json:"status"`
	Reason     string     `json:"reason,omitempty"`
	Source     string     `json:"source"`
	ObservedAt *time.Time `json:"observed_at,omitempty"`
}

func observed(status, reason, source string, at *time.Time) availability {
	return availability{Status: status, Reason: reason, Source: source, ObservedAt: at}
}
func fieldValue[T any](v T, source string, at *time.Time) field[T] {
	return field[T]{Value: &v, Status: Available, Source: source, ObservedAt: at}
}
func noFieldValue[T any](status, reason, source string) field[T] {
	return field[T]{Status: status, Reason: reason, Source: source}
}
func timePtr(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	at = at.UTC()
	return &at
}
func stringPtr(v string) *string { return &v }

type link struct {
	Path string `json:"path"`
	App  string `json:"app"`
	Web  string `json:"web,omitempty"`
}
type reviewSummary struct {
	State                  string     `json:"state"`
	PendingCount           int        `json:"pending_count"`
	AutoReviewPendingCount int        `json:"auto_review_pending_count"`
	LatestReviewAt         *time.Time `json:"latest_review_at,omitempty"`
	TaskIDs                []string   `json:"task_ids"`
}
type concurrency struct {
	Running             field[int] `json:"running"`
	UnlinkedStartClaims field[int] `json:"unlinked_start_claims"`
	Limit               field[int] `json:"limit"`
}
type node struct {
	Scope                 string               `json:"scope,omitempty"`
	SpaceSlug             string               `json:"space_slug,omitempty"`
	ID                    string               `json:"id"`
	ParentID              *string              `json:"parent_id"`
	ParentAvailability    availability         `json:"parent_availability"`
	Kind                  string               `json:"kind"`
	DisplayName           string               `json:"display_name"`
	State                 *string              `json:"state"`
	Activity              string               `json:"activity,omitempty"`
	StateAvailability     availability         `json:"state_availability"`
	CurrentGoal           field[string]        `json:"current_goal"`
	UpdatedAt             *time.Time           `json:"updated_at"`
	UpdatedAtAvailability availability         `json:"updated_at_availability"`
	Conversation          field[link]          `json:"conversation"`
	Todo                  field[link]          `json:"todo"`
	Agent                 field[link]          `json:"agent"`
	OrganizationDirection field[string]        `json:"organization_direction"`
	Launcher              field[string]        `json:"launcher"`
	Model                 field[string]        `json:"model"`
	RequestedModel        field[string]        `json:"requested_model"`
	Effort                field[string]        `json:"effort"`
	Preset                field[string]        `json:"preset"`
	Review                field[reviewSummary] `json:"review"`
	Drift                 field[string]        `json:"drift"`
	Concurrency           *concurrency         `json:"concurrency,omitempty"`
}
type openTodo struct {
	ID                    string        `json:"id"`
	Title                 string        `json:"title"`
	State                 string        `json:"state"`
	Section               string        `json:"section"`
	DirectionID           string        `json:"direction_id"`
	NodeIDs               []string      `json:"node_ids"`
	Continues             string        `json:"continues,omitempty"`
	SupersededBy          string        `json:"superseded_by,omitempty"`
	ContinuationStatus    string        `json:"continuation_status"`
	ContinuationReason    string        `json:"continuation_reason,omitempty"`
	OrganizationDirection field[string] `json:"organization_direction"`
	RuntimeDirection      field[string] `json:"runtime_direction"`
	Availability          availability  `json:"availability"`
	Link                  field[link]   `json:"link"`
}
type machine struct {
	MachineID           string       `json:"machine_id"`
	DisplayName         string       `json:"display_name"`
	State               string       `json:"state"`
	Freshness           availability `json:"freshness"`
	Running             field[int]   `json:"running"`
	UnlinkedStartClaims field[int]   `json:"unlinked_start_claims"`
	ConcurrencyLimit    field[int]   `json:"concurrency_limit"`
}
type modelObservation struct {
	NodeID         string        `json:"node_id"`
	ItemID         string        `json:"item_id,omitempty"`
	Seq            int           `json:"seq,omitempty"`
	ObservedAt     *time.Time    `json:"observed_at"`
	Availability   availability  `json:"availability"`
	Model          field[string] `json:"model"`
	RequestedModel field[string] `json:"requested_model"`
	Effort         field[string] `json:"effort"`
	Preset         field[string] `json:"preset"`
}
type modelDay struct {
	Observations []modelObservation `json:"observations"`
	Availability availability       `json:"availability"`
}
type p0Item struct {
	ID           string      `json:"id"`
	Kind         string      `json:"kind"`
	SourceNodeID string      `json:"source_node_id,omitempty"`
	TodoID       string      `json:"todo_id,omitempty"`
	Path         []string    `json:"path"`
	AgentLineage []string    `json:"agent_lineage,omitempty"`
	Status       string      `json:"status"`
	Reason       string      `json:"reason,omitempty"`
	ObservedAt   *time.Time  `json:"observed_at,omitempty"`
	Link         field[link] `json:"link"`
}
type p0Snapshot struct {
	Items        []p0Item     `json:"items"`
	Availability availability `json:"availability"`
}
type snapshot struct {
	GeneratedAt time.Time  `json:"generated_at"`
	Day         string     `json:"day"`
	TimeZone    string     `json:"time_zone"`
	Nodes       []node     `json:"nodes"`
	OpenTodos   []openTodo `json:"open_todos"`
	Machines    []machine  `json:"machines"`
	ModelsToday modelDay   `json:"models_today"`
	P0Paths     p0Snapshot `json:"p0_paths"`
}

// Exported aliases let the assistant root keep its historical package-private
// names for callers and tests without exporting new record fields.
type Availability = availability
type Field[T any] = field[T]
type Link = link
type ReviewSummary = reviewSummary
type Concurrency = concurrency
type Node = node
type OpenTodo = openTodo
type Machine = machine
type ModelObservation = modelObservation
type ModelDay = modelDay
type P0Item = p0Item
type P0Snapshot = p0Snapshot
type Snapshot = snapshot

type settings struct {
	main, mainMachine, machine string
}

// FieldValue constructs an available field.
func FieldValue[T any](v T, source string, at *time.Time) field[T] {
	return fieldValue(v, source, at)
}

// NoFieldValue constructs an unavailable field.
func NoFieldValue[T any](status, reason, source string) field[T] {
	return noFieldValue[T](status, reason, source)
}
