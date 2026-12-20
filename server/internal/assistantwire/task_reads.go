package assistantwire

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// CapabilityTaskReadRoutes distinguishes a Manager that serves the read routes
	// from one that only understands the Task Kernel wire contract.
	CapabilityTaskReadRoutes = "tasks_read_routes_v1"
	// CapabilityTaskSearch: the manager filters GET /api/v1/tasks by `q`, the words in a task's title or notes, before
	// it pages, with the counts kept whole (#24893). The hub lists tasks_search_v1 only while every manager whose tasks
	// it merges names it, and passes `q` on as it is.
	CapabilityTaskSearch = "tasks_search_v1"
	// CapabilityTaskSummaryV2: the manager's Core TaskSummary carries the additive task scalars quiet and priority
	// (#34745, Wave 2 strict domain separation). The hub lists tasks_summary_v2 only while every manager whose tasks it
	// merges names it; absent fields stay omitted, so older managers keep their narrower summaries.
	CapabilityTaskSummaryV2 = "tasks_summary_v2"

	RouteTaskList     = "GET /api/v1/tasks"
	RouteTaskRevision = "GET /api/v1/tasks/revision"
	RouteTaskDetail   = "GET /api/v1/tasks/{id}"
	RouteTaskTimeline = "GET /api/v1/tasks/{id}/timeline"
	RouteTaskImage    = "GET /api/v1/tasks/{id}/images/{image}"

	TaskRevisionHeader = "X-Persona-Tasks-Revision"
	// TaskOwnerRowsHeader marks a GET /api/v1/tasks answer that honored include=owner_rows and therefore contains the
	// standalone concern and ask/question rows the default strict projection omits. A peer that ignores the parameter
	// (an N-1 hub) returns 200 without this header, so a cross-domain reader can tell an incomplete answer from a
	// complete one and fall back to the full /todos ledger.
	TaskOwnerRowsHeader = "X-Persona-Tasks-Owner-Rows"
	// TaskIncludeOwnerRows is the closed value of the `include` query parameter that adds owner-only interaction rows
	// (standalone concerns and expired ask questions) to the Core Task list. The default list stays pure.
	TaskIncludeOwnerRows = "owner_rows"

	CodeTaskNotFound             = "task_not_found"
	CodeTaskContractsUnavailable = "tasks_contracts_unavailable"
	CodeTaskRevisionUnavailable  = "task_revision_unavailable"
	// CodeTaskSearchUnavailable: the hub refused a list read with `q` because a manager it would ask does not search
	// (#24893); its rows would come back unfiltered. The client searches the rows it has loaded instead.
	CodeTaskSearchUnavailable = "task_search_unavailable"
)

func init() {
	Routes = append(Routes, RouteTaskList, RouteTaskRevision, RouteTaskDetail, RouteTaskTimeline, RouteTaskImage)
}

type TaskRevision struct {
	Revision string `json:"revision"`
}

type TaskLinkID string
type TaskLinkKind string
type TaskLinkDeliveryState string
type TaskLinkRole string

const (
	TaskLinkRoleDelivery  TaskLinkRole = "delivery"
	TaskLinkRoleReference TaskLinkRole = "reference"
	TaskLinkRoleContext   TaskLinkRole = "context"
)

type TaskGateKind string

const (
	TaskGateTodoDone   TaskGateKind = "todo_done"
	TaskGatePRMerged   TaskGateKind = "pr_merged"
	TaskGateManualWait TaskGateKind = "manual_wait"
)

// TaskListFilter selects Core task phases. The zero value includes every phase.
type TaskListFilter string

const (
	TaskListFilterAll      TaskListFilter = ""
	TaskListFilterActive   TaskListFilter = "active"
	TaskListFilterNeedsYou TaskListFilter = "needs_you"
	TaskListFilterClosed   TaskListFilter = "closed"
)

// Valid reports whether f is a supported filter.
func (f TaskListFilter) Valid() bool {
	switch f {
	case TaskListFilterAll, TaskListFilterActive, TaskListFilterNeedsYou, TaskListFilterClosed:
		return true
	default:
		return false
	}
}

// Matches reports whether phase belongs to f.
func (f TaskListFilter) Matches(phase CoreTaskPhase) bool {
	closed := phase == CoreTaskPhaseDone || phase == CoreTaskPhaseCancelled
	switch f {
	case TaskListFilterAll:
		return true
	case TaskListFilterActive:
		return !closed
	case TaskListFilterNeedsYou:
		return phase == CoreTaskPhaseNeedsYou || phase == CoreTaskPhasePendingReview
	case TaskListFilterClosed:
		return closed
	default:
		return false
	}
}

// TaskPage is the shared filter and keyset for single-manager and merged reads.
type TaskPage struct {
	limit  int
	after  *taskPageKey
	filter TaskListFilter
	// words is the search, trimmed and lowercased; "" is none.
	words string
	// ownerRows is the include=owner_rows opt-in for standalone concern/ask rows.
	ownerRows bool
}

// OwnerRows reports whether the page explicitly opts into owner-only interaction rows.
func (p TaskPage) OwnerRows() bool { return p.ownerRows }

// CacheKey separates cached snapshots of the default and owner-row projections.
func (p TaskPage) CacheKey() string {
	if p.ownerRows {
		return TaskIncludeOwnerRows
	}
	return ""
}

// ownerKey is the cursor discriminator for the owner-row opt-in.
func (p TaskPage) ownerKey() string {
	if p.ownerRows {
		return TaskIncludeOwnerRows
	}
	return ""
}

type ownerRowsCtxKey struct{}

// WithOwnerRows carries the include=owner_rows opt-in into the read projection,
// which otherwise has no request parameter threading through its cache boundary.
func WithOwnerRows(ctx context.Context, on bool) context.Context {
	if !on {
		return ctx
	}
	return context.WithValue(ctx, ownerRowsCtxKey{}, true)
}

// OwnerRowsEnabled reports whether the request opted into owner-only interaction rows.
func OwnerRowsEnabled(ctx context.Context) bool {
	on, _ := ctx.Value(ownerRowsCtxKey{}).(bool)
	return on
}

// taskSearchMax caps `q`, in characters: a title's worth.
const taskSearchMax = 200

type taskPageKey struct {
	UpdatedAt time.Time     `json:"updated_at"`
	Manager   TaskManagerID `json:"manager"`
	ID        TaskID        `json:"id"`
	// Search names the words of the read that made the cursor (taskSearchKey); absent without a search. A cursor goes
	// on only with the same words, so pages of one search never mix with another's.
	Search string `json:"q,omitempty"`
	// OwnerRows records the include=owner_rows projection the cursor was made from; pages never mix the two sets.
	OwnerRows string `json:"owner,omitempty"`
}

// taskSearchKey is the words' short digest for a cursor, which must stay small whatever was searched.
func taskSearchKey(words string) string {
	if words == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(words))
	return hex.EncodeToString(sum[:8])
}

func taskKey(t TaskSummary) taskPageKey {
	return taskPageKey{UpdatedAt: t.UpdatedAt, Manager: t.Manager, ID: t.ID}
}

func compareTaskKeys(a, b taskPageKey) int {
	return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(a.Manager, b.Manager), cmp.Compare(a.ID, b.ID))
}

var errTaskCursor = errors.New("cursor is invalid")

var errTaskSearch = errors.New("q must be at most 200 characters")

var errTaskInclude = errors.New("include must be owner_rows")

// The API localizes the standard status text and identifies the field in the error code.
var errTaskFilter = errors.New(http.StatusText(http.StatusBadRequest))

// ReadTaskPage parses the filter, the search and bounds of a page of the flat list.
func ReadTaskPage(q url.Values) (TaskPage, error) {
	page := TaskPage{limit: 50, filter: TaskListFilter(q.Get("filter"))}
	if !page.filter.Valid() {
		return TaskPage{}, errTaskFilter
	}
	if raw := strings.TrimSpace(q.Get("include")); raw != "" {
		for _, token := range strings.Split(raw, ",") {
			switch strings.TrimSpace(token) {
			case TaskIncludeOwnerRows:
				page.ownerRows = true
			case "":
			default:
				return TaskPage{}, errTaskInclude
			}
		}
	}
	page.words = strings.ToLower(strings.TrimSpace(q.Get("q")))
	if utf8.RuneCountInString(page.words) > taskSearchMax {
		return TaskPage{}, errTaskSearch
	}
	if q.Has("limit") {
		limit, err := strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > 200 {
			return TaskPage{}, errors.New("limit must be an integer from 1 to 200")
		}
		page.limit = limit
	}
	if q.Has("cursor") {
		cursor := q.Get("cursor")
		if len(cursor) > 1024 {
			return TaskPage{}, errTaskCursor
		}
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		var key taskPageKey
		if err != nil || json.Unmarshal(raw, &key) != nil || key.ID == "" || key.Manager == "" || key.UpdatedAt.IsZero() ||
			key.Search != taskSearchKey(page.words) || key.OwnerRows != page.ownerKey() {
			return TaskPage{}, errTaskCursor
		}
		page.after = &key
	}
	return page, nil
}

func TaskPageErrorCode(err error) string {
	switch {
	case errors.Is(err, errTaskFilter):
		return "invalid_task_filter"
	case errors.Is(err, errTaskCursor):
		return "invalid_task_cursor"
	case errors.Is(err, errTaskSearch):
		return "invalid_task_search"
	case errors.Is(err, errTaskInclude):
		return "invalid_task_include"
	default:
		return "invalid_task_limit"
	}
}

// Matches reports whether a row belongs in the page candidates.
func (p TaskPage) Matches(phase CoreTaskPhase) bool {
	return p.filter.Matches(phase)
}

// Shows reports whether a task belongs in the page candidates: its phase in the filter and, under a search, the words
// in its title or notes, case ignored. The manager asks it of every row before it pages; counts take every row.
func (p TaskPage) Shows(phase CoreTaskPhase, title, notes string) bool {
	return p.Matches(phase) && (p.words == "" ||
		strings.Contains(strings.ToLower(title), p.words) || strings.Contains(strings.ToLower(notes), p.words))
}

// Slice orders the candidates by most recent update, then by manager and task ID.
// For merged pages, more means one or more managers have additional candidates.
func (p TaskPage) Slice(rows []TaskSummary, more bool) ([]TaskSummary, TaskPageCursor) {
	slices.SortFunc(rows, func(a, b TaskSummary) int { return compareTaskKeys(taskKey(a), taskKey(b)) })
	if p.after != nil {
		rows = rows[sort.Search(len(rows), func(i int) bool { return compareTaskKeys(taskKey(rows[i]), *p.after) > 0 }):]
	}
	more = more || len(rows) > p.limit
	rows = rows[:min(len(rows), p.limit)]
	if more && len(rows) != 0 {
		last := taskKey(rows[len(rows)-1])
		last.Search = taskSearchKey(p.words)
		last.OwnerRows = p.ownerKey()
		key, _ := json.Marshal(last)
		return rows, TaskPageCursor(base64.RawURLEncoding.EncodeToString(key))
	}
	return rows, ""
}

// SliceFiltered advances the cursor over the merged page window before filtering it.
// This preserves pagination when an older Manager returns unfiltered rows.
func (p TaskPage) SliceFiltered(rows []TaskSummary, more bool) ([]TaskSummary, TaskPageCursor) {
	rows, next := p.Slice(rows, more)
	if p.filter != TaskListFilterAll {
		rows = slices.DeleteFunc(rows, func(row TaskSummary) bool { return !p.Matches(row.Phase) })
	}
	return rows, next
}

func TaskListETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `W/"tasks-v1-` + hex.EncodeToString(sum[:16]) + `"`
}
